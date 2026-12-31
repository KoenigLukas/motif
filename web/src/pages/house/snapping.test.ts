import { describe, expect, it } from 'vitest';
import { WALL } from './meshes';
import type { PlacedRoom } from './packing';
import { handlePoints } from './handles';
import { viewOf } from './camera';
import { arrowStep, drawnRoom, HANDLES, isFreeFloor, landing, resized, wallsOnScreen, wayOnScreen } from './snapping';

const GAP = 2 * WALL.thickness;
const SIZE = { width: 4, depth: 3 };
const kitchen: PlacedRoom = { id: 'kitchen', width: 4, depth: 3, x: 0, z: 0 };
/** Right of the kitchen, wall to wall. */
const wall = 4 + GAP;

describe('where a moved room lands', () => {
  // Verifies: FR-ROOM-012 (a grid of 10 cm, walls and edges of a neighbour first, never further than the reach)
  it.each([
    ['alone on the grid', { x: 9.234, z: 7.18 }, [], 0.4, { x: 9.2, z: 7.2 }],
    ['wall to wall, and its edges in line', { x: 4.5, z: 0.2 }, [kitchen], 0.4, { x: wall, z: 0 }],
    ['in line with a wall across the hall', { x: 0.13, z: 5 }, [kitchen], 0.4, { x: 0, z: 5 }],
    ['with the lower edges in line when it is larger', { x: 6, z: 0.9 }, [{ ...kitchen, depth: 5 }], 0.4, { x: 6, z: 1 }],
    ['on the grid when the neighbour is out of reach', { x: 4.5, z: 0.2 }, [kitchen], 0.1, { x: 4.5, z: 0.2 }],
    ['on the grid beside a room that is far away', { x: 0.13, z: 12.02 }, [kitchen], 0.4, { x: 0.1, z: 12 }],
    ['on the centimetre with keys', { x: 4.57, z: 0.21 }, [kitchen], null, { x: 4.57, z: 0.21 }],
  ] as const)('%s', (_, wish, rooms, reach, spot) => {
    const landed = landing(wish, SIZE, rooms, reach).spot;
    expect(landed.x).toBeCloseTo(spot.x, 5);
    expect(landed.z).toBeCloseTo(spot.z, 5);
  });

  // Verifies: FR-ROOM-012 (over another room it is the nearest free place, on whole centimetres)
  it('takes the nearest free place over another room, also between two', () => {
    expect(landing({ x: 3.1, z: 0.1 }, SIZE, [kitchen], 0.2)).toMatchObject({ spot: { x: wall, z: 0 }, touches: ['kitchen'] });
    const next = { ...kitchen, id: 'hall', x: wall };
    const { spot } = landing({ x: 2, z: -1.2 }, { width: 2.35, depth: 3 }, [kitchen, next], 0.2);
    expect(spot.z).toBeCloseTo(-(3 + GAP), 5);
    expect(spot.x * 100).toBeCloseTo(Math.round(spot.x * 100), 6);
    expect(landing({ x: 500, z: 0 }, SIZE, [], 0.2).spot.x).toBe(100);
  });

  // Verifies: FR-ROOM-012 (a line shows what holds, over both rooms, and nothing where nothing holds)
  it('shows the lines it keeps to', () => {
    const { guides, touches } = landing({ x: 4.3, z: 0.1 }, SIZE, [kitchen], 0.3);
    expect(touches).toEqual(['kitchen']);
    expect(guides.map(({ axis }) => axis).sort()).toEqual(['x', 'z', 'z']);
    const top = guides.find(({ axis, at }) => axis === 'z' && at < 0)!;
    expect(top.at).toBeCloseTo(-1.5 - WALL.thickness, 5);
    expect([top.from, top.to]).toEqual([-2, expect.closeTo(wall + 2, 5)]);
    expect(landing({ x: 5.5, z: 0.7 }, SIZE, [kitchen], 0.1).guides).toEqual([]);
  });

  // Verifies: FR-ROOM-012, NFR-APP-002 (arrows go the way they show on the screen, however the house is turned)
  it('steps as seen on the screen', () => {
    const straight = arrowStep('ArrowRight', false, 0.1)!;
    expect(straight.x).toBeCloseTo(0.1);
    expect(straight.z).toBeCloseTo(0);
    const turned = arrowStep('ArrowUp', true, Math.PI / 2)!;
    expect(turned.x).toBeCloseTo(-1);
    expect(turned.z).toBeCloseTo(0);
    expect(arrowStep('Home', false, 0)).toBeNull();
    const way = wayOnScreen({ x: 0, z: 0 }, turned, Math.PI / 2);
    expect(way.right).toBeCloseTo(0);
    expect(way.near).toBeCloseTo(-100);
  });
});

