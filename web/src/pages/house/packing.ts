/**
 * Where the rooms of the house stand (pure functions). The data has no layout of the house, so the rooms are
 * packed: the largest first, each beside one that stands already, where the house stays closest to a square.
 * Rooms someone arranged keep their places, and the others are packed beside them.
 * The same rooms always give the same house. All lengths are metres; `x` runs to the right and `z` to the front.
 */

import { WALL } from './meshes';

export interface PlanLike {
  readonly width: number;
  readonly height: number;
}

export interface Size {
  readonly width: number;
  readonly depth: number;
}

export interface RoomSize extends Size {
  readonly id: string;
}

/** A room to be placed; `place` is its middle once someone arranged it. */
export interface RoomToPlace extends RoomSize {
  readonly place?: Spot | null;
}

/** A room in the house: `x` and `z` are its centre. */
export interface PlacedRoom extends RoomSize {
  readonly x: number;
  readonly z: number;
}

export interface Spot {
  readonly x: number;
  readonly z: number;
}

/** The space between two rooms, wide enough for a name. */
export const ROOM_GAP = 0.75;
/** Arranged rooms may touch with their walls. Places are whole centimetres, so a hair less counts as touching too. */
export const TOUCH_GAP = 2 * WALL.thickness - 0.01;
/** A room without a plan. */
export const DEFAULT_ROOM: Size = { width: 4.2, depth: 3.4 };
/** A speaker keeps this distance to the walls, so none stands in one. */
export const WALL_MARGIN = 0.3;

/** A room is drawn this long at most and this short at least, and sized by hand between the two. */
export const LONGEST = 13;
export const SHORTEST = 1.2;

/** The size a room is drawn in: its plan's, but a hall does not make the others tiny and a cupboard stays in reach. */
export function drawnSize(plan: PlanLike | null | undefined): Size {
  if (!plan) return DEFAULT_ROOM;
  const longest = Math.max(plan.width, plan.height) / 100;
  const scale = Math.min(1, LONGEST / longest);
  const side = (cm: number) => Math.max(SHORTEST, (cm / 100) * scale);
  return { width: side(plan.width), depth: side(plan.height) };
}

export interface Box {
  readonly left: number;
  readonly top: number;
  readonly right: number;
  readonly bottom: number;
}

export const boxAround = ({ x, z }: Spot, { width, depth }: Size): Box => boxAt(x - width / 2, z - depth / 2, { width, depth });

const boxAt = (left: number, top: number, { width, depth }: Size): Box => ({ left, top, right: left + width, bottom: top + depth });

function isApart(a: Box, b: Box, gap: number): boolean {
  const slack = 1e-6;
  return (
    a.left >= b.right + gap - slack || b.left >= a.right + gap - slack || a.top >= b.bottom + gap - slack || b.top >= a.bottom + gap - slack
  );
}

/** The eight places beside `box` that share a side with it. */
function besides(box: Box, size: Size, gap: number): Box[] {
  const { width, depth } = size;
  const [left, right] = [box.left - gap - width, box.right + gap];
  const [above, below] = [box.top - gap - depth, box.bottom + gap];
  return [
    boxAt(right, box.top, size),
    boxAt(right, box.bottom - depth, size),
    boxAt(box.left, below, size),
    boxAt(box.right - width, below, size),
    boxAt(left, box.top, size),
    boxAt(left, box.bottom - depth, size),
    boxAt(box.left, above, size),
    boxAt(box.right - width, above, size),
  ];
}

interface PackedHouse extends Box {
  readonly boxes: ReadonlyMap<string, Box>;
}

export const around = (a: Box, b: Box): Box => ({
  left: Math.min(a.left, b.left),
  top: Math.min(a.top, b.top),
  right: Math.max(a.right, b.right),
  bottom: Math.max(a.bottom, b.bottom),
});

/** The free middle for a room that is nearest to `wish`: there itself, or where it stands `gap` beside one or two of the others. */
export function nearestFree(wish: Spot, size: Size, standing: readonly Box[], gap = TOUCH_GAP): Box {
  const isFree = (box: Box) => standing.every((other) => isApart(box, other, TOUCH_GAP));
  const [halfX, halfZ] = [size.width / 2 + gap, size.depth / 2 + gap];
  const xs = [wish.x, ...standing.flatMap(({ left, right }) => [left - halfX, right + halfX])];
  const zs = [wish.z, ...standing.flatMap(({ top, bottom }) => [top - halfZ, bottom + halfZ])];
  const away = ({ x, z }: Spot) => Math.hypot(x - wish.x, z - wish.z);
  const spots = xs.flatMap((x) => zs.map((z) => ({ x, z }))).sort((a, b) => away(a) - away(b));
  // Beside the outermost room there is always space.
  return boxAround(spots.find((spot) => isFree(boxAround(spot, size)))!, size);
}

/** The arranged rooms in their places. Where two overlap, for example after a new plan, the smaller one makes way. */
function boxesOfPlaced(rooms: readonly RoomToPlace[]): ReadonlyMap<string, Box> {
  const boxes = new Map<string, Box>();
  for (const room of largestFirst(rooms, ORDERS[0]!)) if (room.place) boxes.set(room.id, nearestFree(room.place, room, [...boxes.values()]));
  return boxes;
}

