/**
 * The eye that looks at the house, and what lies under a finger (pure functions). It circles a point on the
 * floor of one level (`y` is the height of that level): `yaw` around it, `pitch` above the floor, both in radians. Lengths are metres.
 */
import { PLATE } from './meshes';
import { clamp, type PlacedRoom, type Spot } from './packing';

export interface Eye {
  readonly x: number;
  readonly y: number;
  readonly z: number;
  readonly yaw: number;
  readonly pitch: number;
  readonly distance: number;
}

/** The canvas in CSS pixels, how much of it a sheet covers at the bottom, the heading above and the switch at the left. */
export interface StageSize {
  readonly width: number;
  readonly height: number;
  readonly covered: number;
  readonly above: number;
  readonly beside: number;
}

export type Vec3 = readonly [number, number, number];
export type Matrix = Float32Array;

/** A long lens: a miniature on a table, not a view from inside. */
const LENS = Math.tan((26 * Math.PI) / 360);
export const PITCH_MIN = 0.5;
export const PITCH_MAX = 1.35;
export const DISTANCE_MIN = 6;
const NEAR = 1.5;
const FAR = 400;

export interface View {
  readonly matrix: Matrix;
  readonly position: Vec3;
  /** The point of the canvas (CSS pixels) of a point of the house, and the pixels of a metre there. */
  readonly toStage: (point: Vec3) => { readonly x: number; readonly y: number; readonly scale: number };
  /** The direction of the ray through a point of the canvas. */
  readonly rayAt: (x: number, y: number) => Vec3;
}

/** The free part of the stage is the middle of the picture. */
export function viewOf(eye: Eye, stage: StageSize): View {
  const [sinYaw, cosYaw, sinPitch, cosPitch] = [Math.sin(eye.yaw), Math.cos(eye.yaw), Math.sin(eye.pitch), Math.cos(eye.pitch)];
  const back: Vec3 = [sinYaw * cosPitch, sinPitch, cosYaw * cosPitch];
  const right: Vec3 = [cosYaw, 0, -sinYaw];
  const up: Vec3 = [-sinYaw * sinPitch, cosPitch, -cosYaw * sinPitch];
  const position: Vec3 = [eye.x + back[0] * eye.distance, eye.y + back[1] * eye.distance, eye.z + back[2] * eye.distance];
  const width = Math.max(1, stage.width);
  const height = Math.max(1, stage.height);
  const free = Math.max(1, height - stage.covered - stage.above);
  // The lens belongs to the smaller side of the free part, so a narrow phone sees as much as a wide window.
  const focal = Math.min(Math.max(1, width - stage.beside), free) / 2 / LENS;
  const lift = (stage.covered - stage.above) / 2;
  const middle = (width + stage.beside) / 2;
  const along = (axis: Vec3, point: Vec3) =>
    axis[0] * (point[0] - position[0]) + axis[1] * (point[1] - position[1]) + axis[2] * (point[2] - position[2]);
  const toStage = (point: Vec3) => {
    const scale = focal / Math.max(NEAR, -along(back, point));
    return { x: middle + along(right, point) * scale, y: height / 2 - lift - along(up, point) * scale, scale };
  };
  const rayAt = (x: number, y: number): Vec3 => {
    const [a, b] = [(x - middle) / focal, (height / 2 - lift - y) / focal];
    const ray = [0, 1, 2].map((i) => right[i]! * a + up[i]! * b - back[i]!) as [number, number, number];
    const length = Math.hypot(...ray);
    return [ray[0] / length, ray[1] / length, ray[2] / length];
  };
  const [fx, fy, aside, shift] = [(2 * focal) / width, (2 * focal) / height, stage.beside / width, (2 * lift) / height];
  const [depthA, depthB] = [(NEAR + FAR) / (NEAR - FAR), (2 * NEAR * FAR) / (NEAR - FAR)];
  const row = (axis: Vec3): readonly number[] => [...axis, -(axis[0] * position[0] + axis[1] * position[1] + axis[2] * position[2])];
  const [r, u, b] = [row(right), row(up), row(back)];
  const matrix = new Float32Array(16);
  for (let column = 0; column < 4; column += 1) {
    const w = -b[column]!;
    matrix[column * 4] = fx * r[column]! + aside * w;
    matrix[column * 4 + 1] = fy * u[column]! + shift * w;
    matrix[column * 4 + 2] = depthA * b[column]! + (column === 3 ? depthB : 0);
    matrix[column * 4 + 3] = w;
  }
  return { matrix, position, toStage, rayAt };
}

export interface Ground {
  readonly x: number;
  readonly z: number;
  readonly width: number;
  readonly depth: number;
}

/** The height of a wall with a speaker behind it. */
const STANDING = 0.7;

/** A ground that lies on another height than what is looked at. */
export interface GroundAt extends Ground {
  readonly y?: number;
}

const cornersOf = (grounds: readonly GroundAt[], base: number): readonly Vec3[] =>
  grounds.flatMap(({ x, y: own = base, z, width, depth }) =>
    [-0.5, 0.5].flatMap((a) => [-0.5, 0.5].flatMap((b) => [own, own + STANDING].map((y): Vec3 => [x + a * width, y, z + b * depth]))),
  );

