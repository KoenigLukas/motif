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
