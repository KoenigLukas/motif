/**
 * Geometry of a room's plan (D-206): plan centimetres with the origin at the bottom-left corner, `x` to the
 * right and `y` upwards. Pure functions.
 */
export interface PlanPoint {
  readonly x: number;
  readonly y: number;
}

export interface PlanSize {
  readonly width: number;
  readonly height: number;
}

/** Pointer movement in CSS pixels beyond which a press is a drag, not a tap. */
export const DRAG_THRESHOLD_PX = 5;

/** Whether the pointer moved more than the drag threshold from where it went down (client pixels). */
export function exceedsDragThreshold(from: PlanPoint, to: PlanPoint, threshold = DRAG_THRESHOLD_PX): boolean {
  return Math.hypot(to.x - from.x, to.y - from.y) > threshold;
}

/** A point rounded to whole centimetres and kept inside the plan (0 to width, 0 to depth). */
export function clampToPlan(point: PlanPoint, plan: PlanSize): PlanPoint {
  return {
    x: Math.min(plan.width, Math.max(0, Math.round(point.x))),
    y: Math.min(plan.height, Math.max(0, Math.round(point.y))),
  };
}

/** Whether a point lies inside the plan (the edges included). */
export function isInside(point: PlanPoint, plan: PlanSize): boolean {
  return point.x >= 0 && point.y >= 0 && point.x <= plan.width && point.y <= plan.height;
}
