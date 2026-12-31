import { http, HttpResponse, type HttpHandler } from 'msw';
import type { ErrorResponse, Schemas } from '../../api';
import { newId } from '../ids';
import {
  abortedAfterDelay,
  type ContractFieldProblem,
  createErrorResponse,
  emptyNoContent,
  guard,
  isUuid,
  nameDescriptionProblems,
  nameShapeProblems,
  readJsonObject,
  type RouteContext,
  unknownFieldProblems,
  validationFailed,
} from './common';

type FloorList = Schemas['FloorList'];
type FloorParams = { floorId: string };

/** listFloors, createFloor, setFloorOrder, updateFloor, deleteFloor (D-288, App API 2.8.0). */
export function createFloorRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  /** The floor's name from a body, or the refusal of the body or of a name another floor has. */
  async function readName(request: Request, exceptId?: string): Promise<{ name: string } | { response: HttpResponse<ErrorResponse> }> {
    const parsed = await readJsonObject(request);
    if ('response' in parsed) {
      return parsed;
    }
    const shape = [...unknownFieldProblems(parsed.body, ['name']), ...nameShapeProblems(parsed.body, true)];
    if (shape.length > 0) {
      return { response: validationFailed(shape) };
    }
    const { problems, name } = nameDescriptionProblems(parsed.body, { nameMax: 100, descriptionMax: 0 });
    if (problems.length > 0) {
      return { response: validationFailed(problems) };
    }
    if (store.floors.some((floor) => floor.id !== exceptId && floor.name.toLowerCase() === name!.toLowerCase())) {
      return { response: createErrorResponse('name_taken', `A floor called "${name!}" already exists.`) };
    }
    return { name: name! };
  }

  const changed = (resourceId?: string) =>
    ({ type: 'resource_changed', resourceType: 'floor', ...(resourceId ? { resourceId } : {}) }) as const;

  function findFloor(floorId: string): { floor: Schemas['Floor'] } | { response: HttpResponse<ErrorResponse> } {
    if (!isUuid(floorId)) {
      return { response: createErrorResponse('invalid_request') };
    }
    const floor = store.floors.find((each) => each.id === floorId);
    return floor ? { floor } : { response: createErrorResponse('not_found') };
  }

  return [
    http.get<never, never, FloorList | ErrorResponse>(endpoint('/floors'), async ({ request }) => {
      const guarded = guard(ctx, request);
      if ('response' in guarded) {
        return guarded.response;
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      return HttpResponse.json({ items: store.floors }, { status: 200 });
    }),

    http.post<never, never, Schemas['Floor'] | ErrorResponse>(endpoint('/floors'), async ({ request }) => {
      const guarded = guard(ctx, request, { admin: true });
      if ('response' in guarded) {
        return guarded.response;
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      const read = await readName(request);
      if ('response' in read) {
        return read.response;
      }
      const floor: Schemas['Floor'] = { id: newId(store.getWorld().now()), name: read.name };
      // A new floor comes on top.
      store.mutateAndEmit(() => store.floors.push(floor), changed(floor.id));
      const location = `${new URL(request.url).pathname}/${floor.id}`;
      return HttpResponse.json(floor, { status: 201, headers: { Location: location } });
    }),

    http.put<never, never, FloorList | ErrorResponse>(endpoint('/floors'), async ({ request }) => {
      const guarded = guard(ctx, request, { admin: true });
      if ('response' in guarded) {
        return guarded.response;
      }
      const parsed = await readJsonObject(request);
      if ('response' in parsed) {
        return parsed.response;
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      const shape: ContractFieldProblem[] = unknownFieldProblems(parsed.body, ['floorIds']);
      const { floorIds } = parsed.body;
      // Every floor exactly once, or nothing changes.
      const asked: unknown[] = Array.isArray(floorIds) ? floorIds : [];
      const ordered = asked.flatMap((id) => store.floors.find((floor) => floor.id === id) ?? []);
      asked.forEach((id, index) => {
        const isRepeated = asked.indexOf(id) !== index;
        if (isRepeated || !ordered.some((floor) => floor.id === id)) shape.push({ field: `/floorIds/${index}`, problem: isRepeated ? 'duplicate' : 'unknown_item' });
      });
      if (store.floors.some((floor) => !ordered.includes(floor))) shape.push({ field: '/floorIds', problem: 'required' });
      if (shape.length > 0) {
        return validationFailed(shape);
      }
      store.mutateAndEmit(() => {
        store.floors = ordered;
      }, changed());
      return HttpResponse.json({ items: store.floors }, { status: 200 });
    }),

    http.patch<FloorParams, never, Schemas['Floor'] | ErrorResponse>(endpoint('/floors/:floorId'), async ({ request, params }) => {
      const guarded = guard(ctx, request, { admin: true });
      if ('response' in guarded) {
        return guarded.response;
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      const found = findFloor(params.floorId);
      if ('response' in found) {
        return found.response;
      }
      const read = await readName(request, found.floor.id);
      if ('response' in read) {
        return read.response;
      }
      store.mutateAndEmit(() => {
        found.floor.name = read.name;
      }, changed(found.floor.id));
      return HttpResponse.json(found.floor, { status: 200 });
    }),

    http.delete<FloorParams, never, ErrorResponse>(endpoint('/floors/:floorId'), async ({ request, params }) => {
      const guarded = guard(ctx, request, { admin: true });
      if ('response' in guarded) {
        return guarded.response;
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      const found = findFloor(params.floorId);
      if ('response' in found) {
        return found.response;
      }
      const { id } = found.floor;
      const rooms = store.rooms.filter((room) => room.floorId === id);
      // Its rooms stay, without a floor and without a place (FR-ROOM-011).
      store.mutateAndEmit(
        () => {
          store.floors = store.floors.filter((floor) => floor.id !== id);
          for (const room of rooms) {
            room.floorId = null;
            room.place = null;
          }
        },
        { type: 'resource_deleted', resourceType: 'floor', resourceId: id },
      );
      for (const room of rooms) {
        store.getEventHub().emit({ type: 'resource_changed', resourceType: 'room', resourceId: room.id }, { audience: store.roomAudience(room.id) });
      }
      return emptyNoContent();
    }),
  ];
}
