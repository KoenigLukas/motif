/**
 * Where a room lands that someone moves (pure functions): beside a neighbour or in line with it when it is close to that,
 * else on a grid, and never over another room. Lengths are metres.
 */
import { WALL } from './meshes';
import { boxAround, clamp, DEFAULT_ROOM, LONGEST, nearestFree, SHORTEST, TOUCH_GAP, type Box, type PlacedRoom, type Size, type Spot } from './packing';

/** A line that shows what a room stands in line with. It runs along the other axis, over the outer sides of the walls. */
export interface Guide {
  /** `x`: every point of the line has the same `x`. */
  readonly axis: 'x' | 'z';
  readonly at: number;
  readonly from: number;
  readonly to: number;
}

export interface Landing {
  readonly spot: Spot;
  readonly guides: readonly Guide[];
  /** The rooms it stands wall to wall with. */
  readonly touches: readonly string[];
}

/** So close on the screen a room takes the wall or the edge of a neighbour, and never from further than this in the house. */
const SNAP_PX = 14;
const SNAP_MOST = 0.6;

/** The reach of snapping at a point of the floor, for a picture that shows a metre there in `metreAt` pixels. */
export const snapReach = (view: { readonly metreAt: (at: Spot) => number } | null, at: Spot): number => Math.min(SNAP_MOST, SNAP_PX / (view?.metreAt(at) ?? 1));

/** Places count in centimetres. */
export const cm = (metres: number) => Math.round(metres * 100);
const wholeCm = (metres: number) => cm(metres) / 100;

const GRID = 0.1;
/** Two rooms wall to wall. */
const GAP = 2 * WALL.thickness;
/** Rooms further away than this along a line are no neighbours. */
const NEAR = 3;
/** A place on whole centimetres is this much off at most. */
const HOLDS = 0.011;
/** The contract takes places up to 100 m. */
const FARTHEST = 100;

type Axis = Guide['axis'];
const across = (axis: Axis): Axis => (axis === 'x' ? 'z' : 'x');
const span = ({ left, right, top, bottom }: Box, axis: Axis): readonly [number, number] => (axis === 'x' ? [left, right] : [top, bottom]);

/** The space between two boxes along an axis; below 0 they are beside each other there. */
function between(a: Box, b: Box, axis: Axis): number {
  const [[low, high], [otherLow, otherHigh]] = [span(a, axis), span(b, axis)];
  return Math.max(otherLow - high, low - otherHigh);
}

const nearest = (shifts: readonly number[], reach: number): number | undefined =>
  shifts.filter((shift) => Math.abs(shift) <= reach).sort((a, b) => Math.abs(a) - Math.abs(b))[0];

/** The smallest way to stand wall to wall with a room beside it. */
function toWall(box: Box, axis: Axis, others: readonly Box[], reach: number): number | undefined {
  const [low, high] = span(box, axis);
  const beside = others.filter((other) => between(box, other, across(axis)) < 0).map((other) => span(other, axis));
  return nearest(beside.flatMap(([otherLow, otherHigh]) => [otherHigh + GAP - low, otherLow - GAP - high]), reach);
}

/** The smallest way to have an edge in line with one of a neighbour. */
function toEdge(box: Box, axis: Axis, others: readonly Box[], reach: number): number | undefined {
  const [low, high] = span(box, axis);
  const near = others.filter((other) => between(box, other, across(axis)) < NEAR).map((other) => span(other, axis));
  return nearest(near.flatMap(([otherLow, otherHigh]) => [otherLow - low, otherHigh - high]), reach);
}

function snapped(wish: Spot, size: Size, others: readonly Box[], reach: number): Spot {
  const spot = { x: wish.x, z: wish.z };
  const start = boxAround(spot, size);
  const way = (axis: Axis) => Math.abs(toWall(start, axis, others, reach) ?? Infinity);
  // The closer wall first: with it the room may already be clear of the other one.
  for (const axis of way('z') < way('x') ? (['z', 'x'] as const) : (['x', 'z'] as const)) {
    const box = boxAround(spot, size);
    const onGrid = Math.round(spot[axis] / GRID) * GRID - spot[axis];
    spot[axis] += toWall(box, axis, others, reach) ?? toEdge(box, axis, others, reach) ?? onGrid;
  }
  return spot;
}

