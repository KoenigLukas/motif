import { describe, expect, it, vi } from 'vitest';
import type { ChangeEvent, Schemas } from '../api';
import { assertContractFetchResponse, prepareContractValidator } from './contractValidator';
import { MOCK_FLOORS, MOCK_IDS } from './scenarios';
import { allowInvalidRequests } from './uncheckedRequests';
import { mockServerLifecycle } from '../test/mockApp';

type Room = Schemas['Room'];

const { store } = mockServerLifecycle('floors', {
  beforeAll: () => prepareContractValidator(),
  afterEach: () => vi.restoreAllMocks(),
});

/** Calls the mock like the web interface would and checks the answer against the OpenAPI contract. */
async function call(operationId: string, method: string, path: string, json?: unknown) {
  const response = await globalThis.fetch(`http://localhost:3000/api/v1${path}`, {
    method,
    headers: json === undefined ? {} : { 'Content-Type': 'application/json' },
    body: json === undefined ? undefined : JSON.stringify(json),
  });
  const body = (await assertContractFetchResponse(operationId, response)) as {
    error?: { code: string; details?: { fields?: { field: string; problem: string }[] } };
  };
  return { status: response.status, body, code: body?.error?.code, field: body?.error?.details?.fields?.[0]?.field };
}

const { basement, ground, upstairs } = MOCK_FLOORS;
const UNKNOWN_ID = '0193a5f2-7c1e-7000-8000-00000000ffff';
const room = (id: string) => store.permissions.findRoom(id)!;
const names = () => store.floors.map(({ name }) => name);

function recordEvents(): ChangeEvent[] {
  const emitted: ChangeEvent[] = [];
  const hub = store.getEventHub();
  const original = hub.emit.bind(hub);
  vi.spyOn(hub, 'emit').mockImplementation((event, options) => {
    emitted.push(event);
    original(event, options);
  });
  return emitted;
}

