import { http, HttpResponse, type HttpHandler } from 'msw';
import type { ErrorResponse, LibrarySort, PlaybackSession, Schemas, StopResult } from '../../api';
import type { PlayableFile } from '../libraries';
import type { PlaybackTarget } from '../playback';
import {
  createErrorResponse,
  delayWithSignal,
  type ContractFieldProblem,
  guard,
  hasJsonContentType,
  isPlainRecord,
  isUuid,
  readJsonObject,
  refused,
  type RouteContext,
  type SessionParams,
  unknownFieldProblems,
  validationFailed,
} from './common';
import { coverResponse } from './libraryCovers';

/** Schema `LibrarySort`. */
const SORTS: readonly string[] = ['default', 'name', 'newest'];

interface AttemptParams extends SessionParams {
  attemptId: string;
}

const TARGET_KINDS: readonly string[] = ['speaker', 'room', 'speakerGroup'];

/** The `target` member of a start body (schema `Target`): problems, or the target. */
function targetOf(body: Record<string, unknown>): { problems: ContractFieldProblem[]; target?: PlaybackTarget } {
  const raw = body.target;
  if (raw === undefined || raw === null) {
    return { problems: [{ field: '/target', problem: 'required' }] };
  }
  if (!isPlainRecord(raw)) {
    return { problems: [{ field: '/target', problem: 'invalid_type' }] };
  }
  const problems = unknownFieldProblems(raw, ['kind', 'id']).map((p) => ({ ...p, field: `/target${p.field}` }));
  if (raw.kind === undefined || raw.kind === null) {
    problems.push({ field: '/target/kind', problem: 'required' });
  } else if (typeof raw.kind !== 'string' || !TARGET_KINDS.includes(raw.kind)) {
    problems.push({ field: '/target/kind', problem: 'invalid_value' });
  }
  if (raw.id === undefined || raw.id === null) {
    problems.push({ field: '/target/id', problem: 'required' });
  } else if (typeof raw.id !== 'string' || !isUuid(raw.id)) {
    problems.push({ field: '/target/id', problem: 'invalid_format' });
  }
  return problems.length > 0
    ? { problems }
    : { problems, target: { kind: raw.kind as PlaybackTarget['kind'], id: raw.id as string } };
}

/**
 * The `source` member: no source, an unknown kind and `spotify` (D-023) are `source_unsupported`
 * (FR-PLAY-009); members outside the chosen kind's schema are `validation_failed`.
 */
function sourceOf(
  body: Record<string, unknown>,
):
  | { response: HttpResponse<ErrorResponse> }
  | { kind: 'bluetooth' }
  | { kind: 'file'; libraryId: string; itemId?: string; sort?: LibrarySort; shuffle?: boolean; continueFolder?: boolean } {
  const raw = body.source;
  if (!isPlainRecord(raw) || (raw.kind !== 'bluetooth' && raw.kind !== 'file')) {
    return { response: createErrorResponse('source_unsupported', 'That audio source is not available.') };
  }
  const allowed = raw.kind === 'file' ? ['kind', 'libraryId', 'itemId', 'sort', 'shuffle', 'continueFolder'] : ['kind'];
  const problems = unknownFieldProblems(raw, allowed).map((p) => ({ ...p, field: `/source${p.field}` }));
  if (raw.kind === 'file') {
    if (typeof raw.libraryId !== 'string' || !isUuid(raw.libraryId)) {
      problems.push({ field: '/source/libraryId', problem: raw.libraryId === undefined ? 'required' : 'invalid_format' });
    }
    // No item ID is the library root (1.8.0, D-224).
    if (raw.itemId !== undefined && (typeof raw.itemId !== 'string' || raw.itemId === '')) {
      problems.push({ field: '/source/itemId', problem: 'invalid_type' });
    }
    if (raw.sort !== undefined && !(typeof raw.sort === 'string' && SORTS.includes(raw.sort))) {
      problems.push({ field: '/source/sort', problem: typeof raw.sort === 'string' ? 'invalid_value' : 'invalid_type' });
    }
    if (raw.shuffle !== undefined && typeof raw.shuffle !== 'boolean') {
      problems.push({ field: '/source/shuffle', problem: 'invalid_type' });
    }
    if (raw.continueFolder !== undefined && typeof raw.continueFolder !== 'boolean') {
      problems.push({ field: '/source/continueFolder', problem: 'invalid_type' });
    }
  }
  if (problems.length > 0) {
    return { response: validationFailed(problems) };
  }
  return raw.kind === 'file'
    ? {
        kind: 'file',
        libraryId: raw.libraryId as string,
        ...(raw.itemId === undefined ? {} : { itemId: raw.itemId as string }),
        ...(raw.sort === undefined ? {} : { sort: raw.sort as LibrarySort }),
        ...(raw.shuffle === undefined ? {} : { shuffle: raw.shuffle as boolean }),
        ...(raw.continueFolder === undefined ? {} : { continueFolder: raw.continueFolder as boolean }),
      }
    : { kind: 'bluetooth' };
}

