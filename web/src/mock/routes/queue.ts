import { http, HttpResponse, type HttpHandler } from 'msw';
import type { ErrorResponse, LibrarySort, PlaybackSession, Queue, RepeatMode } from '../../api';
import type { MockFileControl, MockQueueEditInput } from '../fileSessions';
import { phoneStatus, type MockPhoneControl } from '../phone';
import type { MockAccount } from '../world';
import {
  createErrorResponse,
  delayWithSignal,
  type ContractFieldProblem,
  guard,
  isPlainRecord,
  isUuid,
  readJsonObject,
  refused,
  type RouteContext,
  type SessionParams,
  unknownFieldProblems,
  validationFailed,
} from './common';

/** Schema `ItemId`: an opaque reference, never a host path (FR-AUDIO-013). */
const ITEM_ID = /^[A-Za-z0-9_-]{1,1280}$/;

/** Schema `LibrarySort`. */
const SORTS: readonly string[] = ['default', 'name', 'newest'];

/** The members each control's body may carry. */
const MEMBERS: Readonly<Record<MockFileControl, readonly string[]>> = {
  pause: ['incarnation'],
  resume: ['incarnation'],
  previous: ['incarnation'],
  next: ['incarnation', 'queueRevision'],
  repeat: ['incarnation', 'mode'],
  seek: ['incarnation', 'positionMs'],
};

/** Schema `RepeatMode`. */
const REPEAT_MODES: readonly string[] = ['off', 'all', 'one'];

const isCount = (value: unknown, minimum: number): value is number =>
  typeof value === 'number' && Number.isInteger(value) && value >= minimum;

function modeProblems(mode: unknown): ContractFieldProblem[] {
  if (mode === undefined) {
    return [{ field: '/mode', problem: 'required' }];
  }
  if (typeof mode !== 'string') {
    return [{ field: '/mode', problem: 'invalid_type' }];
  }
  return REPEAT_MODES.includes(mode) ? [] : [{ field: '/mode', problem: 'invalid_value' }];
}

function countProblem(body: Record<string, unknown>, key: string, field: string, minimum: number): ContractFieldProblem[] {
  const value = body[key];
  if (value === undefined) {
    return [{ field, problem: 'required' }];
  }
  if (typeof value !== 'number' || !Number.isInteger(value)) {
    return [{ field, problem: 'invalid_type' }];
  }
  return value < minimum ? [{ field, problem: 'out_of_range' }] : [];
}

/** The `edit` member of a QueueEdit (its `oneOf`): problems, or the edit. */
function editOf(raw: unknown): { problems: ContractFieldProblem[]; edit?: MockQueueEditInput } {
  if (raw === undefined || raw === null) {
    return { problems: [{ field: '/edit', problem: 'required' }] };
  }
  if (!isPlainRecord(raw)) {
    return { problems: [{ field: '/edit', problem: 'invalid_type' }] };
  }
  const prefixed = (problems: ContractFieldProblem[]) => problems.map((p) => ({ ...p, field: `/edit${p.field}` }));
  switch (raw.op) {
    case 'append': {
      const problems = prefixed(unknownFieldProblems(raw, ['op', 'libraryId', 'itemId', 'sort', 'shuffle']));
      if (raw.sort !== undefined && !(typeof raw.sort === 'string' && SORTS.includes(raw.sort))) {
        problems.push({ field: '/edit/sort', problem: typeof raw.sort === 'string' ? 'invalid_value' : 'invalid_type' });
      }
      if (raw.shuffle !== undefined && typeof raw.shuffle !== 'boolean') {
        problems.push({ field: '/edit/shuffle', problem: 'invalid_type' });
      }
      if (typeof raw.libraryId !== 'string' || !isUuid(raw.libraryId)) {
        problems.push({ field: '/edit/libraryId', problem: raw.libraryId === undefined ? 'required' : 'invalid_format' });
      }
      if (typeof raw.itemId !== 'string' || !ITEM_ID.test(raw.itemId)) {
        problems.push({ field: '/edit/itemId', problem: raw.itemId === undefined ? 'required' : 'invalid_format' });
      }
      return problems.length > 0
        ? { problems }
        : {
            problems,
            edit: {
              op: 'append',
              libraryId: raw.libraryId as string,
              itemId: raw.itemId as string,
              ...(raw.sort === undefined ? {} : { sort: raw.sort as LibrarySort }),
              ...(raw.shuffle === undefined ? {} : { shuffle: raw.shuffle as boolean }),
            },
          };
    }
    case 'shuffle': {
      const problems = prefixed(unknownFieldProblems(raw, ['op', 'enabled']));
      if (raw.enabled !== undefined && typeof raw.enabled !== 'boolean') {
        problems.push({ field: '/edit/enabled', problem: 'invalid_type' });
      }
      return problems.length > 0
        ? { problems }
        : { problems, edit: { op: 'shuffle', ...(raw.enabled === undefined ? {} : { enabled: raw.enabled as boolean }) } };
    }
    case 'move': {
      const problems = [
        ...prefixed(unknownFieldProblems(raw, ['op', 'fromPosition', 'toPosition'])),
        ...prefixed(countProblem(raw, 'fromPosition', '/fromPosition', 1)),
        ...prefixed(countProblem(raw, 'toPosition', '/toPosition', 1)),
      ];
      return problems.length > 0
        ? { problems }
        : {
            problems,
            edit: { op: 'move', fromPosition: raw.fromPosition as number, toPosition: raw.toPosition as number },
          };
    }
    case 'remove': {
      const problems = [
        ...prefixed(unknownFieldProblems(raw, ['op', 'position'])),
        ...prefixed(countProblem(raw, 'position', '/position', 1)),
      ];
      return problems.length > 0 ? { problems } : { problems, edit: { op: 'remove', position: raw.position as number } };
    }
    default:
      return { problems: [{ field: '/edit/op', problem: raw.op === undefined ? 'required' : 'invalid_value' }] };
  }
}

