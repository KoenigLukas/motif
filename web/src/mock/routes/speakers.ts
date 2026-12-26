import { http, HttpResponse, type HttpHandler } from 'msw';
import {
  codePointLength,
  type ErrorResponse,
  type MediaPathTest,
  type PlaybackSession,
  type PlaybackSummary,
  type RemovalResult,
  type RoomAssignment,
  type Speaker,
  type SpeakerLogLines,
  type SpeakerOutputs,
} from '../../api';
import type { EventAudience } from '../events';
import type { MockSpeaker } from '../speakers';
import { normalizePairingCode } from '../store';
import type { MockAccount } from '../world';
import {
  type Caller,
  createErrorResponse,
  delayWithSignal,
  type ContractFieldProblem,
  guard,
  isUuid,
  nameDescriptionProblems,
  nameShapeProblems,
  readJsonObject,
  type RouteContext,
  type SpeakerParams,
  unknownFieldProblems,
  validationFailed,
} from './common';
import { toIso } from '../ids';

const OUTPUT_ID_PATTERN = /^[A-Za-z0-9._:-]{1,64}$/;
const DEFAULT_LOG_LIMIT = 200;
const MAX_LOG_LIMIT = 1000;
/** The media engine release of the mock server and its online speakers (CON-AUDIO-001). */
const ENGINE_VERSION = '0.31.0';

type FoundSpeaker =
  | { readonly speaker: MockSpeaker; readonly manage: boolean }
  | { readonly response: HttpResponse<ErrorResponse> };

/**
 * listSpeakers, getSpeaker, updateSpeaker, removeSpeaker, listSpeakerOutputs, selectSpeakerOutput,
 * testSpeakerMediaPath, getSpeakerLogs: the speaker operations of A3 (server/docs/internals.md), against the mock store.
 */
