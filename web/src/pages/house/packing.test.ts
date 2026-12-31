import { describe, expect, it } from 'vitest';
import { WALL } from './meshes';
import { DEFAULT_ROOM, drawnSize, facing, packRooms, ROOM_GAP, spotInRoom, tidyRow, WALL_MARGIN, type PlacedRoom } from './packing';
import { houseModel } from './useHouse';

const SIZES = [[5.2, 4.1], [3, 3], [8, 2], [4.2, 3.4], [1.7, 6], [4.2, 3.4], [2.5, 2], [12, 9]] as const;
const house = SIZES.map(([width, depth], index) => ({ id: `room-${index}`, width, depth }));

const gapBetween = (a: PlacedRoom, b: PlacedRoom) =>
  Math.max(Math.abs(a.x - b.x) - (a.width + b.width) / 2, Math.abs(a.z - b.z) - (a.depth + b.depth) / 2);

describe('the rooms of the house', () => {
  // Verifies: FR-APP-002 (every room is shown, none covers another)
  it('stand apart, inside the size of the whole, in the order given', () => {
    const { rooms, width, depth } = packRooms(house);
    expect(rooms.map(({ id }) => id)).toEqual(house.map(({ id }) => id));
    rooms.forEach((a, index) => {
      expect(Math.abs(a.x) + a.width / 2).toBeLessThanOrEqual(width / 2 + 1e-6);
      expect(Math.abs(a.z) + a.depth / 2).toBeLessThanOrEqual(depth / 2 + 1e-6);
      for (const b of rooms.slice(index + 1)) expect(gapBetween(a, b)).toBeGreaterThanOrEqual(ROOM_GAP - 1e-5);
    });
  });

  // Verifies: FR-APP-002 (the same rooms give the same house, however the list is sorted)
  it('keep their places when the list comes in another order', () => {
    const byId = ({ rooms }: ReturnType<typeof packRooms>) => new Map(rooms.map((room) => [room.id, room]));
    expect(byId(packRooms([...house].reverse()))).toEqual(byId(packRooms(house)));
  });

  // Verifies: FR-ROOM-010 (the size of the plan, and a usual one without a plan)
  it('have the size of their plan within limits, or a usual size', () => {
    expect(drawnSize({ width: 520, height: 410 })).toEqual({ width: 5.2, depth: 4.1 });
    expect(drawnSize(null)).toBe(DEFAULT_ROOM);
    const hall = drawnSize({ width: 5000, height: 2500 });
    expect(hall.width).toBeLessThan(20);
    expect(hall.width / hall.depth).toBeCloseTo(2);
    expect(drawnSize({ width: 50, height: 50 }).width).toBeGreaterThan(1);
  });
});

describe('rooms someone arranged', () => {
  const placed = new Map([['room-0', { x: 6, z: -4 }], ['room-1', { x: -3.5, z: 2 }]]);
  const some = house.map((room) => ({ ...room, place: placed.get(room.id) }));

  // Verifies: FR-ROOM-012 (a place holds, whatever else stands on the floor)
  it('keep their places, and the others are packed beside them', () => {
    const { rooms, x, z, width, depth } = packRooms(some);
    for (const [id, place] of placed) expect(rooms.find((room) => room.id === id)).toMatchObject(place);
    rooms.forEach((a, index) => {
      expect(Math.abs(a.x - x) + a.width / 2).toBeLessThanOrEqual(width / 2 + 1e-6);
      expect(Math.abs(a.z - z) + a.depth / 2).toBeLessThanOrEqual(depth / 2 + 1e-6);
      for (const b of rooms.slice(index + 1)) expect(gapBetween(a, b)).toBeGreaterThanOrEqual(ROOM_GAP - 1e-5);
    });
  });

  // Verifies: FR-ROOM-012 (rooms never cover each other, and the larger one stays)
  it('make way for a larger one, only as far as they must', () => {
    const small = { id: 'a', width: 2, depth: 2, place: { x: 2.5, z: 0.2 } };
    const large = { id: 'b', width: 5, depth: 4, place: { x: 0, z: 0 } };
    const [a, b] = packRooms([small, large]).rooms as [PlacedRoom, PlacedRoom];
    expect(b).toMatchObject({ x: 0, z: 0 });
    expect(a.z).toBeCloseTo(0.2);
    expect(gapBetween(a, b)).toBeCloseTo(2 * WALL.thickness, 1);
    // Walls that touch, in whole centimetres, are no overlap.
    const beside = { ...small, place: { x: 3.76, z: 0 } };
    expect(packRooms([beside, large]).rooms[0]).toMatchObject({ x: 3.76, z: 0 });
  });
});

