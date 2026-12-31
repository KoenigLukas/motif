/** Room plans and speaker positions of the mock (FR-ROOM-010, FR-SPKR-009, D-105): centimetres, whole numbers. */

export interface MockPosition {
  x: number;
  y: number;
}

export interface MockRoomPlan {
  width: number;
  height: number;
  /** Placed speakers by speaker ID; a speaker appears at most once, and only on its own room's plan. */
  positions: Map<string, MockPosition>;
}

/** A plan a scenario seeds. */
export interface MockRoomPlanSeed {
  readonly roomId: string;
  readonly width: number;
  readonly height: number;
  readonly positions?: readonly { readonly speakerId: string; readonly x: number; readonly y: number }[];
}

export function planFromSeed(seed: MockRoomPlanSeed): MockRoomPlan {
  return {
    width: seed.width,
    height: seed.height,
    positions: new Map((seed.positions ?? []).map((p) => [p.speakerId, { x: p.x, y: p.y }])),
  };
}

/** The contract's upper bound of every plan side and coordinate. */
export const PLAN_LIMIT = 10_000;

/** The middle of a room in the house, in centimetres (RoomPlace). */
export interface MockPlace {
  readonly x: number;
  readonly z: number;
}

const HOUSE_MIDDLE: MockPlace = { x: 0, z: 0 };

/**
 * A position after `setRoomPlaces` gave its room another size, as the server works it out: the speaker stays where it
 * stands in the house, and one that would stand outside goes to the nearest wall. A room without a place before or
 * after keeps the distance to its middle.
 */
export function positionInNewSize(
  { x, y }: MockPosition,
  old: { readonly width: number; readonly height: number },
  size: { readonly width: number; readonly height: number },
  before: MockPlace | null,
  after: MockPlace | null,
): MockPosition {
  const [from, to] = before && after ? [before, after] : [HOUSE_MIDDLE, HOUSE_MIDDLE];
  // Twice the left and the front edge, which may lie on half a centimetre.
  const left = (at: MockPlace, width: number) => 2 * at.x - width;
  const front = (at: MockPlace, height: number) => 2 * at.z + height;
  const houseX = Math.floor((left(from, old.width) + 2 * x) / 2);
  const houseZ = Math.ceil((front(from, old.height) - 2 * y) / 2);
  const inside = (value: number, side: number) => Math.min(side, Math.max(0, value));
  return {
    x: inside(Math.ceil((2 * houseX - left(to, size.width)) / 2), size.width),
    y: inside(Math.ceil((front(to, size.height) - 2 * houseZ) / 2), size.height),
  };
}