function guidesOf(box: Box, others: readonly Box[]): readonly Guide[] {
  const lines = new Map<string, Guide>();
  for (const axis of ['x', 'z'] as const) {
    const [low, high] = span(box, axis);
    for (const other of others) {
      const cross = across(axis);
      const [space, [otherLow, otherHigh]] = [between(box, other, cross), span(other, axis)];
      if (space >= NEAR) continue;
      const isHeld = (a: number, b: number) => Math.abs(a - b) < HOLDS;
      const [first, last] = [low - WALL.thickness, high + WALL.thickness];
      const at = [
        ...(isHeld(low, otherLow) || (space < 0 && isHeld(low, otherHigh + GAP)) ? [first] : []),
        ...(isHeld(high, otherHigh) || (space < 0 && isHeld(high, otherLow - GAP)) ? [last] : []),
      ];
      const [[a, b], [c, d]] = [span(box, cross), span(other, cross)];
      for (const line of at) {
        const key = `${axis}${line}`;
        const before = lines.get(key);
        lines.set(key, { axis, at: line, from: Math.min(a, c, before?.from ?? a), to: Math.max(b, d, before?.to ?? b) });
      }
    }
  }
  return [...lines.values()];
}

/** The rooms a box stands wall to wall with. */
function touching(box: Box, rooms: readonly PlacedRoom[], others: readonly Box[]): readonly string[] {
  const isBeside = (other: Box) => (['x', 'z'] as const).some((axis) => between(box, other, axis) < GAP + HOLDS && between(box, other, across(axis)) < 0);
  return rooms.filter((_, index) => isBeside(others[index]!)).map(({ id }) => id);
}

/**
 * The place for a room of `size` whose middle is wanted at `wish`. Within `reach` it takes the wall or the edge of a
 * neighbour; `null` takes the wish as it is, for a move by keys. Over another room it is the nearest free place.
 */
export function landing(wish: Spot, size: Size, rooms: readonly PlacedRoom[], reach: number | null): Landing {
  const others = rooms.map((room) => boxAround(room, room));
  const inReach = { x: clamp(wish.x, -FARTHEST, FARTHEST), z: clamp(wish.z, -FARTHEST, FARTHEST) };
  const wanted = reach === null ? inReach : snapped(inReach, size, others, reach);
  const free = nearestFree({ x: wholeCm(wanted.x), z: wholeCm(wanted.z) }, size, others, GAP);
  const spot = { x: wholeCm((free.left + free.right) / 2), z: wholeCm((free.top + free.bottom) / 2) };
  return { spot, guides: guidesOf(boxAround(spot, size), others), touches: touching(boxAround(spot, size), rooms, others) };
}

/** A wall or a corner of a room: -1 the left or back one, 1 the right or front one, 0 the axis that stays. */
export interface Handle {
  readonly x: -1 | 0 | 1;
  readonly z: -1 | 0 | 1;
}

export const HANDLES: readonly Handle[] = [
  { x: -1, z: -1 }, { x: 0, z: -1 }, { x: 1, z: -1 },
  { x: -1, z: 0 }, { x: 1, z: 0 },
  { x: -1, z: 1 }, { x: 0, z: 1 }, { x: 1, z: 1 },
];

/** A room as it would be: its middle, its size and what it keeps to. */
export interface Outline extends Spot, Size {
  readonly guides: readonly Guide[];
  readonly touches: readonly string[];
}

/** Where a wall wants to be, taken to the wall of a neighbour or else in line with one. */
function snappedEdge(box: Box, axis: Axis, side: -1 | 1, others: readonly Box[], reach: number): number | undefined {
  const edge = span(box, axis)[side < 0 ? 0 : 1];
  const spans = (within: number) => others.filter((other) => between(box, other, across(axis)) < within).map((other) => span(other, axis));
  const shifts = (to: readonly number[]) => nearest(to.map((at) => at - edge), reach);
  const shift = shifts(spans(0).map(([low, high]) => (side < 0 ? high + GAP : low - GAP))) ?? shifts(spans(NEAR).flat());
  return shift === undefined ? undefined : edge + shift;
}

/**
 * The room after the walls of `handle` were taken `by` so far; the walls across stay. A wall takes the wall or the edge
 * of a neighbour within `reach` and else a length on the grid; `null` takes the way as it is, for keys. It stops at a
 * neighbour, and a side stays between the shortest and the longest. The middle is kept in whole centimetres, so a side of
 * an odd length lets the wall across move by half of one; that is accepted.
 */