describe('the levels of the house', () => {
  const floors = [{ id: 'ground', name: 'Ground' }, { id: 'attic', name: 'Attic' }];
  const room = (id: string, floorId?: string | null) => ({ id, floorId, members: [] });
  const levelsOf = (...args: Parameters<typeof houseModel>) => houseModel(...args).levels;

  // Verifies: FR-APP-018, FR-ROOM-012 (no room is lost, not even one of a floor that is gone)
  it('are the floors in their order, above what stands on none', () => {
    const rooms = [room('a', 'attic'), room('b', 'gone'), room('c', null), room('d'), room('e', 'ground')];
    expect(levelsOf(floors, rooms, [], new Map()).map((level) => [level.id, level.rooms.map(({ id }) => id)])).toEqual([
      [null, ['b', 'c', 'd']], ['ground', ['e']], ['attic', ['a']],
    ]);
    expect(levelsOf(floors, [room('a', 'attic')], [], new Map()).map(({ id }) => id)).toEqual(['ground', 'attic']);
    expect(levelsOf(floors, [], [{ id: 'speaker' }], new Map()).map(({ id }) => id)).toEqual([null, 'ground', 'attic']);
    expect(levelsOf([], [], [], new Map()).map(({ id }) => id)).toEqual([null]);
  });

  // Verifies: FR-APP-018 (one sees between the levels, of a small house and of a deep one)
  it('stand at an even distance that grows with the deepest one, within limits', () => {
    const three = [...floors, { id: 'roof', name: 'Roof' }];
    const bases = (depth: number) =>
      levelsOf(three, [room('a', 'ground')], [], new Map([['a', { roomId: 'a', width: 400, height: depth, positions: [] } as never]])).map(({ base }) => base);
    expect(bases(300)).toEqual([0, 3.2, 6.4]);
    expect(bases(1000)).toEqual([0, expect.closeTo(0.35 * 11.24), expect.closeTo(0.7 * 11.24)]);
    const deep = Array.from({ length: 12 }, (_, index) => ({ ...room(`r${index}`, 'ground'), place: { x: 0, z: index * 400 } }));
    expect(levelsOf(three, deep, [], new Map()).map(({ base }) => base)).toEqual([0, 5.5, 11]);
  });

  // Verifies: FR-ROOM-012 (a place is in centimetres from the axis all floors share)
  it('have an arranged room where it was put', () => {
    const [level] = levelsOf(floors, [{ ...room('a', 'ground'), place: { x: 250, z: -130 } }], [], new Map());
    expect(level!.rooms[0]).toMatchObject({ x: 2.5, z: -1.3 });
    expect(level!.ground.x).toBe(2.5);
  });

  // Verifies: FR-APP-018, FR-ROOM-012 (floors never lie beside each other, wherever their rooms were put)
  it('share one ground around the rooms of all of them', () => {
    const three = [...floors, { id: 'roof', name: 'Roof' }];
    const rooms = [{ ...room('a', 'ground'), place: { x: 0, z: 0 } }, { ...room('b', 'attic'), place: { x: 900, z: 300 } }, room('c', 'roof'), room('d')];
    const levels = levelsOf(three, rooms, [], new Map());
    const { ground } = levels[0]!;
    for (const level of levels) {
      expect(level.ground).toEqual(ground);
      for (const { x, z, width, depth } of level.rooms) {
        expect(Math.abs(x - ground.x) + width / 2).toBeLessThan(ground.width / 2);
        expect(Math.abs(z - ground.z) + depth / 2).toBeLessThan(ground.depth / 2);
      }
    }
    expect(levels[2]!.rooms[0]).toMatchObject({ x: 9, z: 3 });
  });

  // Verifies: FR-APP-018, FR-ROOM-012 (a floor nobody arranged comes along, so the ground does not grow for it)
  it('take a floor nobody arranged to where the others are', () => {
    const levels = levelsOf(floors, [{ ...room('a', 'ground'), place: { x: 5000, z: -5000 } }, room('b', 'attic')], [], new Map());
    expect(levels[1]!.rooms[0]!.x).toBeCloseTo(50, 0);
    expect(levels[0]!.ground.width).toBeCloseTo(5.5);
  });
});

