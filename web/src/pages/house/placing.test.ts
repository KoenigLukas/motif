import { describe, expect, it } from 'vitest';
import { floorAt, viewOf, type Eye, type StageSize } from './camera';
import { boundedSpot, pointInRoom, spotInRoom, WALL_MARGIN } from './packing';

const plan = { width: 600, height: 400 };
const size = { width: 6, depth: 4 };
const room = { x: 3, z: -2 };
const stage: StageSize = { width: 800, height: 600, covered: 0, above: 0, beside: 0 };

describe('A speaker between the plan and the picture', () => {
  // Verifies: FR-ROOM-010, FR-SPKR-009 (the finger on the floor of a turned house gives the point of the plan that is drawn there)
  it.each([0, Math.PI / 2, Math.PI, -Math.PI / 2, 0.42])('finds the plan point again with the eye turned by %s', (yaw) => {
    const eye: Eye = { x: 3, y: 0, z: -2, yaw, pitch: 1.35, distance: 20 };
    const view = viewOf(eye, stage);
    for (const point of [{ x: 30, y: 370 }, { x: 300, y: 200 }, { x: 512, y: 61 }]) {
      const spot = spotInRoom(point, plan, size);
      const at = view.toStage([room.x + spot.x, 0, room.z + spot.z]);
      const floor = floorAt(at, view, 0)!;
      expect(pointInRoom({ x: floor.x - room.x, z: floor.z - room.z }, plan, size)).toEqual(point);
    }
  });

  // Verifies: FR-SPKR-009 (the walls are the bounds, also for a hall and a cupboard drawn in another size than their plan)
  it.each([
    { plan, size, spot: { x: 9, z: 9 }, point: { x: 570, y: 30 } },
    { plan, size, spot: { x: -9, z: -9 }, point: { x: 30, y: 370 } },
    { plan: { width: 3000, height: 1000 }, size: { width: 13, depth: 13 / 3 }, spot: { x: 9, z: 0 }, point: { x: 2931, y: 500 } },
    { plan: { width: 50, height: 50 }, size: { width: 1.2, depth: 1.2 }, spot: { x: -9, z: 0 }, point: { x: 13, y: 25 } },
  ])('keeps a speaker a margin away from the walls: $point', (each) => {
    const bounded = boundedSpot(each.spot, each.size);
    expect(Math.abs(bounded.x)).toBeLessThanOrEqual(each.size.width / 2 - WALL_MARGIN + 1e-9);
    expect(pointInRoom(each.spot, each.plan, each.size)).toEqual(each.point);
  });
});
