/** Changes of where rooms stand, and what is sent for them (pure functions). */
import type { Room, RoomPlan, Schemas } from '../../api';
import type { PlanSize } from './planGeometry';
import type { HouseLevel } from './HouseView';
import { LONGEST, SHORTEST, type Spot } from './packing';
import { cm } from './snapping';

type RoomPlace = Schemas['RoomPlace'];
const SHORTEST_CM = cm(SHORTEST);
const LONGEST_CM = cm(LONGEST);
/** A speaker on a plan, in centimetres from its bottom-left corner (D-206). */
export interface PlanSpot {
  readonly x: number;
  readonly y: number;
}

/**
 * Where a speaker is on the plan after its room got another size, by the rule of `setRoomPlaces` (ADR 0189): it stays
 * where it stands in the house, and one that would stand outside goes to the nearest wall. A room without a place keeps
 * the distance to its middle. The mock has the server's rule of its own, as it may not read the pages.
 */
export function keptInHouse({ x, y }: PlanSpot, old: PlanSize, size: PlanSize, before: RoomPlace | null, after: RoomPlace | null): PlanSpot {
  const middle = { x: 0, z: 0 };
  const [from, to] = before && after ? [before, after] : [middle, middle];
  // Twice the left and the front edge, which may lie on half a centimetre.
  const left = (at: RoomPlace, width: number) => 2 * at.x - width;
  const front = (at: RoomPlace, height: number) => 2 * at.z + height;
  const houseX = Math.floor((left(from, old.width) + 2 * x) / 2);
  const houseZ = Math.ceil((front(from, old.height) - 2 * y) / 2);
  const inside = (value: number, side: number) => Math.min(side, Math.max(0, value));
  return {
    x: inside(Math.ceil((2 * houseX - left(to, size.width)) / 2), size.width),
    y: inside(Math.ceil((front(to, size.height) - 2 * houseZ) / 2), size.height),
  };
}
export type PlaceChange = Schemas['RoomPlacesChange']['places'][number];

/** Where a room stands; `place` null: it has none of its own. */
export interface Placing {
  readonly floorId: string | null;
  readonly place: RoomPlace | null;
}

/** The rooms beside a change. A refused change is taken out of them again (`useArranging`). */
export type Stands = Map<string, Stand>;

/** A room beside a change, as it stood then. One that is not stored where it is drawn is stored there with the change, so that it stays. */
interface Stand {
  readonly stored: RoomPlace | null;
  readonly drawn: RoomPlace;
}

/** Another size of a room. */
export interface Sizing {
  /** The plan as it was; the size the room was drawn in where it had none. */
  readonly from: PlanSize;
  readonly to: PlanSize;
  /** The speakers on the plan before. */
  readonly positions: ReadonlyMap<string, PlanSpot>;
  /** Taking a size back: the speakers that are put where they were, if they still stand where `expected` says. */
  readonly restore?: ReadonlyMap<string, { readonly to: PlanSpot; readonly expected: PlanSpot }>;
}

/** One change of this user: one drop, or one move by keys. */
export interface Step {
  readonly roomId: string;
  readonly name: string;
  readonly from: Placing;
  readonly to: Placing;
  readonly stands: Stands;
  readonly size?: Sizing;
  /** The place that was stored when the step was made (null: none); another one now means someone else moved the room. */
  readonly seen?: RoomPlace | null | undefined;
  /** The room was just drawn: it gets its first place and size. */
  readonly isNew?: boolean;
}

/** A speaker put somewhere on its room's plan, or taken off it. */
export interface Placement {
  readonly roomId: string;
  readonly speakerId: string;
  readonly name: string;
  /** Null: it had, or gets, no place. */
  readonly from: PlanSpot | null;
  readonly to: PlanSpot | null;
  /** The plan the points are counted in, and where the room stood then. */
  readonly basis: PlanSize;
  readonly place: RoomPlace | null;
}

/** One change of this user: of a room, or of a speaker in it. */
export type Change = Step | Placement;

export const isPlacement = (change: Change): change is Placement => 'speakerId' in change;

export const isSamePoint = (a: PlanSpot | null, b: PlanSpot | null): boolean =>
  a === b || (a !== null && b !== null && a.x === b.x && a.y === b.y);

/** Where a speaker's new point lies on the plan as it is now: a plan with another size keeps it where it was in the house. */
export function pointOnPlan({ to, basis, place }: Placement, plan: PlanSize, placeNow: RoomPlace | null): PlanSpot | null {
  if (!to || isSameSize(basis, plan)) return to;
  return keptInHouse(to, basis, plan, place, placeNow ?? place);
}

export const positionsOf = (plan: RoomPlan | undefined): ReadonlyMap<string, PlanSpot> =>
  new Map((plan?.positions ?? []).map(({ speakerId, x, y }) => [speakerId, { x, y }]));

export const isSameSize = (a: PlanSize, b: PlanSize): boolean => a.width === b.width && a.height === b.height;

export const placeAt = ({ x, z }: Spot): RoomPlace => ({ x: cm(x), z: cm(z) });
export const floorOf = (room: Pick<Room, 'floorId'>): string | null => room.floorId ?? null;

export const isSameSpot = (a: RoomPlace | null | undefined, b: RoomPlace | null | undefined): boolean =>
  a && b ? a.x === b.x && a.z === b.z : !a && !b;

export const isSamePlacing = (a: Placing, b: Placing): boolean => a.floorId === b.floorId && isSameSpot(a.place, b.place);