export function resized(room: Size & Spot, handle: Handle, by: Spot, rooms: readonly PlacedRoom[], reach: number | null): Outline {
  const others = rooms.map((each) => boxAround(each, each));
  let { x, z, width, depth } = room;
  for (const axis of ['x', 'z'] as const) {
    const side = handle[axis];
    if (side === 0) continue;
    const box = boxAround({ x, z }, { width, depth });
    const [low, high] = span(box, axis);
    const [fixed, edge] = side > 0 ? [low, high] : [high, low];
    const now = high - low;
    const moved = edge + by[axis];
    const wish = axis === 'x' ? { ...box, ...(side > 0 ? { right: moved } : { left: moved }) } : { ...box, ...(side > 0 ? { bottom: moved } : { top: moved }) };
    const taken = reach === null ? moved : (snappedEdge(wish, axis, side, others, reach) ?? fixed + side * Math.round((side * (moved - fixed)) / GRID) * GRID);
    // As far as the next room in that direction; one that is closer than a wall already does not push back.
    const space = others
      .filter((other) => between(box, other, across(axis)) < TOUCH_GAP)
      .map((other) => side * (span(other, axis)[side > 0 ? 0 : 1] - fixed) - GAP)
      .filter((free) => free > -HOLDS);
    const most = Math.min(LONGEST, Math.max(now, Math.min(...space)));
    const long = wholeCm(Math.max(SHORTEST, Math.min(most, side * (taken - fixed))));
    const middle = long === wholeCm(now) ? (axis === 'x' ? x : z) : clamp(wholeCm(fixed + (side * long) / 2), -FARTHEST, FARTHEST);
    if (axis === 'x') [x, width] = [middle, long];
    else [z, depth] = [middle, long];
  }
  const box = boxAround({ x, z }, { width, depth });
  return { x, z, width, depth, guides: guidesOf(box, others), touches: touching(box, rooms, others) };
}

/** Whether a point of the floor lies in no room and in no wall. */
export const isFreeFloor = ({ x, z }: Spot, rooms: readonly PlacedRoom[]): boolean =>
  rooms.every((room) => Math.abs(x - room.x) > room.width / 2 + WALL.thickness || Math.abs(z - room.z) > room.depth / 2 + WALL.thickness);

/** A room drawn from `start` to `end`, both corners snapped as walls are; without an `end`, one of the usual size. */
export function drawnRoom(start: Spot, end: Spot | null, rooms: readonly PlacedRoom[], reach: number): Outline {
  const usual = (wish: Spot, size: Size): Outline => {
    const { spot, guides, touches } = landing(wish, size, rooms, null);
    return { ...spot, width: size.width, depth: size.depth, guides, touches };
  };
  if (!end) return usual(start, DEFAULT_ROOM);
  const others = rooms.map((each) => boxAround(each, each));
  const handle: Handle = { x: end.x < start.x ? -1 : 1, z: end.z < start.z ? -1 : 1 };
  const corner = { x: start.x, z: start.z };
  for (const axis of ['x', 'z'] as const) {
    const side = handle[axis] < 0 ? 1 : -1;
    const point = { left: corner.x, right: corner.x, top: corner.z, bottom: corner.z };
    corner[axis] = wholeCm(snappedEdge(point, axis, side, others, reach) ?? Math.round(corner[axis] / GRID) * GRID);
  }
  const made = resized({ ...corner, width: 0, depth: 0 }, handle, { x: end.x - corner.x, z: end.z - corner.z }, rooms, reach);
  // Where there is not even room for the shortest sides, it goes to the nearest free place.
  const box = boxAround(made, made);
  const isOver = others.some((other) => between(box, other, 'x') < TOUCH_GAP - HOLDS && between(box, other, 'z') < TOUCH_GAP - HOLDS);
  return isOver ? usual(made, made) : made;
}

const ARROWS: Readonly<Record<string, readonly [right: number, near: number]>> = { ArrowRight: [1, 0], ArrowLeft: [-1, 0], ArrowDown: [0, 1], ArrowUp: [0, -1] };

/** The way of an arrow key as it is seen on the screen, for an eye turned by `yaw`; null for another key. */
export function arrowStep(key: string, isFar: boolean, yaw: number): Spot | null {
  const arrow = ARROWS[key];
  if (!arrow) return null;
  const [right, near] = arrow;
  const quarter = Math.round(yaw / (Math.PI / 2)) * (Math.PI / 2);
  const [sin, cos] = [Math.round(Math.sin(quarter)), Math.round(Math.cos(quarter))];
  const step = isFar ? 1 : GRID;
  return { x: (right * cos + near * sin) * step, z: (near * cos - right * sin) * step };
}

/** The walls that are on the right and in front, for an eye turned by `yaw`. */
export function wallsOnScreen(yaw: number): { readonly right: Handle; readonly front: Handle } {
  const quarter = Math.round(yaw / (Math.PI / 2)) * (Math.PI / 2);
  const [sin, cos] = [Math.round(Math.sin(quarter)), Math.round(Math.cos(quarter))] as [Handle['x'], Handle['x']];
  return { right: { x: cos, z: (0 - sin) as Handle['z'] }, front: { x: sin, z: cos } };
}

/** A way through the house as it is seen on the screen, in whole centimetres. */
export function wayOnScreen(from: Spot, to: Spot, yaw: number): { readonly right: number; readonly near: number } {
  const quarter = Math.round(yaw / (Math.PI / 2)) * (Math.PI / 2);
  const [dx, dz] = [to.x - from.x, to.z - from.z];
  return { right: cm(dx * Math.cos(quarter) - dz * Math.sin(quarter)), near: cm(dx * Math.sin(quarter) + dz * Math.cos(quarter)) };
}
