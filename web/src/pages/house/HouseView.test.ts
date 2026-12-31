import { afterEach, describe, expect, it, vi } from 'vitest';
import type { View } from './camera';
import { HouseView, type HouseModel } from './HouseView';

/** A graphics card that draws nothing, and frames that run when asked. */
function picture() {
  const gl: unknown = new Proxy({}, { get: (_target, key) => (typeof key === 'string' && /^[A-Z_0-9]+$/.test(key) ? 1 : key === 'getExtension' ? () => null : () => ({})) });
  const canvas = document.createElement('canvas');
  canvas.getContext = (() => gl) as never;
  const frames: FrameRequestCallback[] = [];
  vi.stubGlobal('requestAnimationFrame', (frame: FrameRequestCallback) => frames.push(frame));
  vi.stubGlobal('cancelAnimationFrame', () => undefined);
  let height = 0;
  let seen: View | null = null;
  const view = new HouseView(canvas, { onDraw: (drawn) => {
    height = drawn.position[1];
    seen = drawn;
  }, onLost: () => undefined });
  view.setStill(true);
  const eyeHeight = () => {
    for (let time = 1; frames.length > 0 && time < 200; time += 1) frames.shift()!(time * 16);
    return height;
  };
  /** The picture once the eye rests. */
  const rest = () => {
    eyeHeight();
    return seen!;
  };
  return { view, eyeHeight, rest };
}

const MODEL: HouseModel = { levels: [{ id: 'floor', rooms: [{ id: 'room', x: 0, z: 0, width: 4, depth: 3 }], speakers: [], ground: { x: 0, z: 0, width: 5, depth: 4 }, base: 0 }] };