/** Puts one room after the other where the house stays compact, then small, then has it near its middle. */
function build(order: readonly RoomSize[], gap: number, fixed: ReadonlyMap<string, Box>): PackedHouse | null {
  const boxes = new Map(fixed);
  let house: Box | null = fixed.size > 0 ? [...fixed.values()].reduce(around) : null;
  for (const room of order) {
    const standing = [...boxes.values()];
    const offers: readonly Box[] = house === null ? [boxAt(0, 0, room)] : standing.flatMap((box) => besides(box, room, gap));
    let best: { readonly box: Box; readonly house: Box; readonly score: readonly number[] } | null = null;
    for (const box of offers) {
      if (standing.some((other) => !isApart(box, other, gap))) continue;
      const whole: Box = house === null ? box : around(house, box);
      const [width, depth] = [whole.right - whole.left, whole.bottom - whole.top];
      const middle = Math.hypot(box.left + box.right - whole.left - whole.right, box.top + box.bottom - whole.top - whole.bottom);
      const score = [Math.max(width, depth), width * depth, middle].map((value) => Math.round(value * 1000));
      const lead = best === null ? 0 : score.findIndex((value, index) => value !== best!.score[index]);
      if (best === null || (lead >= 0 && score[lead]! < best.score[lead]!)) best = { box, house: whole, score };
    }
    // A free side always exists: the outermost room has one.
    boxes.set(room.id, best!.box);
    house = best!.house;
  }
  return house && { ...house, boxes };
}

/** What to put first: a large room, a deep one, a wide one. Which of them gives the best house depends on the rooms. */
const ORDERS: readonly ((room: Size) => number)[] = [({ width, depth }) => width * depth, ({ depth }) => depth, ({ width }) => width];

const largestFirst = <T extends RoomSize>(rooms: readonly T[], weight: (room: Size) => number): readonly T[] =>
  [...rooms].sort((a, b) => weight(b) - weight(a) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));

/**
 * The rooms in their places, in the order given, with the middle and the size of the whole. The middle is 0, 0
 * unless rooms have a place of their own: those count from there, so nothing moves them.
 */
export function packRooms(rooms: readonly RoomToPlace[], gap = ROOM_GAP): Size & Spot & { readonly rooms: readonly PlacedRoom[] } {
  const fixed = boxesOfPlaced(rooms);
  const loose = rooms.filter(({ id }) => !fixed.has(id));
  let best: { readonly house: PackedHouse; readonly score: number } | null = null;
  for (const weight of ORDERS) {
    const house = build(largestFirst(loose, weight), gap, fixed);
    if (!house) break;
    const [width, depth] = [house.right - house.left, house.bottom - house.top];
    const score = Math.round(width * depth * Math.sqrt(Math.max(width / depth, depth / width)) * 1000);
    if (best === null || score < best.score) best = { house, score };
  }
  if (best === null) return { x: 0, z: 0, width: 0, depth: 0, rooms: [] };
  const { left, right, top, bottom, boxes } = best.house;
  /** The box whose middle becomes 0, 0. */
  const from = fixed.size > 0 ? boxAt(0, 0, { width: 0, depth: 0 }) : best.house;
  return {
    x: (left + right - from.left - from.right) / 2,
    z: (top + bottom - from.top - from.bottom) / 2,
    width: right - left,
    depth: bottom - top,
    rooms: rooms.map((room) => {
      const box = boxes.get(room.id)!;
      return { id: room.id, width: room.width, depth: room.depth, x: (box.left + box.right - from.left - from.right) / 2, z: (box.top + box.bottom - from.top - from.bottom) / 2 };
    }),
  };
}

/** Between two values; in the middle of them when they are the wrong way round. */
export const clamp = (value: number, low: number, high: number) => (low > high ? (low + high) / 2 : Math.min(high, Math.max(low, value)));

/** A point of the plan (centimetres, from its bottom-left corner, `y` upwards: D-206) from the middle of the drawn room. */
export function spotInRoom(point: { readonly x: number; readonly y: number }, plan: PlanLike, size: Size): Spot {
  return boundedSpot({ x: (point.x / plan.width - 0.5) * size.width, z: (0.5 - point.y / plan.height) * size.depth }, size);
}

/** A spot from the middle of a drawn room, kept inside its walls. */
export function boundedSpot({ x, z }: Spot, { width, depth }: Size): Spot {
  const [halfX, halfZ] = [width / 2 - WALL_MARGIN, depth / 2 - WALL_MARGIN];
  return { x: clamp(x, -halfX, halfX), z: clamp(z, -halfZ, halfZ) };
}

/** The way back from `spotInRoom`: the point of the plan, in whole centimetres, for a spot from the middle of the drawn room. */
export function pointInRoom(spot: Spot, plan: PlanLike, size: Size): { readonly x: number; readonly y: number } {
  const { x, z } = boundedSpot(spot, size);
  return {
    x: Math.round(clamp((x / size.width + 0.5) * plan.width, 0, plan.width)),
    y: Math.round(clamp((0.5 - z / size.depth) * plan.height, 0, plan.height)),
  };
}

/** Places for `count` speakers without one: in rows along the front edge of a room. */
export function tidyRow(count: number, size: Size, step = 0.62): readonly Spot[] {
  const inner = Math.max(0, size.width - 2 * WALL_MARGIN);
  const perRow = Math.max(1, Math.floor(inner / step + 1e-6) + 1);
  return Array.from({ length: count }, (_, index) => {
    const row = Math.floor(index / perRow);
    const inRow = Math.min(perRow, count - row * perRow);
    return { x: ((index % perRow) - (inRow - 1) / 2) * step, z: size.depth / 2 - WALL_MARGIN - row * step };
  });
}

/** The way a speaker looks: to the middle of its room, and to the front when it stands there. In radians, 0 is the front. */
export function facing({ x, z }: Spot): number {
  return Math.hypot(x, z) < 0.4 ? 0 : Math.atan2(-x, -z);
}
