import { http, HttpResponse, type HttpHandler } from 'msw';
import type { ErrorResponse, PlanPosition, RoomPlan } from '../../api';
import { PLAN_LIMIT, type MockRoomPlan } from '../roomPlans';
import type { MockSpeaker } from '../speakers';
import {
  abortedAfterDelay,
  type Caller,
  createErrorResponse,
  type ContractFieldProblem,
  guard,
  isUuid,
  readJsonObject,
  type RoomParams,
  type RouteContext,
  type SpeakerParams,
  unknownFieldProblems,
  validationFailed,
} from './common';

interface RoomSpeakerParams extends RoomParams, SpeakerParams {}

/**
 * Whole number within `min..max`, as the schema says: a missing or null member is `required`, a
 * non-integer or non-number `invalid_type`, a value outside the range `out_of_range`.
 */
function intProblems(
  body: Record<string, unknown>,
  keys: readonly string[],
  min: number,
): { problems: ContractFieldProblem[]; values: Record<string, number> } {
  const problems: ContractFieldProblem[] = unknownFieldProblems(body, keys);
  const values: Record<string, number> = {};
  for (const key of keys) {
    const value = body[key];
    if (value === undefined || value === null) {
      problems.push({ field: `/${key}`, problem: 'required' });
    } else if (typeof value !== 'number' || !Number.isInteger(value)) {
      problems.push({ field: `/${key}`, problem: 'invalid_type' });
    } else if (value < min || value > PLAN_LIMIT) {
      problems.push({ field: `/${key}`, problem: 'out_of_range' });
    } else {
      values[key] = value;
    }
  }
  return { problems, values };
}

/** The edges stay allowed: a point is outside only beyond the rectangle (Q9: the field names the axis). */
function outsideProblems(plan: MockRoomPlan, values: Record<string, number>): ContractFieldProblem[] {
  const outside: ContractFieldProblem[] = [];
  if (values.x! > plan.width) {
    outside.push({ field: '/x', problem: 'out_of_range' });
  }
  if (values.y! > plan.height) {
    outside.push({ field: '/y', problem: 'out_of_range' });
  }
  return outside;
}

/**
 * getRoomPlan, putRoomPlan, deleteRoomPlan, setRoomSpeakerPosition, clearRoomSpeakerPosition and
 * the deprecated room-less setSpeakerPosition, clearSpeakerPosition: the room plan operations of A4 (server/docs/internals.md, "Rooms", room plans and speaker positions), against
 * the mock store. Check order as the server does it: path ID, body (schema), then the item lookup
 * (`404`), then the rights (`403`), then the state rules.
 */