describe('the floors of the mock', () => {
  // Verifies: FR-ROOM-011 (a new floor comes on top and its name is unique whatever the case)
  it('adds a floor on top and refuses a name that is taken', async () => {
    const events = recordEvents();
    expect((await call('createFloor', 'POST', '/floors', { name: ' Roof ' })).status).toBe(201);
    expect(names()).toEqual(['Basement', 'Ground floor', 'Upstairs', 'Roof']);
    expect(events).toContainEqual(expect.objectContaining({ type: 'resource_changed', resourceType: 'floor' }));
    expect((await call('createFloor', 'POST', '/floors', { name: 'ROOF' })).code).toBe('name_taken');
    expect((await call('updateFloor', 'PATCH', `/floors/${basement.id}`, { name: 'upstairs' })).code).toBe('name_taken');
    expect((await call('updateFloor', 'PATCH', `/floors/${basement.id}`, { name: 'Cellar' })).status).toBe(200);
    expect(names()[0]).toBe('Cellar');
  });

  // Verifies: FR-ROOM-011 (an order that no longer fits changes nothing)
  it('takes an order of every floor once and nothing else', async () => {
    allowInvalidRequests();
    const wrong: [string[], string][] = [
      [[ground.id, basement.id], '/floorIds'],
      [[ground.id, basement.id, upstairs.id, UNKNOWN_ID], '/floorIds/3'],
      [[ground.id, basement.id, upstairs.id, ground.id], '/floorIds/3'],
    ];
    for (const [floorIds, field] of wrong) {
      const refused = await call('setFloorOrder', 'PUT', '/floors', { floorIds });
      expect([refused.status, refused.code, refused.field]).toEqual([400, 'validation_failed', field]);
    }
    expect(names()).toEqual(['Basement', 'Ground floor', 'Upstairs']);
    expect((await call('setFloorOrder', 'PUT', '/floors', { floorIds: [upstairs.id, ground.id, basement.id] })).status).toBe(200);
    expect(names()).toEqual(['Upstairs', 'Ground floor', 'Basement']);
  });

  // Verifies: FR-ROOM-011, FR-ROOM-012 (deleting a floor keeps its rooms, without floor and place)
  it('keeps the rooms of a deleted floor without a floor and a place', async () => {
    room(MOCK_IDS.studyRoom).place = { x: 100, z: 200 };
    const events = recordEvents();
    expect((await call('deleteFloor', 'DELETE', `/floors/${upstairs.id}`)).status).toBe(204);
    expect(room(MOCK_IDS.studyRoom)).toMatchObject({ floorId: null, place: null });
    expect(events).toContainEqual({ type: 'resource_deleted', resourceType: 'floor', resourceId: upstairs.id });
    expect(events).toContainEqual({ type: 'resource_changed', resourceType: 'room', resourceId: MOCK_IDS.studyRoom });
    expect((await call('deleteFloor', 'DELETE', `/floors/${upstairs.id}`)).status).toBe(404);
  });

  // Verifies: FR-ROOM-002, FR-ROOM-012 (a room changes its floor, loses its place and knows only real floors)
  it('sets the floor of a room and drops its place only when the floor changes', async () => {
    const path = `/rooms/${MOCK_IDS.kitchenRoom}`;
    room(MOCK_IDS.kitchenRoom).place = { x: 1, z: 2 };
    await call('updateRoom', 'PATCH', path, { floorId: ground.id });
    expect(room(MOCK_IDS.kitchenRoom).place).toEqual({ x: 1, z: 2 });
    expect((await call('updateRoom', 'PATCH', path, { floorId: upstairs.id })).body).toMatchObject({ floorId: upstairs.id, place: null });
    expect((await call('updateRoom', 'PATCH', path, { floorId: UNKNOWN_ID })).field).toBe('/floorId');
    expect((await call('createRoom', 'POST', '/rooms', { name: 'Hall', floorId: UNKNOWN_ID })).field).toBe('/floorId');
    expect((await call('createRoom', 'POST', '/rooms', { name: 'Hall', floorId: basement.id })).body).toMatchObject({ floorId: basement.id });
  });

  // Verifies: FR-ROOM-012 (places of rooms on one floor; a room that left it is skipped)
  it('arranges the rooms of a floor and skips one that is on another', async () => {
    const places = [
      { roomId: MOCK_IDS.kitchenRoom, place: { x: -200, z: 0 } },
      { roomId: MOCK_IDS.studyRoom, place: { x: 200, z: 0 } },
    ];
    const events = recordEvents();
    const result = await call('setRoomPlaces', 'PATCH', '/house/places', { floorId: ground.id, places });
    expect((result.body as unknown as { items: Room[] }).items.map(({ name }) => name)).toEqual(['Kitchen', 'Living room', 'Patio']);
    expect(room(MOCK_IDS.kitchenRoom).place).toEqual({ x: -200, z: 0 });
    expect(room(MOCK_IDS.studyRoom).place ?? null).toBeNull();
    expect(events).toEqual([{ type: 'resource_changed', resourceType: 'room', resourceId: MOCK_IDS.kitchenRoom }]);
  });

  // Verifies: FR-ROOM-012, FR-ROOM-010 (the cases of the server: a dragged wall leaves the speakers where they stand, one outside
  // goes to the wall, without a place the distance to the middle stays; a room without a plan gets one)
  it('gives rooms a size and leaves their speakers in the house', async () => {
    allowInvalidRequests();
    const { kitchenRoom, kitchenSpeaker, patioRoom } = MOCK_IDS;
    const plan = () => store.getRoomPlan(kitchenRoom)!;
    store.putRoomPlanAndEmit(kitchenRoom, 400, 300);
    plan().positions.set(kitchenSpeaker, { x: 100, y: 60 });
    room(kitchenRoom).place = { x: 100, z: 50 };
    const arrange = (roomId: string, place: { x: number; z: number } | null, width: number, height: number) =>
      call('setRoomPlaces', 'PATCH', '/house/places', { floorId: ground.id, places: [{ roomId, place, size: { width, height } }] });
    const events = recordEvents();
    const cases: [{ x: number; z: number } | null, number, number, { x: number; y: number }, boolean][] = [
      [{ x: 150, z: 50 }, 500, 300, { x: 100, y: 60 }, true],
      [{ x: 100, z: 50 }, 600, 300, { x: 200, y: 60 }, true],
      [{ x: 100, z: 0 }, 600, 400, { x: 200, y: 60 }, true],
      [{ x: 900, z: 900 }, 600, 400, { x: 200, y: 60 }, false],
      [{ x: 1000, z: 1070 }, 100, 40, { x: 0, y: 40 }, true],
      [null, 301, 141, { x: 101, y: 91 }, true],
      [{ x: 7, z: 8 }, 401, 241, { x: 151, y: 141 }, true],
    ];
    for (const [place, width, height, spot, isNew] of cases) {
      events.splice(0);
      expect((await arrange(kitchenRoom, place, width, height)).status).toBe(200);
      expect([plan().width, plan().height, plan().positions.get(kitchenSpeaker)]).toEqual([width, height, spot]);
      expect(events.map((event) => 'resourceType' in event && event.resourceType)).toEqual(isNew ? ['room', 'roomPlan'] : ['room']);
    }
    await arrange(patioRoom, { x: 0, z: 0 }, 200, 100);
    expect(store.getRoomPlan(patioRoom)).toMatchObject({ width: 200, height: 100 });
    expect((await arrange(kitchenRoom, null, 0, 100)).field).toBe('/places/0/size/width');
    expect(plan().width).toBe(401);
  });

  // Verifies: FR-ROOM-012 (all or none for an unknown floor or room, and only administrators)
  it('refuses places for an unknown floor or room and from a user', async () => {
    allowInvalidRequests();
    const place = { x: 0, z: 0 };
    const known = { roomId: MOCK_IDS.kitchenRoom, place };
    const unknownRoom = await call('setRoomPlaces', 'PATCH', '/house/places', { floorId: ground.id, places: [known, { roomId: UNKNOWN_ID, place }] });
    const unknownFloor = await call('setRoomPlaces', 'PATCH', '/house/places', { floorId: UNKNOWN_ID, places: [known] });
    expect([unknownRoom.code, unknownFloor.code]).toEqual(['validation_failed', 'validation_failed']);
    expect(room(MOCK_IDS.kitchenRoom).place ?? null).toBeNull();
    store.reset('rooms');
    expect((await call('setRoomPlaces', 'PATCH', '/house/places', { floorId: null, places: [known] })).status).toBe(403);
    expect((await call('createFloor', 'POST', '/floors', { name: 'Roof' })).status).toBe(403);
    expect((await call('setFloorOrder', 'PUT', '/floors', { floorIds: [] })).status).toBe(403);
    expect((await call('deleteFloor', 'DELETE', `/floors/${UNKNOWN_ID}`)).status).toBe(403);
    expect((await call('listFloors', 'GET', '/floors')).status).toBe(200);
  });
});