describe('the speakers of the house', () => {
  // Verifies: FR-SPKR-009 (a position counts from the bottom-left corner of the plan)
  it('stand where the plan has them, and never in a wall', () => {
    const plan = { width: 400, height: 300 };
    const size = drawnSize(plan);
    const { x, z } = spotInRoom({ x: 100, y: 225 }, plan, size);
    expect([x, z]).toEqual([expect.closeTo(-1), expect.closeTo(-0.75)]);
    expect(spotInRoom({ x: 0, y: 0 }, plan, size)).toEqual({ x: -2 + WALL_MARGIN, z: 1.5 - WALL_MARGIN });
  });

  // Verifies: FR-APP-002 (speakers without a place stand apart in rows)
  it('stand in rows that fit the room when they have no place', () => {
    const row = tidyRow(9, { width: 3, depth: 3 });
    expect(new Set(row.map(({ x, z }) => `${x.toFixed(3)} ${z.toFixed(3)}`)).size).toBe(9);
    for (const { x } of row) expect(Math.abs(x)).toBeLessThanOrEqual(1.5 - WALL_MARGIN + 1e-6);
  });

  // Verifies: FR-SPKR-009 (a speaker looks into its room from every wall and corner, and to the front in the middle)
  it.each([
    ['the back wall', { x: 0, z: -1.5 }], ['the front wall', { x: 0, z: 1.5 }], ['the left wall', { x: -2, z: 0.5 }], ['the right wall', { x: 2, z: -0.5 }],
    ['a front corner', { x: 2, z: 1.5 }], ['a back corner', { x: -2, z: -1.5 }],
  ])('look into the room from %s', (_, spot) => {
    const turn = facing(spot);
    // The way it looks is (sin, cos) of the turn: one metre on it is nearer to the middle.
    expect(Math.hypot(spot.x + Math.sin(turn), spot.z + Math.cos(turn))).toBeCloseTo(Math.hypot(spot.x, spot.z) - 1, 5);
    expect(facing({ x: 0.1, z: -0.1 })).toBe(0);
  });

  // Verifies: FR-SPKR-009 (also without a saved place, in the row along the front wall, and in a room without a plan)
  it('look into the room while they wait for a place', () => {
    const members = ['a', 'b', 'c'].map((id) => ({ id, name: id, online: true }));
    for (const plans of [new Map(), new Map([['r', { roomId: 'r', width: 500, height: 400, positions: [] } as never]])]) {
      const { speakers } = houseModel([], [{ id: 'r', members }] as never, [], plans).levels[0]!;
      expect(speakers).toHaveLength(3);
      for (const { turn } of speakers) expect(Math.cos(turn)).toBeLessThan(-0.5);
    }
  });

  // Verifies: FR-APP-002, FR-SPKR-009 (no speaker is lost: placed, not placed, or without a room)
  it('are all there, those without a room in front of the house', () => {
    const member = (id: string) => ({ id, name: id, online: true });
    const plan = { roomId: 'a', width: 500, height: 400, positions: [{ speakerId: 'a1', x: 50, y: 50 }] };
    const rooms = [{ id: 'a', members: [member('a1'), member('a2')] }, { id: 'b', members: [member('b1')] }];
    const model = houseModel([], rooms as never, [{ id: 'x1' }, { id: 'x2' }], new Map([['a', plan as never]])).levels[0]!;
    expect(model.speakers.map(({ id, roomId }) => [id, roomId])).toEqual([['a1', 'a'], ['a2', 'a'], ['b1', 'b'], ['x1', null], ['x2', null]]);
    for (const { roomId, x, z } of model.speakers) {
      const room = model.rooms.find(({ id }) => id === roomId);
      if (room) {
        expect(Math.abs(x - room.x)).toBeLessThan(room.width / 2);
        expect(Math.abs(z - room.z)).toBeLessThan(room.depth / 2);
      } else {
        for (const each of model.rooms) expect(z).toBeGreaterThan(each.z + each.depth / 2);
        expect(z).toBeLessThan(model.ground.z + model.ground.depth / 2);
      }
    }
  });
});
