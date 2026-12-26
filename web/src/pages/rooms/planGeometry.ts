/**
 * Geometry of placing mode (CD4 RP-12 to RP-14, Q11; D-206): plan centimetres with the origin at the
 * bottom-left corner, `x` to the right and `y` upwards. The SVG drawing counts `y` downwards, so it
 * draws a plan point at `drawnY` and the pointer conversion flips back. Pure functions, so the
 * pointer conversion and the keyboard model have their own unit tests without a browser.
 */
import type { IntlShape } from 'react-intl';

export interface PlanPoint {
  readonly x: number;
  readonly y: number;
}

export interface PlanSize {
  readonly width: number;
  readonly height: number;
}

/** The six numbers of an affine matrix, as `DOMMatrix` (and `SVGMatrix`) expose them. */
export interface AffineMatrix {
  readonly a: number;
  readonly b: number;
  readonly c: number;
  readonly d: number;
  readonly e: number;
  readonly f: number;
}

/** Keyboard step in centimetres (RP-13): 10 cm, and 1 m with Shift. */
export const STEP_CM = 10;
export const LARGE_STEP_CM = 100;

/** Pointer movement in CSS pixels beyond which a press on the preview is a drag, not a tap (RP-14). */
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

/** The start of an unplaced speaker's preview: the centre of the plan (RP-12). */
export function planCentre(plan: PlanSize): PlanPoint {
  return clampToPlan({ x: plan.width / 2, y: plan.height / 2 }, plan);
}

/**
 * The SVG `y` of a plan `y` (D-206): the plan counts upwards from the bottom edge, the drawing
 * downwards from the top edge. The same flip turns a drawing `y` back into a plan `y`.
 */
export function drawnY(y: number, plan: Pick<PlanSize, 'height'>): number {
  return plan.height - y;
}

/**
 * A pointer position in client pixels to plan centimetres (RP-14), through the inverse of the
 * SVG's screen matrix (`svg.getScreenCTM().inverse()`) and the flip of `drawnY`, rounded and
 * clamped inside the plan.
 */
export function clientToPlan(client: PlanPoint, inverse: AffineMatrix, plan: PlanSize): PlanPoint {
  const { a, b, c, d, e, f } = inverse;
  return clampToPlan(
    { x: a * client.x + c * client.y + e, y: drawnY(b * client.x + d * client.y + f, plan) },
    plan,
  );
}

export type PlanEdge = 'left' | 'right' | 'top' | 'bottom';

export interface KeyStep {
  readonly point: PlanPoint;
  /** The edge the preview stopped at, when the key pushed it against one (RP-13). */
  readonly edge: PlanEdge | null;
}

/**
 * The keyboard model of the preview marker (RP-13, components.md Q-D): arrow keys move by 10 cm,
 * Shift and arrow keys by 1 m, Home and End to the left and right edge, Page Up and Page Down to
 * the top and bottom edge. Up is towards the top edge, so it increases `y` (D-206). Returns null
 * for any other key.
 */
export function stepByKey(point: PlanPoint, key: string, shift: boolean, plan: PlanSize): KeyStep | null {
  const step = shift ? LARGE_STEP_CM : STEP_CM;
  let next: PlanPoint;
  let edge: PlanEdge;
  switch (key) {
    case 'ArrowLeft':
      next = { x: point.x - step, y: point.y };
      edge = 'left';
      break;
    case 'ArrowRight':
      next = { x: point.x + step, y: point.y };
      edge = 'right';
      break;
    case 'ArrowUp':
      next = { x: point.x, y: point.y + step };
      edge = 'top';
      break;
    case 'ArrowDown':
      next = { x: point.x, y: point.y - step };
      edge = 'bottom';
      break;
    case 'Home':
      next = { x: 0, y: point.y };
      edge = 'left';
      break;
    case 'End':
      next = { x: plan.width, y: point.y };
      edge = 'right';
      break;
    case 'PageUp':
      next = { x: point.x, y: plan.height };
      edge = 'top';
      break;
    case 'PageDown':
      next = { x: point.x, y: 0 };
      edge = 'bottom';
      break;
    default:
      return null;
  }
  const clamped = clampToPlan(next, plan);
  const atEdge =
    (edge === 'left' && clamped.x === 0) ||
    (edge === 'right' && clamped.x === plan.width) ||
    (edge === 'top' && clamped.y === plan.height) ||
    (edge === 'bottom' && clamped.y === 0);
  return { point: clamped, edge: atEdge ? edge : null };
}

/** "At the right edge." (RP-13). */
export function edgeText(intl: IntlShape, edge: PlanEdge): string {
  return intl.formatMessage({ id: `rooms.plan.edge.${edge}` as const });
}

/** Whether a point lies inside the plan (the edges included). */
export function isInside(point: PlanPoint, plan: PlanSize): boolean {
  return point.x >= 0 && point.y >= 0 && point.x <= plan.width && point.y <= plan.height;
}