/** The left, back, right and front wall of a room. */
const edges = ({ x, z, width, depth }: { x: number; z: number; width: number; depth: number }) =>
  [x - width / 2, z - depth / 2, x + width / 2, z + depth / 2].map((value) => Math.round(value * 100) / 100);

describe('a room that is sized by its walls', () => {
  // Verifies: FR-ROOM-010 (each wall and corner moves, the walls across stay, lengths step by 10 cm)
  it.each([
    ['the right wall', { x: 1, z: 0 }, [-2, -1.5, 3, 1.5]],
    ['the left wall', { x: -1, z: 0 }, [-3, -1.5, 2, 1.5]],
    ['the back wall', { x: 0, z: -1 }, [-2, -2.5, 2, 1.5]],
    ['the front wall', { x: 0, z: 1 }, [-2, -1.5, 2, 2.5]],
    ['the back left corner', { x: -1, z: -1 }, [-3, -2.5, 2, 1.5]],
    ['the back right corner', { x: 1, z: -1 }, [-2, -2.5, 3, 1.5]],
    ['the front left corner', { x: -1, z: 1 }, [-3, -1.5, 2, 2.5]],
    ['the front right corner', { x: 1, z: 1 }, [-2, -1.5, 3, 2.5]],
  ] as const)('moves %s alone', (_, handle, after) => {
    expect(edges(resized(kitchen, handle, { x: handle.x * 1.03, z: handle.z * 0.96 }, [], 0.1))).toEqual(after);
  });

  // Verifies: FR-ROOM-010 (from 1.2 m to 13 m, and as far as the neighbour, also for a corner that goes between two)
  it('stays between the shortest and the longest, and stops at a neighbour', () => {
    expect(resized(kitchen, { x: 1, z: 1 }, { x: -9, z: -9 }, [], 0.1)).toMatchObject({ width: 1.2, depth: 1.2 });
    expect(resized(kitchen, { x: -1, z: 1 }, { x: -20, z: 20 }, [], 0.1)).toMatchObject({ width: 13, depth: 13 });
    const beside = { ...kitchen, id: 'hall', x: 6 };
    const stopped = resized(kitchen, { x: 1, z: 0 }, { x: 5, z: 0 }, [beside], 0.2);
    expect(edges(stopped)[2]).toBeCloseTo(4 - GAP, 2);
    expect(stopped.touches).toEqual(['hall']);
    const behind = { ...kitchen, id: 'bath', z: 5 };
    const corner = resized(kitchen, { x: 1, z: 1 }, { x: 5, z: 5 }, [beside, behind], 0.2);
    expect([edges(corner)[2], edges(corner)[3]].map((value) => value! <= 6)).toEqual([true, true]);
    for (const other of [beside, behind]) {
      expect(Math.max(Math.abs(corner.x - other.x) - (corner.width + other.width) / 2, Math.abs(corner.z - other.z) - (corner.depth + other.depth) / 2)).toBeGreaterThanOrEqual(GAP - 0.02);
    }
  });

  // Verifies: FR-ROOM-010 (the wall of a neighbour first, then its edges, with a line that shows it; keys take the way as it is)
  it('takes the wall and the edge of a neighbour first', () => {
    const beside = { ...kitchen, id: 'hall', x: 7.13 };
    const snapped = resized(kitchen, { x: 1, z: 0 }, { x: 2.85, z: 0 }, [beside], 0.2);
    expect(edges(snapped)[2]).toBeCloseTo(5.13 - GAP, 1);
    expect(snapped.guides.some(({ axis }) => axis === 'x')).toBe(true);
    const across = { ...kitchen, id: 'bath', x: 1.33, z: 5 };
    expect(edges(resized(kitchen, { x: 1, z: 0 }, { x: 1.25, z: 0 }, [across], 0.2))[2]).toBeCloseTo(3.33, 1);
    expect(edges(resized(kitchen, { x: 1, z: 0 }, { x: 1.25, z: 0 }, [across], null))[2]).toBeCloseTo(3.25, 1);
    expect(resized(kitchen, { x: 1, z: 0 }, { x: 0, z: 0 }, [], 0.2)).toMatchObject({ x: 0, width: 4 });
  });

  // Verifies: FR-ROOM-012, NFR-APP-002 (the right and the front wall are the ones the eye sees there, however the house is turned)
  it('names the walls as seen on the screen, and lays the handles around the room', () => {
    for (const turns of [0, 1, 2, 3]) {
      const yaw = (turns * Math.PI) / 2;
      const view = viewOf({ x: 0, y: 0, z: 0, yaw, pitch: 1.35, distance: 30 }, { width: 800, height: 800, covered: 0, above: 0, beside: 0 });
      const at = ({ x, z }: { x: number; z: number }) => view.toStage([x * 2, 0, z * 1.5]);
      const middle = view.toStage([0, 0, 0]);
      const { right, front } = wallsOnScreen(yaw);
      expect(at(right).x - middle.x).toBeGreaterThan(20);
      expect(at(front).y - middle.y).toBeGreaterThan(20);
      const points = handlePoints(kitchen, 0, view.toStage);
      const onRight = points[HANDLES.findIndex(({ x, z }) => x === right.x && z === right.z)]!;
      expect(onRight.x).toBeGreaterThan(middle.x);
      expect(onRight.cursor).toBe('ew-resize');
    }
  });

  // Verifies: FR-ROOM-012 (the handles of a small room are 44 px apart, their dots on its walls; a tiny one has only those of its corners)
  it.each([['a small', 40, false], ['a tiny', 62, true]])('keeps the handles of %s room on its walls', (_, distance, isTiny) => {
    const view = viewOf({ x: 0, y: 0, z: 0, yaw: 0.5, pitch: 1.35, distance }, { width: 800, height: 800, covered: 0, above: 0, beside: 0 });
    const small = { id: 'closet', width: 1.2, depth: 1.2, x: 0, z: 0 };
    const all = handlePoints(small, 0, view.toStage);
    expect(all.map((point) => point !== null)).toEqual(HANDLES.map(({ x, z }) => !isTiny || (x !== 0 && z !== 0)));
    const half = 0.6 + WALL.thickness / 2;
    const points = all.flatMap((point, index) => (point ? [{ ...point, corner: view.toStage([HANDLES[index]!.x * half, 0, HANDLES[index]!.z * half]) }] : []));
    points.forEach((a, index) => {
      expect(Math.hypot(a.x + a.dot.x - a.corner.x, a.y + a.dot.y - a.corner.y)).toBeLessThan(3);
      for (const b of points.slice(index + 1)) expect(Math.hypot(a.x - b.x, a.y - b.y)).toBeGreaterThanOrEqual(43);
    });
  });
});