/**
 * pausePlayback, resumePlayback, nextQueueItem, previousQueueItem, playQueueItem, setRepeatMode, seekPlayback, getQueue and editQueue (C6.2) against the file
 * sessions (`store.playback.files`). Check order as the other playback routes: path ID, body
 * (schema), lookup (`404`: a missing session and one whose origin the caller cannot use answer
 * alike, FR-PERM-004, FR-PLAY-007; a member-only grant is not enough, FR-AUDIO-017), the source
 * (`409 wrong_source` for a Bluetooth or Spotify session, D-050; pause, resume, next and previous
 * of one go to the phone or to Spotify instead, see `phoneControl`), rights (`403`: append needs
 * `library_browse`), the state (`409 session_not_active`), the bindings (`409 stale_incarnation`,
 * then `409 stale_queue_revision`, IR-AUDIO-003), then the edit's own rules and the node calls
 * (`502 node_refused`, `504 node_timeout`). Rate limits come from `setFault` (`429 rate_limited`).
 */
export function createQueueRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  /** The session the caller may control, or the answer that refuses it. */
  function controllable(
    account: MockAccount,
    sessionId: string,
  ): { session: PlaybackSession } | { response: HttpResponse<ErrorResponse> } {
    const session = store.playback.find(sessionId);
    if (session === undefined || !store.canUseTarget(account, session.origin)) {
      return { response: createErrorResponse('not_found') };
    }
    if (!store.playback.files.isFileSession(session)) {
      return {
        response: createErrorResponse('wrong_source', 'That control does not apply to this kind of playback.'),
      };
    }
    return { session };
  }

  const notActive = (session?: PlaybackSession) =>
    createErrorResponse(
      'session_not_active',
      session?.lifecycle === 'starting' ? 'This playback is not ready for that yet.' : 'This playback has already ended.',
    );
  const stale = (session: PlaybackSession) =>
    createErrorResponse('stale_incarnation', 'The playback changed meanwhile.', {
      currentIncarnation: session.incarnation,
    });

  /**
   * pausePlayback, resumePlayback, nextQueueItem and previousQueueItem of a Bluetooth or Spotify session
   * (FR-AUDIO-023, ADR 0125), in the server's order after the `404`: no `queueRevision` (`400`),
   * lifecycle `active`, the incarnation, then the phone connected and taking the control
   * (`409 control_unavailable`). The answer is the session as it is read; what the phone does
   * follows as its own event. A silent phone is `504 phone_no_response`, except for previous,
   * which a phone never confirms.
   */
  async function phoneControl(
    account: MockAccount,
    session: PlaybackSession,
    action: MockPhoneControl,
    body: Record<string, unknown>,
    signal: AbortSignal,
  ): Promise<HttpResponse<PlaybackSession | ErrorResponse>> {
    if (body.queueRevision !== undefined) {
      return validationFailed([{ field: '/queueRevision', problem: 'not_allowed' }]);
    }
    if (session.lifecycle !== 'active') {
      return notActive(session);
    }
    if (body.incarnation !== session.incarnation) {
      return stale(session);
    }
    const { phones } = store.playback;
    if (!phoneStatus(session.sourceStatus) || !phones.controlsOf(session).includes(action)) {
      return createErrorResponse('control_unavailable', 'The source does not take this control now.');
    }
    const unchanged =
      action === 'previous' ||
      (action === 'pause' && session.sourceStatus === 'paused') ||
      (action === 'resume' && session.sourceStatus === 'connected');
    const { mode, timeoutMs } = phones.options(session.id);
    if (!unchanged && mode === 'silent') {
      await delayWithSignal(timeoutMs, signal);
      return store.playback.find(session.id) === session
        ? createErrorResponse('phone_no_response', 'The phone did not confirm the control in time.')
        : notActive();
    }
    const view = store.playback.viewFor(account, session);
    if (!unchanged) {
      phones.obey(session.id, action);
    }
    return HttpResponse.json(view, { status: 200 });
  }

  /**
   * One of the file controls: body `IncarnationBinding` (setRepeatMode: `RepeatChange`,
   * nextQueueItem: `NextBinding`, seekPlayback: `SeekRequest`), answer `SessionControlAccepted`.
   */
  function control(path: string, kind: MockFileControl): HttpHandler {
    const method = kind === 'repeat' ? http.put : http.post;
    return method<SessionParams, never, PlaybackSession | ErrorResponse>(
      endpoint(path),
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
        const problems = [
          ...unknownFieldProblems(body, MEMBERS[kind]),
          ...countProblem(body, 'incarnation', '/incarnation', 0),
          ...(kind === 'seek' ? countProblem(body, 'positionMs', '/positionMs', 0) : []),
          // IR-AUDIO-003: Next may carry the queue revision it was pressed against (optional).
          ...(kind === 'next' && body.queueRevision !== undefined ? countProblem(body, 'queueRevision', '/queueRevision', 0) : []),
          ...(kind === 'repeat' ? modeProblems(body.mode) : []),
        ];
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        const phone = store.playback.find(params.sessionId);
        if (
          (phone?.source.kind === 'bluetooth' || phone?.source.kind === 'spotify') &&
          (kind === 'pause' || kind === 'resume' || kind === 'next' || kind === 'previous') &&
          store.canUseTarget(account, phone.origin)
        ) {
          return phoneControl(account, phone, kind, body, request.signal);
        }
        const found = controllable(account, params.sessionId);
        if ('response' in found) {
          return found.response;
        }
        const { session } = found;
        // `starting`, `stopping`, `ending` and a failed source take no control (G5, FR-AUDIO-017).
        if (session.lifecycle !== 'active' || session.sourceStatus === 'source_error') {
          return notActive(session);
        }
        if (body.incarnation !== session.incarnation) {
          return stale(session);
        }
        if (kind === 'next' && isCount(body.queueRevision, 0)) {
          const current = store.playback.files.queueOf(session).queueRevision;
          if (body.queueRevision !== current) {
            return createErrorResponse('stale_queue_revision', 'The queue changed meanwhile.', {
              currentQueueRevision: current,
            });
          }
        }
        // Pause when paused and resume when playing change nothing and answer the state (G5).
        const idempotent =
          (kind === 'pause' && session.sourceStatus === 'paused') ||
          (kind === 'resume' && session.sourceStatus !== 'paused') ||
          (kind === 'repeat' && (session.file?.repeatMode ?? 'off') === body.mode);
        if (!idempotent) {
          if (kind === 'pause') {
            store.playback.files.pause(session);
          } else if (kind === 'resume') {
            store.playback.files.resume(session);
          } else if (kind === 'repeat') {
            store.playback.files.setRepeat(session, body.mode as RepeatMode);
          } else if (kind === 'seek') {
            // D-231: an unknown duration is `seek_unavailable`, a position at or after it `out_of_range`.
            const outcome = store.playback.files.seek(session, body.positionMs as number);
            if (typeof outcome === 'object') {
              return refused(outcome.refusal);
            }
          } else {
            // At the last item (repeat off) this begins the normal ending: the answer shows `stopping`
            // (FR-AUDIO-017). A library check that timed out answers `409 library_unavailable`.
            const outcome = store.playback.files.go(session, kind);
            if (typeof outcome === 'object') {
              return refused(outcome.refusal);
            }
          }
        }
        return HttpResponse.json(store.playback.viewFor(account, session), { status: 200 });
      },
    );
  }

  /** playQueueItem, body `PlayItemRequest`: the server's order of checks, then `SessionControlAccepted`. */
  const playItem = http.post<SessionParams, never, PlaybackSession | ErrorResponse>(
    endpoint('/playback/sessions/:sessionId/play-item'),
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
      const problems = [
        ...unknownFieldProblems(body, ['incarnation', 'queueRevision', 'position']),
        ...countProblem(body, 'incarnation', '/incarnation', 0),
        ...countProblem(body, 'queueRevision', '/queueRevision', 0),
        ...countProblem(body, 'position', '/position', 0),
      ];
      if (problems.length > 0) {
        return validationFailed(problems);
      }
      const found = controllable(account, params.sessionId);
      if ('response' in found) {
        return found.response;
      }
      const { session } = found;
      if (session.lifecycle !== 'active' || session.sourceStatus === 'source_error') {
        return notActive(session);
      }
      if (body.incarnation !== session.incarnation) {
        return stale(session);
      }
      const current = store.playback.files.queueOf(session).queueRevision;
      if (body.queueRevision !== current) {
        return createErrorResponse('stale_queue_revision', 'The queue changed meanwhile.', {
          currentQueueRevision: current,
        });
      }
      const outcome = store.playback.files.playItem(session, body.position as number);
      if (typeof outcome === 'object') {
        return refused(outcome.refusal);
      }
      return HttpResponse.json(store.playback.viewFor(account, session), { status: 200 });
    },
  );

  return [
    playItem,
    control('/playback/sessions/:sessionId/pause', 'pause'),
    control('/playback/sessions/:sessionId/resume', 'resume'),
    control('/playback/sessions/:sessionId/next', 'next'),
    control('/playback/sessions/:sessionId/previous', 'previous'),
    control('/playback/sessions/:sessionId/repeat', 'repeat'),
    // setSleepTimer: the time is kept and shown; the mock ends nothing by it.
    http.put<SessionParams, { minutes: number | null }>(endpoint('/playback/sessions/:sessionId/sleep'), async ({ request, params }) => {
      const guarded = guard(ctx, request);
      if ('response' in guarded) return guarded.response;
      const session = store.playback.find(params.sessionId);
      const { account } = guarded.caller;
      if (!session || !store.canUseTarget(account, session.origin)) return createErrorResponse('not_found');
      const { minutes } = await request.json();
      Object.assign(session, { sleepAt: minutes === null ? undefined : new Date(Date.now() + minutes * 60_000).toISOString() });
      return HttpResponse.json(store.playback.viewFor(account, session), { status: 200 });
    }),
    control('/playback/sessions/:sessionId/seek', 'seek'),

    http.get<SessionParams, never, Queue | ErrorResponse>(
      endpoint('/playback/sessions/:sessionId/queue'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.sessionId)) {
          return createErrorResponse('invalid_request');
        }
        const found = controllable(guarded.caller.account, params.sessionId);
        if ('response' in found) {
          return found.response;
        }
        if (found.session.lifecycle === 'stopping' || found.session.lifecycle === 'ending') {
          return notActive();
        }
        return HttpResponse.json(
          store.playback.files.queueFor(guarded.caller.account, store.playback.files.queueOf(found.session)),
          { status: 200 },
        );
      },
    ),

    http.post<SessionParams, never, Queue | ErrorResponse>(
      endpoint('/playback/sessions/:sessionId/queue'),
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
        const { problems: editProblems, edit } = editOf(body.edit);
        const problems = [
          ...unknownFieldProblems(body, ['incarnation', 'queueRevision', 'edit']),
          ...countProblem(body, 'incarnation', '/incarnation', 0),
          ...countProblem(body, 'queueRevision', '/queueRevision', 0),
          ...editProblems,
        ];
        if (problems.length > 0 || edit === undefined) {
          return validationFailed(problems);
        }
        const found = controllable(account, params.sessionId);
        if ('response' in found) {
          return found.response;
        }
        const { session } = found;
        // Use on the origin for every edit; an append also needs `library_browse` (FR-AUDIO-013).
        if (edit.op === 'append' && !store.libraries.canBrowse(account)) {
          return createErrorResponse('forbidden', "You don't have permission to add files from libraries.");
        }
        if (session.lifecycle !== 'active' || session.sourceStatus === 'source_error') {
          return notActive(session);
        }
        if (body.incarnation !== session.incarnation) {
          return stale(session);
        }
        const queue = store.playback.files.queueOf(session);
        if (isCount(body.queueRevision, 0) && body.queueRevision !== queue.queueRevision) {
          return createErrorResponse('stale_queue_revision', 'The queue changed meanwhile.', {
            currentQueueRevision: queue.queueRevision,
          });
        }
        if (edit.op === 'append' && store.libraries.find(edit.libraryId) !== undefined) {
          // Effective Use on the source library (a grant or publication, FR-PERM-004); an unknown
          // library keeps the answer of the file store.
          const gate = store.libraries.requireLibraryUse(account, edit.libraryId);
          if ('error' in gate) {
            return createErrorResponse('not_found');
          }
          if (account.isAdmin && gate.library.enabled && !gate.library.published) {
            return createErrorResponse('library_unavailable', 'The library is not published.');
          }
        }
        const outcome = store.playback.files.edit(session, edit);
        if ('refusal' in outcome) {
          return refused(outcome.refusal);
        }
        return HttpResponse.json(store.playback.files.queueFor(account, outcome.queue), { status: 200 });
      },
    ),
  ];
}