/** Pixels of the picture kept free for the levels next to this one, besides the margin. */
export interface Spare {
  readonly above: number;
  readonly below: number;
}

/** The nearest eye that sees all of `grounds`, `y` high unless they say otherwise, with `margin` pixels around them, in the middle of the picture. */
export function eyeFor(
  grounds: readonly GroundAt[], look: Pick<Eye, 'yaw' | 'pitch'>, stage: StageSize, margin: number, y = 0, spare: Spare = { above: 0, below: 0 },
): Eye {
  const corners = cornersOf(grounds, y);
  const free = { width: stage.width - stage.beside - 2 * margin, height: stage.height - stage.covered - stage.above - spare.above - spare.below - 2 * margin };
  const middle = (stage.height - stage.covered + stage.above + spare.above - spare.below) / 2;
  const [sin, cos] = [Math.sin(look.yaw), Math.cos(look.yaw)];
  let eye: Eye = { x: grounds[0]?.x ?? 0, y, z: grounds[0]?.z ?? 0, ...look, distance: 40 };
  // Each round looks at the picture it would give, then moves to its middle and closer or away. It settles at once.
  for (let round = 0; round < 12; round += 1) {
    const { toStage } = viewOf(eye, stage);
    const seen = corners.map(toStage);
    const [xs, ys] = [seen.map(({ x }) => x), seen.map(({ y }) => y)];
    const [left, right, top, bottom] = [Math.min(...xs), Math.max(...xs), Math.min(...ys), Math.max(...ys)];
    const { scale } = toStage([eye.x, y, eye.z]);
    const aside = ((left + right) / 2 - (stage.width + stage.beside) / 2) / scale;
    const nearer = ((top + bottom) / 2 - middle) / scale / Math.sin(look.pitch);
    const tight = Math.max((right - left) / Math.max(1, free.width), (bottom - top) / Math.max(1, free.height));
    eye = {
      ...eye,
      x: eye.x + cos * aside + sin * nearer,
      z: eye.z - sin * aside + cos * nearer,
      distance: Math.min(300, Math.max(DISTANCE_MIN, eye.distance * tight)),
    };
  }
  return eye;
}

/** Whether `eye` sees all of `grounds`, `y` high, with `margin` pixels around them. */
export function seesAll(grounds: readonly GroundAt[], eye: Eye, stage: StageSize, margin: number, y: number): boolean {
  const { toStage } = viewOf(eye, stage);
  return cornersOf(grounds, y).map(toStage).every((at) =>
    Math.min(at.x - stage.beside, stage.width - at.x, at.y - stage.above, stage.height - stage.covered - at.y) >= margin);
}

/** How far `eye` goes back until every level is in the picture, without looking elsewhere. */
export function stackDistance(levels: readonly { readonly base: number; readonly ground: Ground }[], eye: Eye, stage: StageSize, margin: number): number {
  const corners = levels.flatMap(({ base, ground }) => cornersOf([ground], base));
  const half = { width: (stage.width - stage.beside) / 2 - margin, height: (stage.height - stage.covered - stage.above) / 2 - margin };
  const middle = (stage.height - stage.covered + stage.above) / 2;
  let { distance } = eye;
  for (let round = 0; round < 12; round += 1) {
    const seen = corners.map(viewOf({ ...eye, distance }, stage).toStage);
    const tight = Math.max(...seen.map(({ x, y }) => Math.max(Math.abs(x - (stage.width + stage.beside) / 2) / Math.max(1, half.width), Math.abs(y - middle) / Math.max(1, half.height))));
    distance = Math.min(300, Math.max(DISTANCE_MIN, distance * tight));
  }
  return distance;
}

/** Nobody gets lost: never under the lowest level or over the highest (`top`), never away from the house, never further than the whole of it. */
export function withinLimits(eye: Eye, house: Ground, farthest: number, top = 0): Eye {
  return {
    x: clamp(eye.x, house.x - house.width / 2, house.x + house.width / 2),
    y: clamp(eye.y, 0, top),
    z: clamp(eye.z, house.z - house.depth / 2, house.z + house.depth / 2),
    yaw: eye.yaw,
    pitch: clamp(eye.pitch, PITCH_MIN, PITCH_MAX),
    distance: clamp(eye.distance, DISTANCE_MIN, Math.max(DISTANCE_MIN, farthest)),
  };
}

/** `yaw` by whole turns, so that the way from `from` is the short one. */
export function nearestTurn(yaw: number, from: number): number {
  return yaw + Math.round((from - yaw) / (2 * Math.PI)) * 2 * Math.PI;
}

/** Where a ray enters an upright box, as the distance along it; null when it passes by. */
function enters(origin: Vec3, ray: Vec3, low: Vec3, high: Vec3): number | null {
  let [near, far] = [0, Infinity];
  for (let axis = 0; axis < 3; axis += 1) {
    const [o, d, a, b] = [origin[axis]!, ray[axis]!, low[axis]!, high[axis]!];
    if (Math.abs(d) < 1e-9) {
      if (o < a || o > b) return null;
      continue;
    }
    const [first, second] = [(a - o) / d, (b - o) / d];
    near = Math.max(near, Math.min(first, second));
    far = Math.min(far, Math.max(first, second));
    if (near > far) return null;
  }
  return near;
}

