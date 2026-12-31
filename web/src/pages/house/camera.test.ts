import { describe, expect, it } from 'vitest';
import { DISTANCE_MIN, eyeFor, floorAt, hitAt, nearestTurn, PITCH_MAX, PITCH_MIN, stackDistance, viewOf, withinLimits, type Scene, type Vec3 } from './camera';

const stage = { width: 800, height: 600, covered: 0, above: 0, beside: 0 };
const look = { yaw: 0.4, pitch: 0.8 };
const left = { id: 'left', x: -3, z: 0, width: 4, depth: 3 };
const right = { id: 'right', x: 3, z: 0, width: 4, depth: 3 };
const scene: Scene = {
  base: 0,
  ground: { x: 0, z: 0, width: 11, depth: 4 },
  neighbours: [],
  rooms: [left, right],
  speakers: [{ id: 'speaker', x: 3, z: 0 }],
  wall: { height: 0.6, thickness: 0.1 },
  speakerHeight: 0.5,
};
const nobody = () => false;

describe('the eye on the house', () => {
  // Verifies: FR-APP-002, FR-APP-018 (all rooms are in the free part of the picture, above a sheet and beside the switch too)
  it.each([
    ['a wide window', stage],
    ['a phone with an open sheet', { width: 390, height: 780, covered: 380, above: 60, beside: 0 }],
    ['a window with the switch at the left', { ...stage, beside: 150 }],
  ])('sees the whole house in %s', (_name, each) => {
    const { toStage } = viewOf(eyeFor([left, right], look, each, 20), each);
    for (const { x, z, width, depth } of [left, right]) {
      for (const [a, b] of [[-0.5, -0.5], [0.5, -0.5], [-0.5, 0.5], [0.5, 0.5]] as const) {
        const at = toStage([x + a * width, 0, z + b * depth]);
        expect(at.x).toBeGreaterThan(each.beside + 18);
        expect(at.x).toBeLessThan(each.width - 18);
        expect(at.y).toBeGreaterThan(each.above + 18);
        expect(at.y).toBeLessThan(each.height - each.covered - 18);
      }
    }
  });

  // Verifies: NFR-APP-002 (nobody gets lost by turning and zooming)
  it('stays above the floor, near the house and not too far', () => {
    const house = { x: 0, z: 0, width: 10, depth: 3 };
    const far = withinLimits({ x: 90, y: 0, z: -90, yaw: 9, pitch: 3, distance: 900 }, house, 30);
    expect(far).toEqual({ x: 5, y: 0, z: -1.5, yaw: 9, pitch: PITCH_MAX, distance: 30 });
    expect(withinLimits({ ...far, pitch: -1, distance: 0 }, house, 30)).toMatchObject({ pitch: PITCH_MIN, distance: DISTANCE_MIN });
    expect(nearestTurn(0.4, 6.5)).toBeCloseTo(0.4 + 2 * Math.PI);
  });

  // Verifies: FR-APP-018 (the eye goes up and down, but not out of the stack)
  it('stays between the lowest and the highest level', () => {
    const eye = { x: 0, y: 5, z: 0, ...look, distance: 20 };
    const limited = (y: number) => withinLimits({ ...eye, y }, { x: 0, z: 0, width: 10, depth: 3 }, 30, 10).y;
    expect([-3, 5, 14].map(limited)).toEqual([0, 5, 10]);
  });

  // Verifies: FR-APP-018 (the levels next to the current one stay in sight)
  it('leaves room above and below for the levels next to it, at any height', () => {
    const spare = { above: 64, below: 40 };
    const { toStage } = viewOf(eyeFor([left, right], look, stage, 20, 5, spare), stage);
    const ys = [left, right].flatMap(({ x, z, width, depth }) =>
      [[-0.5, -0.5], [0.5, -0.5], [-0.5, 0.5], [0.5, 0.5]].flatMap(([a, b]) => [5, 5.7].map((y) => toStage([x + a! * width, y, z + b! * depth]).y)),
    );
    expect(Math.min(...ys)).toBeGreaterThan(20 + spare.above - 1);
    expect(Math.max(...ys)).toBeLessThan(stage.height - 20 - spare.below + 1);
  });

  // Verifies: FR-APP-018 (zooming out ends at the whole stack)
  it('goes back until every level is in the picture', () => {
    const levels = [0, 5, 10].map((base) => ({ base, ground: scene.ground }));
    const eye = eyeFor([left, right], look, stage, 20, 5);
    const distance = stackDistance(levels, eye, stage, 20);
    expect(distance).toBeGreaterThan(eye.distance);
    const { toStage } = viewOf({ ...eye, distance }, stage);
    for (const { base } of levels) {
      for (const [x, z] of [[-5.5, -2], [5.5, -2], [-5.5, 2], [5.5, 2]] as const) {
        const at = toStage([x, base, z]);
        expect(Math.min(at.x, at.y, stage.width - at.x, stage.height - at.y)).toBeGreaterThan(18);
      }
    }
  });
});

