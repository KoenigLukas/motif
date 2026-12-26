import { http, HttpResponse, type HttpHandler } from 'msw';
import type { ErrorResponse, PlaybackSummary, RemovalResult, Room } from '../../api';
import { newId } from '../ids';
import type { MockRoom } from '../permissions';
import {
  abortedAfterDelay,
  byName,
  type Caller,
  createErrorResponse,
  type ContractFieldProblem,
  guard,
  isUuid,
  nameDescriptionProblems,
  nameDescriptionShapeProblems,
  readJsonObject,
  type RoomParams,
  symbolProblems,
  symbolShapeRefusal,
  type RouteContext,
  unknownFieldProblems,
  validationFailed,
} from './common';

type FoundRoom =
  | { readonly room: MockRoom; readonly manage: boolean }
  | { readonly response: HttpResponse<ErrorResponse> };

/**
 * listRooms, createRoom, getRoom, updateRoom, deleteRoom, changeRoomMembers: the room operations
 * of A4 (server/docs/internals.md, "Rooms"), against the mock store. The room plan operations
 * are in roomPlan.ts (C4.12).
 */
export function createRoomRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  function playbackOf(caller: Caller, room: MockRoom): PlaybackSummary {
    return store.playback.itemSummary(caller.account, { kind: 'room', id: room.id });
  }

  function viewOf(caller: Caller, room: MockRoom): Room {
    const members = store.permissions
      .roomMemberIds(room.id)
      .map((id) => store.findSpeaker(id)!)
      .sort(byName)
      .map((speaker) => ({ id: speaker.id, name: speaker.name, online: speaker.online }));
    return {
      id: room.id,
      name: room.name,
      description: room.description,
      symbol: room.symbol ?? null,
      members,
      hasPlan: store.hasRoomPlan(room.id),
      playback: playbackOf(caller, room),
      rights: store.rightsOnRoom(caller.account, room.id),
    };
  }

  /** Path ID, then no room or no Use `404` (FR-PERM-004, a hidden room reads as a missing one). */
  function find(caller: Caller, roomId: string): FoundRoom {
    if (!isUuid(roomId)) {
      return { response: createErrorResponse('invalid_request') };
    }
    const room = store.permissions.findRoom(roomId);
    const rights = room ? store.rightsOnRoom(caller.account, roomId) : null;
    if (!room || !rights?.use) {
      return { response: createErrorResponse('not_found') };
    }
    return { room, manage: rights.manage };
  }

  function findManaged(caller: Caller, roomId: string): FoundRoom {
    const found = find(caller, roomId);
    if ('response' in found) {
      return found;
    }
    return found.manage
      ? found
      : { response: createErrorResponse('forbidden', 'You need Manage on this room.') };
  }

  function nameTaken(name: string, exceptId?: string): boolean {
    return store.rooms.some(
      (other) => other.id !== exceptId && other.name.toLowerCase() === name.toLowerCase(),
    );
  }

  /** Name and description rules shared by create and update (DR-ROOM-001). */
  function fieldProblems(body: Record<string, unknown>): {
    problems: ContractFieldProblem[];
    name?: string;
    description?: string | null;
  } {
    return nameDescriptionProblems(body, { nameMax: 100, descriptionMax: 1000 });
  }

  /** Type problems of name and description members (the generated types cannot tell omitted from null). */
  function shapeProblems(body: Record<string, unknown>): ContractFieldProblem[] {
    return [
      ...unknownFieldProblems(body, ['name', 'description', 'symbol']),
      ...nameDescriptionShapeProblems(body),
    ];
  }

  function roomChanged(id: string) {
    return { type: 'resource_changed', resourceType: 'room', resourceId: id } as const;
  }

  function speakerChanged(id: string) {
    return { type: 'resource_changed', resourceType: 'speaker', resourceId: id } as const;
  }

  return [
    http.get<never, never, { items: Room[] } | ErrorResponse>(endpoint('/rooms'), async ({ request }) => {
      const guarded = guard(ctx, request);
      if ('response' in guarded) {
        return guarded.response;
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      const { caller } = guarded;
      const items = store.rooms
        .filter((room) => store.rightsOnRoom(caller.account, room.id).use)
        .sort(byName)
        .map((room) => viewOf(caller, room));
      return HttpResponse.json({ items }, { status: 200 });
    }),

    http.post<never, never, Room | ErrorResponse>(endpoint('/rooms'), async ({ request }) => {
      const guarded = guard(ctx, request, { admin: true });
      if ('response' in guarded) {
        return guarded.response;
      }
      const { caller } = guarded;
      const parsed = await readJsonObject(request);
      if ('response' in parsed) {
        return parsed.response;
      }
      const { body } = parsed;
      const badSymbol = symbolShapeRefusal(body);
      if (badSymbol) {
        return badSymbol;
      }
      const shape = shapeProblems(body);
      if (!('name' in body)) {
        shape.push({ field: '/name', problem: 'required' });
      }
      if (shape.length > 0) {
        return validationFailed(shape);
      }
      const { problems, name, description } = fieldProblems(body);
      const chosen = symbolProblems(body);
      if (problems.length + chosen.problems.length > 0) {
        return validationFailed([...problems, ...chosen.problems]);
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      if (nameTaken(name!)) {
        return createErrorResponse('name_taken', `A room called "${name!}" already exists.`);
      }
      const room: MockRoom = {
        id: newId(store.getWorld().now()),
        name: name!,
        description: description ?? null,
        symbol: chosen.symbol ?? null,
      };
      store.mutateAndEmit(
        () => {
          store.rooms.push(room);
        },
        roomChanged(room.id),
        { audience: store.roomAudience(room.id) },
      );
      const location = `${new URL(request.url).pathname}/${room.id}`;
      return HttpResponse.json(viewOf(caller, room), { status: 201, headers: { Location: location } });
    }),

    http.get<RoomParams, never, Room | ErrorResponse>(
      endpoint('/rooms/:roomId'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        const found = find(guarded.caller, params.roomId);
        if ('response' in found) {
          return found.response;
        }
        return HttpResponse.json(viewOf(guarded.caller, found.room), { status: 200 });
      },
    ),

    http.patch<RoomParams, never, Room | ErrorResponse>(
      endpoint('/rooms/:roomId'),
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
        const { body } = parsed;
        const badSymbol = symbolShapeRefusal(body);
        if (badSymbol) {
          return badSymbol;
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        // No Use is 404 first, then Use without Manage is 403, then the body rules.
        const found = findManaged(caller, params.roomId);
        if ('response' in found) {
          return found.response;
        }
        const { room } = found;
        const shape = shapeProblems(body);
        if (shape.length === 0 && Object.keys(body).length === 0) {
          shape.push({ field: '', problem: 'empty' });
        }
        if (shape.length > 0) {
          return validationFailed(shape);
        }
        const { problems, name, description } = fieldProblems(body);
        const chosen = symbolProblems(body);
        if (problems.length + chosen.problems.length > 0) {
          return validationFailed([...problems, ...chosen.problems]);
        }
        if (name !== undefined && nameTaken(name, room.id)) {
          return createErrorResponse('name_taken', `A room called "${name}" already exists.`);
        }
        const renamed = name !== undefined && name !== room.name;
        store.mutateAndEmit(
          () => {
            if (name !== undefined) {
              room.name = name;
            }
            if (description !== undefined) {
              room.description = description;
            }
            // Omitted keeps the stored symbol; null clears it (D-236).
            if (chosen.symbol !== undefined) {
              room.symbol = chosen.symbol;
            }
          },
          roomChanged(room.id),
          { audience: store.roomAudience(room.id) },
        );
        if (renamed) {
          // A speaker shows the name of its room.
          for (const id of store.permissions.roomMemberIds(room.id)) {
            store
              .getEventHub()
              .emit(speakerChanged(id), { audience: store.speakerAudience(id) });
          }
        }
        return HttpResponse.json(viewOf(caller, room), { status: 200 });
      },
    ),

    http.delete<RoomParams, never, RemovalResult | ErrorResponse>(
      endpoint('/rooms/:roomId'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        const found = findManaged(guarded.caller, params.roomId);
        if ('response' in found) {
          return found.response;
        }
        const { room } = found;
        const session = store.roomSession(room.id);
        if (session !== undefined && store.playback.removalStopFails(session)) {
          // The stop fails, so the transaction does not start: the room and its session stay (NFR-ROOM-001).
          return createErrorResponse('node_refused', 'The playback could not be stopped.', {
            sessionId: session.id,
            speakerIds: store.playback
              .stopResultOf(session)
              .members.filter((member) => member.result === 'refused')
              .map((member) => member.speakerId),
          });
        }
        const roomAudience = store.roomAudience(room.id);
        const memberIds = store.permissions.roomMemberIds(room.id);
        const memberAudiences = memberIds.map((id) => store.speakerAudience(id));
        // An offline member cannot confirm its cleanup (D-048).
        const stoppedSession: RemovalResult['stoppedSession'] =
          session === undefined ? null : store.playback.stopResultOf(session);
        // The session ends first, then the room goes with its grants and its speakers' assignment.
        store.mutateAndEmit(
          () => {
            if (session !== undefined) {
              store.endPlaybackSession(session.id);
            }
            store.deleteRoomRecord(room.id);
          },
          [],
        );
        const hub = store.getEventHub();
        if (session !== undefined) {
          hub.emit(
            { type: 'resource_deleted', resourceType: 'playbackSession', resourceId: session.id },
            { audience: roomAudience },
          );
        }
        hub.emit(
          { type: 'resource_deleted', resourceType: 'room', resourceId: room.id },
          { audience: roomAudience },
        );
        memberIds.forEach((id, index) => {
          hub.emit(speakerChanged(id), { audience: memberAudiences[index]! });
        });
        return HttpResponse.json<RemovalResult>({ stoppedSession }, { status: 200 });
      },
    ),

    http.post<RoomParams, never, Room | ErrorResponse>(
      endpoint('/rooms/:roomId/members'),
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
        const { body } = parsed;

        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        // The room: hidden is 404, Use only is 403; then the body rules.
        const found = findManaged(caller, params.roomId);
        if ('response' in found) {
          return found.response;
        }
        const { room } = found;

        // Schema level: members, array types, ID format.
        const shape = unknownFieldProblems(body, ['addSpeakerIds', 'removeSpeakerIds']);
        if (shape.length === 0 && Object.keys(body).length === 0) {
          shape.push({ field: '', problem: 'empty' });
        }
        const lists: Record<'addSpeakerIds' | 'removeSpeakerIds', string[]> = {
          addSpeakerIds: [],
          removeSpeakerIds: [],
        };
        for (const key of ['addSpeakerIds', 'removeSpeakerIds'] as const) {
          if (!(key in body)) {
            continue;
          }
          const value = body[key];
          if (!Array.isArray(value)) {
            shape.push({ field: `/${key}`, problem: value === null ? 'required' : 'invalid_type' });
            continue;
          }
          value.forEach((item, index) => {
            if (typeof item !== 'string') {
              shape.push({ field: `/${key}/${index}`, problem: 'invalid_type' });
            } else if (!isUuid(item)) {
              shape.push({ field: `/${key}/${index}`, problem: 'invalid_format' });
            } else if (value.indexOf(item) !== index) {
              shape.push({ field: `/${key}/${index}`, problem: 'duplicate' });
            } else {
              lists[key].push(item);
            }
          });
        }
        if (shape.length === 0) {
          lists.removeSpeakerIds.forEach((id, index) => {
            if (lists.addSpeakerIds.includes(id)) {
              shape.push({ field: `/removeSpeakerIds/${index}`, problem: 'in_both_lists' });
            }
          });
        }
        if (shape.length > 0) {
          return validationFailed(shape);
        }

        const { addSpeakerIds, removeSpeakerIds } = lists;

        // A listed speaker that is unknown or hidden is 400; Use without Manage is 403.
        const unknown: ContractFieldProblem[] = [];
        for (const key of ['addSpeakerIds', 'removeSpeakerIds'] as const) {
          lists[key].forEach((id, index) => {
            if (!store.rightsOnSpeaker(caller.account, id).use) {
              unknown.push({ field: `/${key}/${index}`, problem: 'unknown_speaker' });
            }
          });
        }
        if (unknown.length > 0) {
          return createErrorResponse('validation_failed', 'Validation failed.', {
            fields: unknown,
          });
        }
        const listed = [...addSpeakerIds, ...removeSpeakerIds];
        if (listed.some((id) => !store.rightsOnSpeaker(caller.account, id).manage)) {
          return createErrorResponse('forbidden', 'You need Manage on every speaker you move.');
        }

        // An added speaker leaves its previous room: Manage on that room too.
        const moves = addSpeakerIds
          .map((id) => store.findSpeaker(id)!)
          .filter((speaker) => speaker.roomId !== room.id);
        const previousRoomIds = [
          ...new Set(moves.map((speaker) => speaker.roomId).filter((id): id is string => id !== null)),
        ];
        if (previousRoomIds.some((id) => !store.rightsOnRoom(caller.account, id).manage)) {
          return createErrorResponse('forbidden', 'You need Manage on the room a speaker comes from.');
        }

        // A session targeting the room or a previous room blocks the change, whatever its lifecycle.
        for (const id of [room.id, ...previousRoomIds]) {
          const session = store.roomSession(id);
          if (session !== undefined) {
            return createErrorResponse(
              'target_playing',
              'A session is playing in an affected room.',
              store.canUseTarget(caller.account, session.origin) ? { sessionId: session.id } : undefined,
            );
          }
        }

        const removals = removeSpeakerIds
          .map((id) => store.findSpeaker(id)!)
          .filter((speaker) => speaker.roomId === room.id);
        const changed = [...moves, ...removals];
        const before = new Map(changed.map((speaker) => [speaker.id, store.speakerAudience(speaker.id)]));
        // A speaker that leaves a room loses its position there (data model trigger).
        const planRooms: (string | null)[] = [];
        store.mutateAndEmit(
          () => {
            for (const speaker of moves) {
              planRooms.push(store.dropPositionOf(speaker.id));
              speaker.roomId = room.id;
            }
            for (const speaker of removals) {
              planRooms.push(store.dropPositionOf(speaker.id));
              speaker.roomId = null;
            }
          },
          roomChanged(room.id),
          { audience: store.roomAudience(room.id) },
        );
        for (const id of previousRoomIds) {
          store.getEventHub().emit(roomChanged(id), { audience: store.roomAudience(id) });
        }
        // Users who lose Use through the room learn of it: the audiences before and after are combined.
        for (const speaker of changed) {
          store.getEventHub().emit(speakerChanged(speaker.id), {
            audience: store.mergeAudiences(before.get(speaker.id)!, store.speakerAudience(speaker.id)),
          });
        }
        store.emitRoomPlansChanged(planRooms);
        return HttpResponse.json(viewOf(caller, room), { status: 200 });
      },
    ),
  ];
}