/** The point of the floor, `base` high, under a point of the canvas; null when one looks past it to the sky. */
export function floorAt(point: { readonly x: number; readonly y: number }, view: View, base: number): Spot | null {
  const [x, y, z] = view.rayAt(point.x, point.y);
  const distance = (base - view.position[1]) / y;
  return distance > 0 && Number.isFinite(distance) ? { x: view.position[0] + x * distance, z: view.position[2] + z * distance } : null;
}

/** From where one looks first: on an upright phone from higher up, so that the house fills more of it. */
export function firstLook({ width, height, covered, above, beside }: StageSize): Pick<Eye, 'yaw' | 'pitch'> {
  return width - beside < (height - covered - above) * 1.05 ? { yaw: 0.3, pitch: 1.02 } : { yaw: 0.42, pitch: 0.82 };
}

/** A thing a finger can touch; a speaker has a room or stands outside. */
export type Hit = { readonly kind: 'room' | 'speaker'; readonly id: string };

/** A level next to the current one; `id` null is the level without a floor. */
export interface FloorHit {
  readonly kind: 'floor';
  readonly id: string | null;
}

export interface Standing extends Spot {
  readonly id: string;
}

/** What a finger can reach: the current level, and of the others only their plates. */
export interface Scene {
  readonly base: number;
  readonly ground: Ground;
  readonly neighbours: readonly { readonly id: string | null; readonly base: number; readonly ground: Ground }[];
  readonly rooms: readonly PlacedRoom[];
  readonly speakers: readonly Standing[];
  readonly wall: { readonly height: number; readonly thickness: number };
  readonly speakerHeight: number;
}

/** A speaker drawn smaller than this is part of its room: a tap in the overview means the room. */
export const SPEAKER_TAP_PX = 34;
/** The least reach of a finger around a speaker. */
const FINGER_PX = 24;

/**
 * What lies under a point of the canvas. A speaker counts once it is large enough to be meant, or where it is meant
 * for sure (`isMeant`): it stands outside, or its room is open. A room is its floor and its walls, whichever comes first.
 * Another level counts only where the current one has nothing, not even its plate.
 */
export function hitAt(point: { readonly x: number; readonly y: number }, view: View, scene: Scene, isMeant: (id: string) => boolean): Hit | FloorHit | null {
  const { base } = scene;
  let near: { readonly id: string; readonly distance: number } | null = null;
  for (const speaker of scene.speakers) {
    const { x, y, scale } = view.toStage([speaker.x, base + scene.speakerHeight / 2, speaker.z]);
    const tall = scale * scene.speakerHeight;
    if (tall < SPEAKER_TAP_PX && !isMeant(speaker.id)) continue;
    const distance = Math.hypot(point.x - x, point.y - y);
    if (distance <= Math.max(FINGER_PX, tall * 0.6) && (near === null || distance < near.distance)) near = { id: speaker.id, distance };
  }
  if (near) return { kind: 'speaker', id: near.id };
  const ray = view.rayAt(point.x, point.y);
  const { height, thickness } = scene.wall;
  let first: { readonly id: string; readonly distance: number } | null = null;
  for (const { id, x, z, width, depth } of scene.rooms) {
    const [left, right, top, bottom] = [x - width / 2 - thickness, x + width / 2 + thickness, z - depth / 2 - thickness, z + depth / 2 + thickness];
    const parts: readonly (readonly [Vec3, Vec3])[] = [
      [[left, base - 0.02, top], [right, base, bottom]],
      [[left, base, top], [right, base + height, top + thickness]],
      [[left, base, bottom - thickness], [right, base + height, bottom]],
      [[left, base, top], [left + thickness, base + height, bottom]],
      [[right - thickness, base, top], [right, base + height, bottom]],
    ];
    for (const [low, high] of parts) {
      const distance = enters(view.position, ray, low, high);
      if (distance !== null && (first === null || distance < first.distance)) first = { id, distance };
    }
  }
  if (first) return { kind: 'room', id: first.id };
  const plateAt = (ground: Ground, y: number, tall: number) =>
    enters(
      view.position, ray,
      [ground.x - ground.width / 2, y - PLATE.thickness, ground.z - ground.depth / 2],
      [ground.x + ground.width / 2, y + tall, ground.z + ground.depth / 2],
    );
  if (plateAt(scene.ground, base, 0) !== null) return null;
  let next: { readonly id: string | null; readonly distance: number } | null = null;
  for (const { id, base: other, ground } of scene.neighbours) {
    // With the height of its walls: of a level above nothing else is seen.
    const distance = plateAt(ground, other, height);
    if (distance !== null && (next === null || distance < next.distance)) next = { id, distance };
  }
  return next && { kind: 'floor', id: next.id };
}