describe('a room that is drawn', () => {
  // Verifies: FR-ROOM-001, FR-ROOM-012 (from corner to corner in any direction, snapped, from the shortest side up)
  it.each([
    ['towards the front right', { x: 5, z: 5 }, { x: 8.02, z: 7 }, [5, 5, 8, 7]],
    ['towards the back left', { x: 8, z: 7 }, { x: 5, z: 5 }, [5, 5, 8, 7]],
    ['hardly at all', { x: 5, z: 5 }, { x: 5.2, z: 5.1 }, [5, 5, 6.2, 6.2]],
  ] as const)('grows %s', (_, start, end, after) => {
    expect(edges(drawnRoom(start, end, [kitchen], 0.1))).toEqual(after);
  });

  // Verifies: FR-ROOM-012 (only free floor is drawn on, a tap takes the nearest free place, and a gap too narrow is left)
  it('stays off other rooms', () => {
    expect(isFreeFloor({ x: 1, z: 1 }, [kitchen])).toBe(false);
    expect(isFreeFloor({ x: 3, z: 1 }, [kitchen])).toBe(true);
    const tapped = drawnRoom({ x: 2.5, z: 0 }, null, [kitchen], 0.1);
    expect([tapped.width, tapped.depth]).toEqual([4.2, 3.4]);
    expect(tapped.x - tapped.width / 2).toBeCloseTo(2 + GAP, 2);
    const narrow = drawnRoom({ x: 2.4, z: 0 }, { x: 3, z: 1 }, [kitchen, { ...kitchen, id: 'hall', x: 5.3 }], 0.1);
    expect(isFreeFloor(narrow, [kitchen])).toBe(true);
    expect(Math.abs(narrow.z) >= 1.5 || narrow.x > 7).toBe(true);
  });
});