type RemoveTargetResult = Schemas['RemovePlaybackTargetResult'];

/**
 * listPlaybackSessions, getPlaybackSession, startPlayback, stopPlayback (C5.1), against the
 * session store (`store.playback`). Check order as the other mock routes: path ID, body (schema),
 * lookup (`404`, a hidden session or target reads as a missing one, FR-PERM-004), rights (`403`),
 * then the state rules (`409`) and the node calls (`502`, `504`).
 * addPlaybackTarget and removePlaybackTarget (FR-PLAY-013) follow the same order.
 */
export function createPlaybackRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  /** The scenario delay (slow-load) applies to the reads as in C0. */
  async function delayed(request: Request): Promise<boolean> {
    const { delayMs } = store.getState();
    if (delayMs > 0) {
      await delayWithSignal(delayMs, request.signal);
    }
    return request.signal.aborted;
  }

  /** Path, body and rights on the session's origin of the two target operations. */
  async function targetRequest(request: Request, sessionId: string, members: readonly string[]) {
    const guarded = guard(ctx, request);
    if ('response' in guarded) {
      return { response: guarded.response };
    }
    if (!isUuid(sessionId)) {
      return { response: createErrorResponse('invalid_request') };
    }
    const parsed = await readJsonObject(request);
    if ('response' in parsed) {
      return { response: parsed.response };
    }
    const { body } = parsed;
    const { problems, target } = targetOf(body);
    const shape = [...unknownFieldProblems(body, members), ...problems];
    if (body.takeOver !== undefined && typeof body.takeOver !== 'boolean') {
      shape.push({ field: '/takeOver', problem: 'invalid_type' });
    }
    const confirmed = body.takeOverSessionIds;
    if (confirmed !== undefined && (!Array.isArray(confirmed) || !confirmed.every((id) => typeof id === 'string'))) {
      shape.push({ field: '/takeOverSessionIds', problem: 'invalid_type' });
    } else if (confirmed !== undefined && body.takeOver !== true) {
      shape.push({ field: '/takeOverSessionIds', problem: 'not_allowed' });
    }
    if (shape.length > 0 || target === undefined) {
      return { response: validationFailed(shape) };
    }
    const { account } = guarded.caller;
    const session = store.playback.find(sessionId);
    if (session === undefined || !store.canUseTarget(account, session.origin)) {
      return { response: createErrorResponse('not_found') };
    }
    return { account, session, target, takeOver: body.takeOver === true, confirmed: confirmed as string[] | undefined };
  }

  return [
    http.post<SessionParams, never, PlaybackSession | ErrorResponse>(
      endpoint('/playback/sessions/:sessionId/targets'),
      async ({ request, params }) => {
        const read = await targetRequest(request, params.sessionId, ['target', 'takeOver', 'takeOverSessionIds']);
        if ('response' in read) {
          return read.response;
        }
        const { account, session, target, takeOver, confirmed } = read;
        if (!store.playback.exists(target) || !store.canUseTarget(account, target)) {
          return createErrorResponse('not_found');
        }
        const refusal = store.playback.targets.add(account, session, target, takeOver, confirmed);
        if (refusal !== null) {
          return refused(refusal);
        }
        return HttpResponse.json(store.playback.viewFor(account, session), { status: 200 });
      },
    ),

    http.post<SessionParams, never, RemoveTargetResult | ErrorResponse>(
      endpoint('/playback/sessions/:sessionId/targets/remove'),
      async ({ request, params }) => {
        const read = await targetRequest(request, params.sessionId, ['target']);
        if ('response' in read) {
          return read.response;
        }
        const { account, session, target } = read;
        // A member speaker needs no Use of its own; a room, a group or another speaker does (FR-PLAY-013).
        const isMember = target.kind === 'speaker' && session.members.some((m) => m.speaker.id === target.id);
        if (!isMember && (!store.playback.exists(target) || !store.canUseTarget(account, target))) {
          return createErrorResponse('not_found');
        }
        const outcome = store.playback.targets.remove(session, target);
        if ('refusal' in outcome) {
          return refused(outcome.refusal);
        }
        const visible = store.canUseTarget(account, session.origin);
        return HttpResponse.json(
          { session: visible ? store.playback.viewFor(account, session) : null, members: outcome.members },
          { status: 200 },
        );
      },
    ),

    http.get<never, never, { items: PlaybackSession[] } | ErrorResponse>(
      endpoint('/playback/sessions'),
      async ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (await delayed(request)) {
          return HttpResponse.error();
        }
        const { account } = guarded.caller;
        const items = store.playback.visibleTo(account).map((session) => store.playback.viewFor(account, session));
        return HttpResponse.json({ items }, { status: 200 });
      },
    ),

    http.get<SessionParams, never, PlaybackSession | ErrorResponse>(
      endpoint('/playback/sessions/:sessionId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.sessionId)) {
          return createErrorResponse('invalid_request');
        }
        const session = store.playback.find(params.sessionId);
        if (session === undefined || !store.canUseTarget(guarded.caller.account, session.origin)) {
          return createErrorResponse('not_found');
        }
        return HttpResponse.json(store.playback.viewFor(guarded.caller.account, session), { status: 200 });
      },
    ),

    // getSessionCover (FR-AUDIO-023): only the current cover of a session the caller can use.
    http.get<SessionParams & { coverId: string }, never, ArrayBuffer | ErrorResponse>(
      endpoint('/playback/sessions/:sessionId/covers/:coverId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.sessionId) || !isUuid(params.coverId)) {
          return createErrorResponse('invalid_request');
        }
        const session = store.playback.find(params.sessionId);
        if (session === undefined || !store.canUseTarget(guarded.caller.account, session.origin)) {
          return createErrorResponse('not_found');
        }
        const cover = store.playback.phones.cover(session, params.coverId);
        if (cover === undefined) {
          return createErrorResponse('not_found');
        }
        return coverResponse(request, { ...cover, etag: `"${cover.id}"` });
      },
    ),

    http.put<SessionParams, never, PlaybackSession | ErrorResponse>(
      endpoint('/playback/sessions/:sessionId/master-volume'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { account } = guarded.caller;
        if (!isUuid(params.sessionId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const problems = unknownFieldProblems(body, ['incarnation', 'volume']);
        const { incarnation, volume } = body;
        if (!Number.isInteger(incarnation) || (incarnation as number) < 0) {
          problems.push({ field: '/incarnation', problem: incarnation === undefined ? 'required' : 'invalid_type' });
        }
        if (!Number.isInteger(volume)) {
          problems.push({ field: '/volume', problem: volume === undefined ? 'required' : 'invalid_type' });
        } else if ((volume as number) < 0 || (volume as number) > 100) {
          problems.push({ field: '/volume', problem: 'out_of_range' });
        }
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        // Use on the origin is the only right: a hidden session reads as a missing one (FR-PERM-004).
        const session = store.playback.find(params.sessionId);
        if (session === undefined || !store.canUseTarget(account, session.origin)) {
          return createErrorResponse('not_found');
        }
        if (session.masterVolume === null || session.masterVolume === undefined) {
          return validationFailed([{ field: '/volume', problem: 'no_master_volume' }]);
        }
        if (session.lifecycle !== 'active') {
          return createErrorResponse('session_not_active', 'This playback has already ended.');
        }
        if (incarnation !== session.incarnation) {
          return createErrorResponse('stale_incarnation', 'The playback changed meanwhile.', {
            currentIncarnation: session.incarnation,
          });
        }
        store.playback.applyMasterVolume(session, volume as number);
        return HttpResponse.json(store.playback.viewFor(account, session), { status: 200 });
      },
    ),

    http.post<AttemptParams, never, PlaybackSession | ErrorResponse>(
      endpoint('/playback/sessions/:sessionId/bluetooth-pairing/:attemptId'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { account } = guarded.caller;
        if (!isUuid(params.sessionId) || !isUuid(params.attemptId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const problems = unknownFieldProblems(body, ['incarnation', 'accept']);
        if (!Number.isInteger(body.incarnation) || (body.incarnation as number) < 0) {
          problems.push({
            field: '/incarnation',
            problem: body.incarnation === undefined ? 'required' : 'invalid_type',
          });
        }
        if (typeof body.accept !== 'boolean') {
          problems.push({ field: '/accept', problem: body.accept === undefined ? 'required' : 'invalid_type' });
        }
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        const session = store.playback.find(params.sessionId);
        if (session === undefined || !store.canUseTarget(account, session.origin)) {
          return createErrorResponse('not_found');
        }
        // Only the starter answers (FR-AUDIO-002); others learn nothing about the attempt.
        if (session.startedBy?.id !== account.id) {
          return createErrorResponse('forbidden', 'Only the person who started this playback can confirm pairing.');
        }
        const pairing = session.bluetoothPairing;
        const over = createErrorResponse(
          'pairing_attempt_expired',
          'That pairing attempt is over. The phone has to ask again.',
        );
        if (pairing === undefined || pairing === null || pairing.attemptId !== params.attemptId) {
          // Replaced, expired or ended attempts are 409; one the server never knew is 404 (D-194).
          return store.playback.isKnownAttempt(params.attemptId) ? over : createErrorResponse('not_found');
        }
        if (Date.parse(pairing.expiresAt) <= store.getWorld().now()) {
          store.playback.clearPairing(session);
          return over;
        }
        if (pairing.status !== 'awaiting_answer') {
          return over; // already answered
        }
        if (session.lifecycle !== 'active' || session.sourceStatus !== 'waiting') {
          return createErrorResponse('session_not_active', 'This playback has already ended.');
        }
        if (body.incarnation !== session.incarnation) {
          return createErrorResponse('stale_incarnation', 'The playback changed meanwhile.', {
            currentIncarnation: session.incarnation,
          });
        }
        // The attempt stays with its new status: accepted until the phone connects (setSessionState clears it),
        // failed until it expires or a newer attempt comes.
        store.playback.answerPairing(session, body.accept as boolean);
        return HttpResponse.json(store.playback.viewFor(account, session), { status: 200 });
      },
    ),

    http.post<never, never, PlaybackSession | ErrorResponse>(
      endpoint('/playback/sessions'),
      async ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { account } = guarded.caller;
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const { problems, target } = targetOf(body);
        const shape = [...unknownFieldProblems(body, ['target', 'source']), ...problems];
        if (shape.length > 0 || target === undefined) {
          return validationFailed(shape);
        }
        const source = sourceOf(body);
        if ('response' in source) {
          return source.response;
        }
        // Lookup: a missing target and one without Use answer alike (FR-PLAY-001, FR-PERM-004).
        if (!store.playback.exists(target) || !store.canUseTarget(account, target)) {
          return createErrorResponse('not_found');
        }
        // A file source (C6.2): `library_browse` (403), a library readers may use, administrators
        // included (409 library_unavailable: missing, deleted, disabled, unpublished or unavailable,
        // FR-AUDIO-013), the item (404), then a supported file or a folder with one (400
        // item_unsupported, FR-AUDIO-014), all before any node is contacted (FR-PLAY-009).
        let files: readonly PlayableFile[] = [];
        let startShuffle = false;
        let limited = false;
        if (source.kind === 'file') {
          if (!store.libraries.canBrowse(account)) {
            return createErrorResponse('forbidden', 'You do not have permission to play files from libraries.');
          }
          // Effective Use on the library (a grant or publication, FR-PERM-004); the library must also
          // be enabled and available (FR-AUDIO-013).
          // Unknown and disabled libraries answer 404 like the server; only unavailable is 409.
          const known = store.libraries.find(source.libraryId);
          if (known === undefined || !known.enabled) {
            return createErrorResponse('not_found');
          }
          const gate = store.libraries.requireLibraryUse(account, source.libraryId);
          if ('error' in gate) {
            return createErrorResponse('not_found');
          }
          // An administrator sees every library but plays from a published one only (FR-AUDIO-014).
          if (account.isAdmin && !gate.library.published) {
            return createErrorResponse('library_unavailable', 'The library is not published.');
          }
          if (gate.library.availability !== 'available') {
            return createErrorResponse('library_unavailable', 'The library is not available right now.');
          }
          // Without an item the whole library plays, every subfolder included (D-224).
          const resolved =
            source.itemId === undefined
              ? store.libraries.resolveRoot(source.libraryId, { sort: source.sort })
              : store.libraries.resolveItem(source.libraryId, source.itemId, { sort: source.sort, continueFolder: source.continueFolder });
          if (resolved === undefined) {
            return createErrorResponse('not_found');
          }
          if (resolved.files.length === 0) {
            return createErrorResponse('item_unsupported', 'That item is not a supported audio file or folder.');
          }
          files = resolved.files;
          limited = resolved.limited;
          startShuffle = source.shuffle === true && resolved.kind === 'folder';
        }
        // The session's source name is the target's name, as on the server: it never names the
        // library, which a member of the target may not be allowed to see (FR-AUDIO-013, BUG-041).
        const sourceOptions = source.kind === 'file' ? { sourceKind: 'file' as const } : {};
        const admission = store.playback.admit(account, target);
        if ('refusal' in admission) {
          return refused(admission.refusal);
        }
        const { admitted, skippedSpeakerIds } = admission;

        // Preparing: with a scenario delay the reservation shows as Starting meanwhile.
        const { delayMs } = store.getState();
        let session: PlaybackSession | undefined;
        if (delayMs > 0) {
          session = store.playback.create(target, admitted, skippedSpeakerIds, {
            startedBy: account,
            lifecycle: 'starting',
            ...sourceOptions,
          });
          if (source.kind === 'file') {
            store.playback.files.attach(session, files, startShuffle);
          }
          store.playback.emitStarted(session);
          await delayWithSignal(delayMs, request.signal);
        }
        const failure = store.playback.takePrepareFailure(admitted);
        if (failure !== null) {
          // The prepared nodes are compensated; existing playback is unchanged (NFR-PLAY-001).
          if (session !== undefined) {
            store.playback.end(session);
          }
          return refused(failure);
        }
        if (session === undefined) {
          session = store.playback.create(target, admitted, skippedSpeakerIds, {
            startedBy: account,
            lifecycle: 'active',
            ...sourceOptions,
          });
          if (source.kind === 'file') {
            store.playback.files.attach(session, files, startShuffle);
          }
          store.playback.emitStarted(session);
        } else {
          store.playback.activate(session);
          store.playback.emitStarted(session);
        }
        const location = `${new URL(request.url).pathname}/${session.id}`;
        const view = store.playback.viewFor(account, session);
        // Only the answer to the start says that files were left out (D-251).
        return HttpResponse.json(limited && view.file !== undefined ? { ...view, file: { ...view.file, limited } } : view, {
          status: 201,
          headers: { Location: location },
        });
      },
    ),

    http.post<SessionParams, never, StopResult | ErrorResponse>(
      endpoint('/playback/sessions/:sessionId/stop'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.sessionId)) {
          return createErrorResponse('invalid_request');
        }
        // The body is optional (IncarnationBinding); the web interface sends none (stop-playback Q4).
        let incarnation: number | undefined;
        const text = await request.text();
        if (text.trim() !== '') {
          if (!hasJsonContentType(request)) {
            return createErrorResponse('invalid_content_type');
          }
          let raw: unknown;
          try {
            raw = JSON.parse(text);
          } catch {
            return createErrorResponse('invalid_request');
          }
          if (!isPlainRecord(raw)) {
            return createErrorResponse('invalid_request');
          }
          const problems = unknownFieldProblems(raw, ['incarnation']);
          if (typeof raw.incarnation !== 'number' || !Number.isInteger(raw.incarnation) || raw.incarnation < 0) {
            problems.push({ field: '/incarnation', problem: raw.incarnation === undefined ? 'required' : 'invalid_type' });
          }
          if (problems.length > 0) {
            return validationFailed(problems);
          }
          incarnation = raw.incarnation as number;
        }
        // Use on the original target, whoever started it (FR-PLAY-002, D-036); a member-only grant is 404.
        const session = store.playback.find(params.sessionId);
        if (session === undefined || !store.canUseTarget(guarded.caller.account, session.origin)) {
          return createErrorResponse('not_found');
        }
        if (session.lifecycle === 'ending') {
          return createErrorResponse('session_not_active', 'This playback has already ended.');
        }
        if (incarnation !== undefined && incarnation !== session.incarnation) {
          return createErrorResponse('stale_incarnation', 'The playback changed meanwhile.', {
            currentIncarnation: session.incarnation,
          });
        }
        const { result } = store.playback.stop(session);
        return HttpResponse.json(result, { status: 200 });
      },
    ),
  ];
}