export function createSpeakerRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  /** The session a speaker is in (as a member or as the origin), whatever its lifecycle. */
  function sessionOf(speakerId: string): PlaybackSession | undefined {
    return store.playback.sessionOfSpeaker(speakerId);
  }

  function playbackOf(account: MockAccount, speaker: MockSpeaker): PlaybackSummary {
    return store.playback.speakerSummary(account, speaker.id);
  }

  function roomAssignmentOf(account: MockAccount, speaker: MockSpeaker): RoomAssignment {
    if (speaker.roomId === null) {
      return { state: 'none' };
    }
    if (!store.rightsOnRoom(account, speaker.roomId).use) {
      return { state: 'hidden' };
    }
    return {
      state: 'assigned',
      room: { id: speaker.roomId, name: store.permissions.findRoom(speaker.roomId)?.name ?? 'Room' },
    };
  }

  function viewOf(account: MockAccount, speaker: MockSpeaker): Speaker {
    const rights = store.rightsOnSpeaker(account, speaker.id);
    return {
      id: speaker.id,
      name: speaker.name,
      description: speaker.description,
      roomAssignment: roomAssignmentOf(account, speaker),
      online: speaker.online,
      ...(account.isAdmin
        ? { lastHeartbeatAt: speaker.lastHeartbeatAt, identityConflict: speaker.identityConflict }
        : {}),
      savedVolume: speaker.savedVolume,
      outputId: speaker.selectedOutputId,
      playback: playbackOf(account, speaker),
      rights,
    };
  }

  function outputsOf(speaker: MockSpeaker): SpeakerOutputs {
    return {
      outputs: speaker.outputs.map((output) => ({ id: output.id, label: output.label })),
      selectedOutputId: speaker.selectedOutputId,
    };
  }

  /** Path ID, then no adopted speaker or no Use `404` (FR-PERM-004), Use without Manage reported in `manage`. */
  function find(caller: Caller, speakerId: string): FoundSpeaker {
    if (!isUuid(speakerId)) {
      return { response: createErrorResponse('invalid_request') };
    }
    const speaker = store.findSpeaker(speakerId);
    const rights = speaker ? store.rightsOnSpeaker(caller.account, speakerId) : null;
    if (!speaker || !rights?.use) {
      return { response: createErrorResponse('not_found') };
    }
    return { speaker, manage: rights.manage };
  }

  function findManaged(caller: Caller, speakerId: string): FoundSpeaker {
    const found = find(caller, speakerId);
    if ('response' in found) {
      return found;
    }
    return found.manage
      ? found
      : { response: createErrorResponse('forbidden', 'You need Manage on this speaker.') };
  }

  /** Users with Use on the target of a session, plus administrators (the audience of its events). */
  function sessionAudience(session: PlaybackSession): EventAudience {
    return {
      userIds: store
        .getWorld()
        .accounts.filter((a) => !a.isAdmin && store.canUseTarget(a, session.origin))
        .map((a) => a.id),
      admins: true,
    };
  }

  /** The node call of listSpeakerOutputs and selectSpeakerOutput: refused while the speaker is offline. */
  function nodeCallFailure(speaker: MockSpeaker): HttpResponse<ErrorResponse> | null {
    const details = { speakerIds: [speaker.id] };
    if (!speaker.online) {
      return createErrorResponse('speaker_offline', `${speaker.name} is offline.`, details);
    }
    return null;
  }

  /** An offline speaker fails the first stage, so the later ones are not tested. */
  function mediaPathOf(speaker: MockSpeaker): MediaPathTest {
    const testedAt = toIso(Date.now());
    return speaker.online
      ? {
          testedAt,
          controlChannel: 'reachable',
          mediaPort: 'reachable',
          mediaClient: 'connected',
          engineVersions: 'match',
          serverEngineVersion: ENGINE_VERSION,
          nodeEngineVersion: ENGINE_VERSION,
        }
      : {
          testedAt,
          controlChannel: 'unreachable',
          mediaPort: 'not_tested',
          mediaClient: 'not_tested',
          engineVersions: 'unknown',
          serverEngineVersion: ENGINE_VERSION,
          nodeEngineVersion: null,
        };
  }

  function speakerChanged(id: string) {
    return { type: 'resource_changed', resourceType: 'speaker', resourceId: id } as const;
  }

  return [
    http.get<never, never, { items: Speaker[] } | ErrorResponse>(
      endpoint('/speakers'),
      async ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        // The scenario delay applies as in listPlaybackSessions (slow-load).
        const { delayMs } = store.getState();
        if (delayMs > 0) {
          await delayWithSignal(delayMs, request.signal);
          if (request.signal.aborted) {
            return HttpResponse.error();
          }
        }
        const { account } = guarded.caller;
        const items = store
          .getSpeakers()
          .filter((speaker) => store.rightsOnSpeaker(account, speaker.id).use)
          .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()))
          .map((speaker) => viewOf(account, speaker));
        return HttpResponse.json({ items }, { status: 200 });
      },
    ),

    http.get<SpeakerParams, never, Speaker | ErrorResponse>(
      endpoint('/speakers/:speakerId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const found = find(guarded.caller, params.speakerId);
        if ('response' in found) {
          return found.response;
        }
        return HttpResponse.json(viewOf(guarded.caller.account, found.speaker), { status: 200 });
      },
    ),

    // setSpeakerSessionVolume (C5.2): Use on the speaker is the only right (FR-AUDIO-009); the body has no incarnation.
    http.put<SpeakerParams, never, Speaker | ErrorResponse>(
      endpoint('/speakers/:speakerId/session-volume'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { account } = guarded.caller;
        if (!isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const problems = unknownFieldProblems(body, ['volume']);
        if (!Number.isInteger(body.volume)) {
          problems.push({ field: '/volume', problem: body.volume === undefined ? 'required' : 'invalid_type' });
        } else if ((body.volume as number) < 0 || (body.volume as number) > 100) {
          problems.push({ field: '/volume', problem: 'out_of_range' });
        }
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        const found = find(guarded.caller, params.speakerId);
        if ('response' in found) {
          return found.response;
        }
        const { speaker } = found;
        if (!speaker.online) {
          return createErrorResponse('speaker_offline', `${speaker.name} is offline.`, { speakerIds: [speaker.id] });
        }
        const session = sessionOf(speaker.id);
        const member = session?.members.find((m) => m.speaker.id === speaker.id);
        if (session === undefined || member === undefined || session.lifecycle !== 'active') {
          return createErrorResponse('session_not_active', 'This speaker is not playing in an active session.');
        }
        store.playback.applyIndividualVolume(session, member, body.volume as number);
        return HttpResponse.json(viewOf(account, speaker), { status: 200 });
      },
    ),

    http.patch<SpeakerParams, never, Speaker | ErrorResponse>(
      endpoint('/speakers/:speakerId'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { account } = guarded.caller;
        if (!isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;

        // Schema level: members and types (the generated types cannot tell omitted from null).
        const members = Object.keys(body);
        const shape: ContractFieldProblem[] = members
          .filter((key) => !['name', 'description', 'roomId', 'savedVolume'].includes(key))
          .map((key) => ({ field: `/${key}`, problem: 'unknown_member' }));
        if (shape.length === 0 && members.length === 0) {
          shape.push({ field: '', problem: 'empty' });
        }
        if ('name' in body && typeof body.name !== 'string') {
          shape.push({ field: '/name', problem: body.name === null ? 'required' : 'invalid_type' });
        }
        if ('description' in body && body.description !== null && typeof body.description !== 'string') {
          shape.push({ field: '/description', problem: 'invalid_type' });
        }
        if ('savedVolume' in body && !Number.isInteger(body.savedVolume)) {
          shape.push({ field: '/savedVolume', problem: 'invalid_type' });
        }
        if ('roomId' in body && body.roomId !== null && typeof body.roomId !== 'string') {
          shape.push({ field: '/roomId', problem: 'invalid_type' });
        } else if (typeof body.roomId === 'string' && !isUuid(body.roomId)) {
          shape.push({ field: '/roomId', problem: 'invalid_format' });
        }
        if (shape.length > 0) {
          return validationFailed(shape);
        }

        const found = findManaged(guarded.caller, params.speakerId);
        if ('response' in found) {
          return found.response;
        }
        const { speaker } = found;

        // Field rules.
        const { problems, name } = nameDescriptionProblems(body, { nameMax: 100, descriptionMax: 1000 });
        if (
          typeof body.savedVolume === 'number' &&
          (body.savedVolume < 0 || body.savedVolume > 100)
        ) {
          problems.push({ field: '/savedVolume', problem: 'out_of_range' });
        }
        if (problems.length > 0) {
          return validationFailed(problems);
        }

        // Room change: an unknown or invisible new room is `400`; Manage on both rooms; no session on either.
        const newRoomId = 'roomId' in body ? (body.roomId as string | null) : speaker.roomId;
        const roomChanged = newRoomId !== speaker.roomId;
        if (roomChanged) {
          // An unknown room has no rights, administrators included, so `use` covers both.
          if (newRoomId !== null && !store.rightsOnRoom(account, newRoomId).use) {
            return validationFailed([{ field: '/roomId', problem: 'unknown_room' }]);
          }
          if (newRoomId !== null && !store.rightsOnRoom(account, newRoomId).manage) {
            return createErrorResponse('forbidden', 'You need Manage on the new room.');
          }
          if (speaker.roomId !== null && !store.rightsOnRoom(account, speaker.roomId).manage) {
            return createErrorResponse('forbidden', 'You need Manage on the current room.');
          }
          // Any room session blocks, whatever its lifecycle: `starting` counts as active, as in
          // A3's SpeakerInLiveSession.
          const affected = [speaker.roomId, newRoomId].filter((id): id is string => id !== null);
          if (
            store
              .getPlaybackSessions()
              .some((session) => session.origin.kind === 'room' && affected.includes(session.origin.id))
          ) {
            return createErrorResponse('target_playing', 'A session is playing in an affected room.');
          }
        }

        // A changed saved volume needs the speaker online (FR-AUDIO-005).
        if (typeof body.savedVolume === 'number' && body.savedVolume !== speaker.savedVolume && !speaker.online) {
          return createErrorResponse('speaker_offline', `${speaker.name} is offline.`, { speakerIds: [speaker.id] });
        }

        // Names are unique among adopted speakers, compared case-insensitively.
        if (
          name !== undefined &&
          store
            .getSpeakers()
            .some((other) => other.id !== speaker.id && other.name.toLowerCase() === name.toLowerCase())
        ) {
          return createErrorResponse('name_taken', `A speaker called "${name}" already exists.`);
        }

        const before = store.speakerAudience(speaker.id);
        let lostPositionIn: string | null = null;
        store.mutateAndEmit(
          () => {
            if (roomChanged) {
              // Changing the room clears the speaker's plan position (data model trigger).
              lostPositionIn = store.dropPositionOf(speaker.id);
            }
            if (name !== undefined) {
              speaker.name = name;
            }
            if ('description' in body) {
              speaker.description =
                body.description === null || body.description === '' ? null : (body.description as string);
            }
            if (typeof body.savedVolume === 'number') {
              speaker.savedVolume = body.savedVolume;
            }
            speaker.roomId = newRoomId;
          },
          speakerChanged(speaker.id),
          {
            // Before and after combined when Use can move with the room (A3 `AnyOf`).
            audience: roomChanged
              ? store.mergeAudiences(before, store.speakerAudience(speaker.id))
              : before,
          },
        );
        store.emitRoomPlansChanged([lostPositionIn]);
        // Applied at once as the individual level; the master stays (FR-AUDIO-005).
        const session = sessionOf(speaker.id);
        const member = session?.members.find((m) => m.speaker.id === speaker.id);
        if (typeof body.savedVolume === 'number' && speaker.online && member && session?.lifecycle === 'active') {
          store.playback.applyIndividualVolume(session, member, body.savedVolume);
        }
        return HttpResponse.json(viewOf(account, speaker), { status: 200 });
      },
    ),

    http.delete<SpeakerParams, never, RemovalResult | ErrorResponse>(
      endpoint('/speakers/:speakerId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { account } = guarded.caller;
        const found = findManaged(guarded.caller, params.speakerId);
        if ('response' in found) {
          return found.response;
        }
        const { speaker } = found;
        const session = sessionOf(speaker.id);
        // The session is ended first; its target needs Use too (FR-SPKR-005, D-036).
        if (session !== undefined && !store.canUseTarget(account, session.origin)) {
          return createErrorResponse('forbidden', 'You need Use on the target of the speaker’s session.');
        }
        if (session !== undefined && store.playback.removalStopFails(session)) {
          // A member refuses the stop, so the removal does not start: the speaker and its session stay.
          // As the server: 502 node_refused naming the session and the refusing members (D-159).
          return createErrorResponse('node_refused', 'The playback could not be stopped.', {
            sessionId: session.id,
            speakerIds: store.playback
              .stopResultOf(session)
              .members.filter((member) => member.result === 'refused')
              .map((member) => member.speakerId),
          });
        }
        const snapshot = store.speakerAudience(speaker.id);
        const sessionAudienceNow = session === undefined ? undefined : sessionAudience(session);
        const otherMembers =
          session === undefined
            ? []
            : session.members.map((member) => member.speaker.id).filter((id) => id !== speaker.id);
        // An offline member cannot confirm its cleanup (D-048).
        const stoppedSession: RemovalResult['stoppedSession'] =
          session === undefined ? null : store.playback.stopResultOf(session);
        // The session ends first, then the speaker goes; the session's event goes to the users
        // who can use its target, the speaker's to the snapshot audience (A3 `SpeakerAudience`).
        store.mutateAndEmit(
          () => {
            if (session !== undefined) {
              store.endPlaybackSession(session.id);
            }
            store.deleteSpeakerRecord(speaker.id);
          },
          [],
        );
        if (session !== undefined && sessionAudienceNow !== undefined) {
          store.getEventHub().emit(
            { type: 'resource_deleted', resourceType: 'playbackSession', resourceId: session.id },
            { audience: sessionAudienceNow },
          );
          // The other members of the ended session are idle again.
          store.playback.emitSpeakers(otherMembers);
        }
        store
          .getEventHub()
          .emit(
            { type: 'resource_deleted', resourceType: 'speaker', resourceId: speaker.id },
            { audience: snapshot },
          );
        return HttpResponse.json<RemovalResult>({ stoppedSession }, { status: 200 });
      },
    ),

    http.get<SpeakerParams, never, SpeakerOutputs | ErrorResponse>(
      endpoint('/speakers/:speakerId/outputs'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const found = find(guarded.caller, params.speakerId);
        if ('response' in found) {
          return found.response;
        }
        const failure = nodeCallFailure(found.speaker);
        if (failure) {
          return failure;
        }
        return HttpResponse.json(outputsOf(found.speaker), { status: 200 });
      },
    ),

    http.put<SpeakerParams, never, SpeakerOutputs | ErrorResponse>(
      endpoint('/speakers/:speakerId/outputs'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const shape: ContractFieldProblem[] = Object.keys(body)
          .filter((key) => key !== 'outputId')
          .map((key) => ({ field: `/${key}`, problem: 'unknown_member' }));
        if (typeof body.outputId !== 'string') {
          shape.push({
            field: '/outputId',
            problem: body.outputId === undefined || body.outputId === null ? 'required' : 'invalid_type',
          });
        } else if (!OUTPUT_ID_PATTERN.test(body.outputId)) {
          shape.push({ field: '/outputId', problem: 'invalid_format' });
        }
        if (shape.length > 0) {
          return validationFailed(shape);
        }
        const found = findManaged(guarded.caller, params.speakerId);
        if ('response' in found) {
          return found.response;
        }
        const { speaker } = found;
        if (sessionOf(speaker.id) !== undefined) {
          return createErrorResponse(
            'speaker_not_idle',
            'The output can only be changed while the speaker is idle.',
          );
        }
        const failure = nodeCallFailure(speaker);
        if (failure) {
          return failure;
        }
        const outputId = body.outputId as string;
        if (!speaker.outputs.some((output) => output.id === outputId)) {
          return createErrorResponse('output_unknown', 'The speaker does not offer that output.');
        }
        store.mutateAndEmit(
          () => {
            speaker.selectedOutputId = outputId;
          },
          speakerChanged(speaker.id),
          { audience: store.speakerAudience(speaker.id) },
        );
        return HttpResponse.json(outputsOf(speaker), { status: 200 });
      },
    ),

    http.post<SpeakerParams, never, Speaker | ErrorResponse>(
      endpoint('/pending-speakers/:speakerId/adopt'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        const { account } = guarded.caller;
        if (!isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;

        // Members and fields (A3: before any lookup).
        const problems: ContractFieldProblem[] = Object.keys(body)
          .filter((key) => !['pairingCode', 'name', 'roomId'].includes(key))
          .map((key) => ({ field: `/${key}`, problem: 'unknown_member' }));
        problems.push(...nameShapeProblems(body, true));
        const checked = nameDescriptionProblems(body, { nameMax: 100 });
        problems.push(...checked.problems);
        const name = checked.name ?? '';
        if (typeof body.pairingCode !== 'string') {
          problems.push({
            field: '/pairingCode',
            problem:
              body.pairingCode === undefined || body.pairingCode === null ? 'required' : 'invalid_type',
          });
        } else if (codePointLength(body.pairingCode) < 4) {
          problems.push({ field: '/pairingCode', problem: 'too_short' });
        } else if (codePointLength(body.pairingCode) > 32) {
          problems.push({ field: '/pairingCode', problem: 'too_long' });
        }
        if ('roomId' in body && body.roomId !== null && typeof body.roomId !== 'string') {
          problems.push({ field: '/roomId', problem: 'invalid_type' });
        } else if (typeof body.roomId === 'string' && !isUuid(body.roomId)) {
          problems.push({ field: '/roomId', problem: 'invalid_format' });
        }
        if (problems.length > 0) {
          return validationFailed(problems);
        }

        // A3 order: no such speaker, not pending, code, room, name. A refusal changes nothing.
        const pending = store.findPendingSpeaker(params.speakerId);
        if (pending === undefined) {
          return store.findSpeaker(params.speakerId) !== undefined || store.isRejected(params.speakerId)
            ? createErrorResponse('speaker_not_pending', 'Another administrator has already handled this speaker.')
            : createErrorResponse('not_found');
        }
        const pairing = store.getPairing(pending.id);
        const typed = normalizePairingCode(body.pairingCode as string);
        if (pairing === undefined || pairing.expired || typed === null || typed !== pairing.code) {
          return createErrorResponse(
            'pairing_code_invalid',
            'That pairing code does not match this speaker, or it has expired.',
          );
        }
        const roomId = (body.roomId as string | null | undefined) ?? null;
        // An unknown room has no rights, administrators included, so `use` covers both.
        if (roomId !== null && !store.rightsOnRoom(account, roomId).use) {
          return validationFailed([{ field: '/roomId', problem: 'unknown_room' }]);
        }
        if (store.getSpeakers().some((other) => other.name.toLowerCase() === name.toLowerCase())) {
          return createErrorResponse('name_taken', `A speaker called "${name}" already exists.`);
        }

        // The pending entry goes, the speaker appears (offline until its first heartbeat).
        const speaker = store.mutateAndEmit(
          () => {
            store.removePendingSpeaker(pending.id, false);
            return store.addSpeaker({
              id: pending.id,
              name,
              description: null,
              roomId,
              online: false,
              lastHeartbeatAt: null,
              savedVolume: 100,
              outputs: [],
              selectedOutputId: null,
              logs: null,
            });
          },
          { type: 'resource_deleted', resourceType: 'pendingSpeaker', resourceId: pending.id },
          { audience: { admins: true } },
        );
        store
          .getEventHub()
          .emit(speakerChanged(speaker.id), { audience: store.speakerAudience(speaker.id) });
        return HttpResponse.json(viewOf(account, speaker), { status: 200 });
      },
    ),

    http.post<SpeakerParams, never, null | ErrorResponse>(
      endpoint('/pending-speakers/:speakerId/reject'),
      ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        if (store.findPendingSpeaker(params.speakerId) === undefined) {
          return store.findSpeaker(params.speakerId) !== undefined || store.isRejected(params.speakerId)
            ? createErrorResponse('speaker_not_pending', 'Another administrator has already handled this speaker.')
            : createErrorResponse('not_found');
        }
        store.mutateAndEmit(
          () => store.removePendingSpeaker(params.speakerId, true),
          { type: 'resource_deleted', resourceType: 'pendingSpeaker', resourceId: params.speakerId },
          { audience: { admins: true } },
        );
        return new HttpResponse(null, { status: 204 });
      },
    ),

    http.post<SpeakerParams, never, MediaPathTest | ErrorResponse>(
      endpoint('/speakers/:speakerId/media-path-test'),
      ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        const speaker = store.findSpeaker(params.speakerId);
        if (!speaker) {
          return createErrorResponse('not_found');
        }
        return HttpResponse.json(mediaPathOf(speaker), { status: 200 });
      },
    ),

    http.get<SpeakerParams, never, SpeakerLogLines | ErrorResponse>(
      endpoint('/speakers/:speakerId/logs'),
      ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        const rawLimit = new URL(request.url).searchParams.get('limit');
        let limit = DEFAULT_LOG_LIMIT;
        if (rawLimit !== null) {
          limit = /^-?\d+$/.test(rawLimit) ? Number(rawLimit) : Number.NaN;
          if (!Number.isInteger(limit) || limit < 1 || limit > MAX_LOG_LIMIT) {
            return createErrorResponse('invalid_request', 'limit must be from 1 to 1000.');
          }
        }
        const speaker = store.findSpeaker(params.speakerId);
        if (!speaker) {
          return createErrorResponse('not_found');
        }
        const lines = speaker.logs ?? [];
        return HttpResponse.json<SpeakerLogLines>(
          {
            speakerId: speaker.id,
            lines: lines.slice(-limit).map((line) => ({ ...line })),
          },
          { status: 200 },
        );
      },
    ),
  ];
}