/** The rooms of some levels, without `exceptId`: where they are drawn and where they are stored. */
export function standsOn(levels: readonly HouseLevel[], rooms: readonly Room[], floorIds: readonly (string | null)[], exceptId: string): Stands {
  const stored = new Map(rooms.map((room) => [room.id, room.place ?? null]));
  return new Map(
    levels
      .filter(({ id }) => floorIds.includes(id))
      .flatMap((level) => level.rooms)
      .map((room) => [room.id, { stored: stored.get(room.id) ?? null, drawn: placeAt(room) }] as const)
      .filter(([id]) => id !== exceptId),
  );
}

/** Where a room beside the change is to be stored; null: it stands well, or someone else placed it meanwhile. */
function standOf(room: Room, { stands }: Step): RoomPlace | null {
  const stand = stands.get(room.id);
  const now = room.place ?? null;
  return stand && !isSameSpot(now, stand.drawn) && (now === null || isSameSpot(now, stand.stored)) ? stand.drawn : null;
}

/** The rooms of a floor that a step stores where they stand. */
export function standing(rooms: readonly Room[], step: Step, floorId: string | null): readonly PlaceChange[] {
  return rooms.flatMap((room) => {
    const place = room.id !== step.roomId && floorOf(room) === floorId ? standOf(room, step) : null;
    return place ? [{ roomId: room.id, place }] : [];
  });
}

/** The rooms as they are once these steps are stored. */
export function withSteps(rooms: readonly Room[], changes: readonly Change[]): readonly Room[] {
  return changes.filter((change): change is Step => !isPlacement(change)).reduce<readonly Room[]>(
    (all, step) =>
      all.map((room) => {
        if (room.id === step.roomId) return { ...room, floorId: step.to.floorId, place: step.to.place };
        const place = [step.from.floorId, step.to.floorId].includes(floorOf(room)) ? standOf(room, step) : null;
        return place ? { ...room, place } : room;
      }),
    rooms,
  );
}

/** The plans as they are once these changes are stored. A plan that has a step's size already stays as it is. */
export function withSizes(plans: ReadonlyMap<string, RoomPlan>, changes: readonly Change[]): ReadonlyMap<string, RoomPlan> {
  if (!changes.some((change) => isPlacement(change) || change.size)) return plans;
  const next = new Map(plans);
  for (const change of changes) {
    const { roomId } = change;
    const plan = next.get(roomId);
    if (isPlacement(change)) {
      const held = plan ?? { roomId, ...change.basis, positions: [] };
      const at = pointOnPlan(change, held, null);
      const others = held.positions.filter(({ speakerId }) => speakerId !== change.speakerId);
      next.set(roomId, { ...held, positions: at ? [...others, { speakerId: change.speakerId, ...at }] : others });
      continue;
    }
    const { from, to, size } = change;
    if (!size || (plan && isSameSize(plan, size.to))) continue;
    const positions = (plan?.positions ?? []).map((position) => ({ speakerId: position.speakerId, ...keptInHouse(position, plan!, size.to, from.place, to.place) }));
    next.set(roomId, { roomId, ...size.to, positions });
  }
  return next;
}

/** The room has a plan that was not read, or not yet: what is written now would overwrite a size nobody here has seen. */
export const isPlanUnread = (room: Pick<Room, 'id' | 'hasPlan'>, plans: ReadonlyMap<string, RoomPlan> | null) => room.hasPlan && !plans?.has(room.id);

/** Where a step starts: the room, its size and its speakers as the step before leaves them. */
export interface Start {
  readonly from: Placing;
  /** Null or missing: the step keeps the size it was made from. */
  readonly size?: PlanSize | undefined;
  readonly positions?: ReadonlyMap<string, PlanSpot> | undefined;
  /** The stored place then, see `Step.seen`. */
  readonly seen: RoomPlace | null | undefined;
}

/** Where a step leaves its room; the start of the step that follows it. */
export function leftBy({ from, to, size }: Step, before: Start): Start {
  if (!size) return { ...before, from: to, seen: to.place };
  const positions = new Map([...size.positions].map(([id, at]) => [id, keptInHouse(at, size.from, size.to, from.place, to.place)]));
  return { from: to, size: size.to, positions, seen: to.place };
}

/**
 * A step made from another start than it took for granted: an earlier one was refused, or someone else moved the room.
 * A side that it changed is changed from there by as much, within what a hand may size, and the wall across stays. A room
 * that was moved goes where it was dropped.
 */
export function rebased(next: Step, start: Start): Step {
  const { from, to, size } = next;
  const back = start.from;
  if (!from.place || !back.place) return next;
  if (!size) return { ...next, from: back, seen: start.seen };
  const old = start.size ?? size.from;
  const sized = (key: keyof PlanSize) => {
    const by = size.to[key] - size.from[key];
    const wanted = old[key] + by;
    const taken = by === 0 ? old[key] : Math.max(Math.min(SHORTEST_CM, old[key]), Math.min(Math.max(LONGEST_CM, old[key]), wanted));
    return { taken, over: taken - wanted };
  };
  const [width, height] = [sized('width'), sized('height')];
  // The middle goes half of what a side changes, towards the wall that was taken.
  const middle = (axis: 'x' | 'z', over: number) => {
    const shift = to.place![axis] - from.place![axis];
    return back.place![axis] + shift + Math.round((Math.sign(shift) * over) / 2);
  };
  const place = to.place && { x: middle('x', width.over), z: middle('z', height.over) };
  return {
    ...next,
    from: back,
    to: { floorId: back.floorId, place },
    seen: start.seen,
    size: { ...size, from: old, positions: start.positions ?? size.positions, to: { width: width.taken, height: height.taken } },
  };
}