describe('a tap on the house', () => {
  const eye = eyeFor([left, right], look, stage, 20);
  const view = viewOf(eye, stage);
  const tap = (point: Vec3, isMeant: (id: string) => boolean = nobody, seen = view) => hitAt(seen.toStage(point), seen, scene, isMeant);

  // Verifies: FR-APP-002 (a tap means the room under the finger)
  it('means the room of the floor or the wall under it, and nothing beside the house', () => {
    expect(tap([-3, 0, 0])).toEqual({ kind: 'room', id: 'left' });
    expect(tap([3, 0.6, 1.55])).toEqual({ kind: 'room', id: 'right' });
    expect(tap([0, 0, 0])).toBeNull();
    expect(hitAt({ x: 2, y: 2 }, view, scene, nobody)).toBeNull();
  });

  // Verifies: FR-APP-002 (a small speaker is part of its room until the room is open)
  it('means a speaker once it is large or its room is open', () => {
    const speaker: Vec3 = [3, 0.25, 0];
    const away = viewOf({ ...eye, distance: eye.distance * 3 }, stage);
    expect(tap(speaker, nobody, away)).toEqual({ kind: 'room', id: 'right' });
    expect(tap(speaker, () => true, away)).toEqual({ kind: 'speaker', id: 'speaker' });
    const near = viewOf({ ...eye, x: 3, z: 0, distance: DISTANCE_MIN }, stage);
    expect(tap(speaker, nobody, near)).toEqual({ kind: 'speaker', id: 'speaker' });
  });

  // Verifies: FR-ROOM-012 (what is dragged lies under the finger, on any level)
  it('finds the point of the floor under a finger, and none in the sky', () => {
    const upstairs = viewOf({ ...eye, y: 5 }, stage);
    expect(floorAt(upstairs.toStage([-2.5, 5, 1.2]), upstairs, 5)).toEqual({ x: expect.closeTo(-2.5), z: expect.closeTo(1.2) });
    expect(floorAt({ x: 400, y: -5000 }, upstairs, 5)).toBeNull();
  });

  // Verifies: FR-APP-018 (the current level comes first; a tap on another one goes there)
  it('means the current level first, then the plate of another one', () => {
    const big = { x: 0, z: 0, width: 20, depth: 20 };
    const middle: Scene = { ...scene, base: 5, neighbours: [{ id: null, base: 0, ground: big }, { id: 'above', base: 10, ground: big }] };
    const from = viewOf({ ...eyeFor([left, right], look, stage, 20, 5), distance: 60 }, stage);
    const at = (point: Vec3, each = middle) => hitAt(from.toStage(point), from, each, nobody);
    expect(at([-3, 5, 0])).toEqual({ kind: 'room', id: 'left' });
    // The gap between the rooms, with a level below and one above on the same ray.
    expect(at([0, 5, 0])).toBeNull();
    expect(at([0, 0, 9])).toEqual({ kind: 'floor', id: null });
    expect(at([0, 10, -9])).toEqual({ kind: 'floor', id: 'above' });
    expect(at([0, 0, 9], { ...middle, neighbours: [] })).toBeNull();
    expect(at([40, 0, 0])).toBeNull();
  });
});
