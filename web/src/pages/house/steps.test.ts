import { describe, expect, it } from 'vitest';
import type { Room } from '../../api';
import { keptInHouse, leftBy, rebased, standing, type Step } from './steps';

const room = (id: string, place: { x: number; z: number } | null) => ({ id, floorId: 'floor', place }) as Room;
const step = (over: Partial<Step> = {}): Step => ({
  roomId: 'moved', name: 'Moved', stands: new Map(),
  from: { floorId: 'floor', place: { x: 0, z: 0 } }, to: { floorId: 'floor', place: { x: 100, z: 0 } }, ...over,
});

describe('the steps of arranging', () => {
  // Verifies: FR-ROOM-012 (the server's cases of setRoomPlaces: a chain of sizes and the way back move no speaker)
  it('keeps a speaker at its spot through sizes and back', () => {
    const shape = (x: number, z: number, width: number, height: number) => ({ place: { x, z }, size: { width, height } });
    const start = shape(-7, 13, 401, 300);
    const chain = [shape(-6, 12, 402, 301), shape(-57, 63, 504, 402), shape(-8, 14, 404, 301), start];
    for (const point of [{ x: 1, y: 1 }, { x: 101, y: 51 }, { x: 400, y: 299 }]) {
      let at = point;
      let before = start;
      for (const next of chain) {
        at = keptInHouse(at, before.size, next.size, before.place, next.place);
        before = next;
      }
      expect(at).toEqual(point);
    }
    expect(keptInHouse({ x: 390, y: 60 }, { width: 400, height: 300 }, { width: 300, height: 300 }, { x: 0, z: 0 }, { x: -50, z: 0 })).toEqual({ x: 300, y: 60 });
    expect(keptInHouse({ x: 100, y: 60 }, { width: 400, height: 300 }, { width: 500, height: 300 }, null, { x: 900, z: 900 })).toEqual({ x: 150, y: 60 });
  });

  // Verifies: FR-ROOM-012 (a neighbour is stored where it is drawn, unless someone placed it meanwhile)
  it('leaves a neighbour alone that someone else placed meanwhile', () => {
    const stands = new Map([
      ['loose', { stored: null, drawn: { x: 500, z: 0 } }],
      ['placed', { stored: null, drawn: { x: 900, z: 0 } }],
    ]);
    const rooms = [room('loose', null), room('placed', { x: 2000, z: 0 })];
    expect(standing(rooms, step({ stands }), 'floor')).toEqual([{ roomId: 'loose', place: { x: 500, z: 0 } }]);
  });

  // Verifies: FR-ROOM-012 (what waits behind a refused change starts where that one did, by as much as it changed)
  it('rebuilds a waiting step on the start of a refused one', () => {
    const size = (width: number, to: number) => ({ from: { width, height: 300 }, to: { width: to, height: 300 }, positions: new Map() });
    const refused = step({ to: { floorId: 'floor', place: { x: 50, z: 0 } }, size: size(400, 500), seen: null });
    const start = { from: refused.from, size: refused.size!.from, seen: refused.seen };
    const move = step({ from: refused.to, to: { floorId: 'floor', place: { x: 100, z: 700 } } });
    expect(rebased(move, start)).toMatchObject({ from: refused.from, to: move.to });
    // The same wall again: the wall across stays.
    const again = step({ from: refused.to, to: { floorId: 'floor', place: { x: 100, z: 0 } }, size: size(500, 600) });
    const made = rebased(again, start);
    expect(made).toMatchObject({ from: refused.from, to: { place: { x: 50, z: 0 } }, size: { from: { width: 400 }, to: { width: 500 } } });
    expect(leftBy(made, start)).toMatchObject({ from: made.to, size: { width: 500 }, seen: made.to.place });
    // No side grows past what a hand may size, and the wall across stays then too.
    const longer = rebased(again, { ...start, size: { width: 1250, height: 300 } });
    expect(longer).toMatchObject({ to: { place: { x: 25, z: 0 } }, size: { to: { width: 1300 } } });
  });
});