describe('the eye of the house', () => {
  afterEach(() => vi.unstubAllGlobals());

  // Verifies: FR-APP-018 (the mode looks steeply down also when it opens before the first picture)
  it('is as steep when arranging begins before the house is drawn as after', () => {
    const heights = [true, false].map((isEarly) => {
      const { view, eyeHeight } = picture();
      if (isEarly) view.setArranging(true);
      view.setStage({ width: 1000, height: 700, covered: 0, above: 0, beside: 0 }, 1);
      view.setModel(MODEL);
      if (!isEarly) view.setArranging(true);
      return eyeHeight();
    });
    expect(heights[0]).toBeCloseTo(heights[1]!, 1);
  });

  // Verifies: FR-SPKR-009 (a panel that opens under a dragging finger does not move the picture until the speaker is let go)
  it('stands still while a speaker is held and a panel opens', () => {
    const { view, eyeHeight } = picture();
    const stage = { width: 390, height: 800, covered: 100, above: 0, beside: 0 };
    view.setStage(stage, 1);
    view.setModel(MODEL);
    const under = () => {
      eyeHeight();
      return view.floorPoint({ x: 195, y: 400 })!.z;
    };
    const before = under();
    view.holdSpeaker({ id: 'speaker', x: 0, z: 0 });
    view.setStage({ ...stage, covered: 500 }, 1);
    expect(under()).toBeCloseTo(before, 5);
    view.holdSpeaker(null);
    expect(under()).not.toBeCloseTo(before, 1);
  });

  type Rooms = HouseModel['levels'][number]['rooms'];
  const houseOf = (rooms: Rooms): HouseModel => {
    const [xs, zs] = [rooms.flatMap(({ x, width }) => [x - width / 2, x + width / 2]), rooms.flatMap(({ z, depth }) => [z - depth / 2, z + depth / 2])];
    const [left, right, back, front] = [Math.min(...xs), Math.max(...xs), Math.min(...zs), Math.max(...zs)];
    return { levels: [{ id: 'floor', rooms, speakers: [], ground: { x: (left + right) / 2, z: (back + front) / 2, width: right - left + 1.4, depth: front - back + 1.4 }, base: 0 }] };
  };
  const ONE: Rooms = [{ id: 'one', x: 0, z: 0, width: 4, depth: 3.5 }];
  const TWO: Rooms = [{ id: 'left', x: -2.6, z: 0, width: 4, depth: 4.5 }, { id: 'right', x: 2.6, z: 0, width: 4, depth: 4.5 }];
  const MANY: Rooms = Array.from({ length: 14 }, (_, index) => ({ id: `room-${index}`, x: (index % 7) * 5, z: Math.floor(index / 7) * 4.5, width: 4, depth: 3.5 }));
  const STAGES = {
    'a wide window': { width: 1160, height: 1200, covered: 0, above: 100, beside: 0 },
    'a low window': { width: 1300, height: 420, covered: 0, above: 56, beside: 150 },
    'a phone with its sheet': { width: 390, height: 780, covered: 300, above: 80, beside: 0 },
  } as const;
  /** How far the corner that is furthest out is inside the free part of the picture; negative: it is cut off. */
  const inside = ({ toStage }: View, rooms: Rooms, stage: (typeof STAGES)[keyof typeof STAGES]) =>
    Math.min(...rooms.flatMap(({ x, z, width, depth }) => [-0.5, 0.5].flatMap((a) => [-0.5, 0.5].flatMap((b) => [0, 0.6].map((y) => {
      const at = toStage([x + a * width, y, z + b * depth]);
      return Math.min(at.x - stage.beside, stage.width - at.x, at.y - stage.above, stage.height - stage.covered - at.y);
    })))));

  // Verifies: FR-APP-018 (nothing is cut off from any side, unless someone went closer)
  it.each(Object.entries(STAGES))('keeps every room in sight from every side in %s', (_name, stage) => {
    for (const rooms of [ONE, TWO, MANY]) {
      const { view, rest } = picture();
      view.setStage({ width: 900, height: 900, covered: 0, above: 0, beside: 0 }, 1);
      view.setModel(houseOf(rooms));
      view.setStage(stage, 1);
      expect(inside(rest(), rooms, stage)).toBeGreaterThan(8);
      for (let turned = 0; turned < 8; turned += 1) {
        view.turn(Math.PI / 4 + 0.1, turned % 2 ? 0.2 : -0.15, turned % 3 === 0);
        expect(inside(rest(), rooms, stage)).toBeGreaterThan(8);
      }
    }
  });

  // Verifies: FR-ROOM-012, FR-APP-018 (a small room at the edge of a large house is reached by the button alone)
  it('goes closer to the room that is arranged', () => {
    const { view, rest } = picture();
    const stage = STAGES['a wide window'];
    view.setStage(stage, 1);
    view.setModel(houseOf(MANY));
    view.setArranging(true);
    view.setPicked('room-13');
    const room = [MANY[13]!];
    const small = rest().toStage([room[0]!.x, 0, room[0]!.z]).scale;
    for (let press = 0; press < 4; press += 1) view.zoom(0.72, false);
    expect(rest().toStage([room[0]!.x, 0, room[0]!.z]).scale).toBeGreaterThan(small * 2.5);
    expect(inside(rest(), room, stage)).toBeGreaterThan(8);
  });

  // Verifies: FR-APP-018 (the floors below are not cut off either, on whichever floor one is)
  it.each(Object.entries(STAGES))('keeps the floors below in sight in %s', (_name, stage) => {
    const [level] = houseOf(TWO).levels;
    const levels = ['cellar', 'ground', 'attic'].map((id, index) => ({ ...level!, id, base: index * 3.2 }));
    for (const current of levels) {
      const { view, rest } = picture();
      view.setStage(stage, 1);
      view.setModel({ levels });
      view.setLevel(current.id);
      for (let turned = 0; turned < 4; turned += 1) {
        const { toStage } = rest();
        const { x, z, width, depth } = level!.ground;
        for (const { base } of levels.filter((each) => each.base <= current.base)) {
          for (const [a, b] of [[-0.5, -0.5], [-0.5, 0.5], [0.5, -0.5], [0.5, 0.5]] as const) {
            const at = toStage([x + a * width, base, z + b * depth]);
            expect(Math.min(at.x - stage.beside, stage.width - at.x, at.y - stage.above, stage.height - stage.covered - at.y)).toBeGreaterThan(4);
          }
        }
        view.turn(0.8, 0, false);
      }
    }
  });

  // Verifies: FR-APP-018 (who went closer stays there; the way back ends with the whole house, from wherever it began)
  it('stays where someone went closer, and leads back to the whole house', () => {
    const { view, rest } = picture();
    const stage = STAGES['a wide window'];
    view.setStage(stage, 1);
    view.setModel(houseOf(TWO));
    view.zoom(0.4, false);
    view.pan(300, 120);
    const near = inside(rest(), TWO, stage);
    expect(near).toBeLessThan(0);
    view.setStage({ ...stage, width: 1100 }, 1);
    view.turn(0.6, 0, false);
    expect(inside(rest(), TWO, stage)).toBeLessThan(0);
    let presses = 0;
    while (view.zoom(1 / 0.72, false) && presses < 9) presses += 1;
    expect(presses).toBeLessThan(6);
    expect(inside(rest(), TWO, { ...stage, width: 1100 } as never)).toBeGreaterThan(8);
    // From there on it fits again by itself.
    view.turn(1.1, 0, false);
    expect(inside(rest(), TWO, { ...stage, width: 1100 } as never)).toBeGreaterThan(8);
  });

  // Verifies: FR-APP-018 (from an open room the way back shows the whole house too)
  it('leads from an open room to the whole house', () => {
    const { view, rest } = picture();
    const stage = STAGES['a wide window'];
    view.setStage(stage, 1);
    view.setModel(houseOf(MANY));
    view.choose({ kind: 'room', id: 'room-13' });
    expect(inside(rest(), MANY, stage)).toBeLessThan(0);
    expect(inside(rest(), MANY.slice(13), stage)).toBeGreaterThan(8);
    view.turn(1.2, 0, false);
    expect(inside(rest(), MANY.slice(13), stage)).toBeGreaterThan(8);
    for (let presses = 0; presses < 9; presses += 1) view.zoom(1 / 0.72, false);
    expect(inside(rest(), MANY, stage)).toBeGreaterThan(8);
  });
});