export function createRoomPlanRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  function viewOf(caller: Caller, roomId: string, plan: MockRoomPlan): RoomPlan {
    // Positions only for member speakers the caller can use (the filter is a safeguard, FR-PERM-007).
    const positions = [...plan.positions]
      .filter(
        ([speakerId]) =>
          store.findSpeaker(speakerId)?.roomId === roomId &&
          store.rightsOnSpeaker(caller.account, speakerId).use,
      )
      .sort(([a], [b]) => (a < b ? -1 : 1))
      .map(([speakerId, position]) => ({ speakerId, x: position.x, y: position.y }));
    return { roomId, width: plan.width, height: plan.height, positions };
  }

  /** No room or no Use is `404`; Use without Manage is reported in `manage` (FR-PERM-004). */
  function findRoom(caller: Caller, roomId: string) {
    const exists = store.permissions.findRoom(roomId) !== undefined;
    const rights = exists ? store.rightsOnRoom(caller.account, roomId) : null;
    return rights?.use ? { manage: rights.manage } : null;
  }

  function roomErrorFor(caller: Caller, roomId: string, needManage: boolean) {
    const found = findRoom(caller, roomId);
    if (found === null) {
      return createErrorResponse('not_found');
    }
    if (needManage && !found.manage) {
      return createErrorResponse('forbidden', 'You need Manage on this room.');
    }
    return null;
  }

  type SpeakerFound =
    | { readonly speaker: MockSpeaker; readonly roomId: string }
    | { readonly response: HttpResponse<ErrorResponse> };

  /**
   * `lockSpeakerForPosition`: unknown speaker or no Use `404`; Use without Manage `403`; no room
   * `400` (field "", `unknown_room`); a room the caller cannot manage `403`.
   */
  function findPositionSpeaker(caller: Caller, speakerId: string): SpeakerFound {
    const speaker = store.findSpeaker(speakerId);
    const rights = speaker ? store.rightsOnSpeaker(caller.account, speakerId) : null;
    if (!speaker || !rights?.use) {
      return { response: createErrorResponse('not_found') };
    }
    if (!rights.manage) {
      return { response: createErrorResponse('forbidden', 'You need Manage on this speaker.') };
    }
    if (speaker.roomId === null) {
      return { response: validationFailed([{ field: '', problem: 'unknown_room' }]) };
    }
    if (!store.rightsOnRoom(caller.account, speaker.roomId).manage) {
      return { response: createErrorResponse('forbidden', 'You need Manage on the speaker\'s room.') };
    }
    return { speaker, roomId: speaker.roomId };
  }

  type RoomSpeakerFound =
    | { readonly speaker: MockSpeaker; readonly plan: MockRoomPlan }
    | { readonly response: HttpResponse<ErrorResponse> };

  /**
   * setRoomSpeakerPosition / clearRoomSpeakerPosition (1.8.0, D-206), in the server's order
   * (BUG-041): a room or speaker the caller cannot see is `404`; Manage on the room and on the
   * speaker is needed (`403`); a speaker assigned elsewhere (another device moved it) is
   * `409 speaker_not_in_room`; only then is a room without a plan `404`.
   */
  function findRoomSpeaker(caller: Caller, roomId: string, speakerId: string): RoomSpeakerFound {
    const room = findRoom(caller, roomId);
    const speaker = store.findSpeaker(speakerId);
    const speakerRights = speaker ? store.rightsOnSpeaker(caller.account, speakerId) : null;
    if (room === null || !speaker || !speakerRights?.use) {
      return { response: createErrorResponse('not_found') };
    }
    if (!room.manage) {
      return { response: createErrorResponse('forbidden', 'You need Manage on this room.') };
    }
    if (!speakerRights.manage) {
      return { response: createErrorResponse('forbidden', 'You need Manage on this speaker.') };
    }
    if (speaker.roomId !== roomId) {
      return {
        response: createErrorResponse('speaker_not_in_room', 'This speaker is no longer in this room.'),
      };
    }
    const plan = store.getRoomPlan(roomId);
    if (plan === undefined) {
      return { response: createErrorResponse('not_found') };
    }
    return { speaker, plan };
  }

  return [
    http.put<RoomSpeakerParams, never, PlanPosition | ErrorResponse>(
      endpoint('/rooms/:roomId/plan/positions/:speakerId'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.roomId) || !isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { problems, values } = intProblems(parsed.body, ['x', 'y'], 0);
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        const found = findRoomSpeaker(guarded.caller, params.roomId, params.speakerId);
        if ('response' in found) {
          return found.response;
        }
        const outside = outsideProblems(found.plan, values);
        if (outside.length > 0) {
          return validationFailed(outside);
        }
        const position = { x: values.x!, y: values.y! };
        store.setPositionAndEmit(found.speaker.id, params.roomId, position);
        return HttpResponse.json<PlanPosition>(position, { status: 200 });
      },
    ),

    http.delete<RoomSpeakerParams, never, null | ErrorResponse>(
      endpoint('/rooms/:roomId/plan/positions/:speakerId'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.roomId) || !isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        const found = findRoomSpeaker(guarded.caller, params.roomId, params.speakerId);
        if ('response' in found) {
          return found.response;
        }
        // Cleared, or there was no position: 204 either way, an event only when something changed.
        store.setPositionAndEmit(found.speaker.id, params.roomId, null);
        return new HttpResponse(null, { status: 204 });
      },
    ),

    http.get<RoomParams, never, RoomPlan | ErrorResponse>(
      endpoint('/rooms/:roomId/plan'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { caller } = guarded;
        if (!isUuid(params.roomId)) {
          return createErrorResponse('invalid_request');
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        const error = roomErrorFor(caller, params.roomId, false);
        if (error) {
          return error;
        }
        const plan = store.getRoomPlan(params.roomId);
        if (plan === undefined) {
          // A room without a plan answers like a missing one (the contract's `404 not_found`).
          return createErrorResponse('not_found');
        }
        return HttpResponse.json(viewOf(caller, params.roomId, plan), { status: 200 });
      },
    ),

    http.put<RoomParams, never, RoomPlan | ErrorResponse>(
      endpoint('/rooms/:roomId/plan'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { caller } = guarded;
        if (!isUuid(params.roomId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { problems, values } = intProblems(parsed.body, ['width', 'height'], 1);
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        const error = roomErrorFor(caller, params.roomId, true);
        if (error) {
          return error;
        }
        const plan = store.putRoomPlanAndEmit(params.roomId, values.width!, values.height!);
        return HttpResponse.json(viewOf(caller, params.roomId, plan), { status: 200 });
      },
    ),

    http.delete<RoomParams, never, null | ErrorResponse>(endpoint('/rooms/:roomId/plan'), async ({ request, params }) => {
      const guarded = guard(ctx, request);
      if ('response' in guarded) {
        return guarded.response;
      }
      if (!isUuid(params.roomId)) {
        return createErrorResponse('invalid_request');
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      const error = roomErrorFor(guarded.caller, params.roomId, true);
      if (error) {
        return error;
      }
      // A delete without a plan is a silent 204.
      store.deleteRoomPlanAndEmit(params.roomId);
      return new HttpResponse(null, { status: 204 });
    }),

    http.put<SpeakerParams, never, PlanPosition | ErrorResponse>(
      endpoint('/speakers/:speakerId/position'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { caller } = guarded;
        if (!isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { problems, values } = intProblems(parsed.body, ['x', 'y'], 0);
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        const found = findPositionSpeaker(caller, params.speakerId);
        if ('response' in found) {
          return found.response;
        }
        const plan = store.getRoomPlan(found.roomId);
        if (plan === undefined) {
          return validationFailed([{ field: '', problem: 'required' }]);
        }
        const outside = outsideProblems(plan, values);
        if (outside.length > 0) {
          return validationFailed(outside);
        }
        const position = { x: values.x!, y: values.y! };
        store.setPositionAndEmit(found.speaker.id, found.roomId, position);
        return HttpResponse.json<PlanPosition>(position, { status: 200 });
      },
    ),

    http.delete<SpeakerParams, never, null | ErrorResponse>(
      endpoint('/speakers/:speakerId/position'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.speakerId)) {
          return createErrorResponse('invalid_request');
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        const found = findPositionSpeaker(guarded.caller, params.speakerId);
        if ('response' in found) {
          return found.response;
        }
        // Cleared, or there was no position (or no plan): 204 either way, an event only when something changed.
        store.setPositionAndEmit(found.speaker.id, found.roomId, null);
        return new HttpResponse(null, { status: 204 });
      },
    ),
  ];
}
