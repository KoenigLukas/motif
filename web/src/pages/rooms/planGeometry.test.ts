import { describe, expect, it } from 'vitest';
import { clampToPlan, clientToPlan, drawnY, exceedsDragThreshold, edgeText, planCentre, stepByKey } from './planGeometry';
import { createAppIntl } from '../../i18n';
import { parsePositionMetres } from './planUnits';

const PLAN = { width: 600, height: 400 };

describe('planGeometry', () => {
  // Verifies: FR-SPKR-009 (RP-14: a click or tap never saves by itself)
  it('RP-14 counts a press as a drag only after the pointer moved more than 5 px', () => {
    const from = { x: 100, y: 100 };
    expect(exceedsDragThreshold(from, { x: 103, y: 102 })).toBe(false);
    expect(exceedsDragThreshold(from, { x: 105, y: 100 })).toBe(false);
    expect(exceedsDragThreshold(from, { x: 100, y: 106 })).toBe(true);
    expect(exceedsDragThreshold(from, { x: 104, y: 104 })).toBe(true);
  });

  // Verifies: FR-ROOM-010 (D-206: the origin is the bottom-left corner, y upwards)
  it('RP-14 converts client pixels to whole plan centimetres through the inverse screen matrix, y flipped, clamped inside', () => {
    // A drawing scaled by 2 cm per pixel and shifted by 30 cm (the margin): x = 2 * clientX - 30.
    const inverse = { a: 2, b: 0, c: 0, d: 2, e: -30, f: -30 };
    // The drawing's y 250 is 150 cm above the bottom edge of a 4 m deep plan.
    expect(clientToPlan({ x: 75, y: 140.2 }, inverse, PLAN)).toEqual({ x: 120, y: 150 });
    // The top-left of the screen is the plan's top-left corner, (0, 400); the bottom-right is (600, 0).
    expect(clientToPlan({ x: 0, y: 0 }, inverse, PLAN)).toEqual({ x: 0, y: 400 });
    expect(clientToPlan({ x: 1000, y: 1000 }, inverse, PLAN)).toEqual({ x: 600, y: 0 });
    expect(drawnY(0, PLAN)).toBe(400);
    expect(drawnY(400, PLAN)).toBe(0);
    expect(clampToPlan({ x: 12.4, y: -3 }, PLAN)).toEqual({ x: 12, y: 0 });
    expect(planCentre({ width: 451, height: 351 })).toEqual({ x: 226, y: 176 });
  });

  // Verifies: NFR-APP-002 (Keyboard only)
  it('RP-13 moves by 10 cm, by 1 m with Shift, to the edges with Home, End, Page Up and Page Down', () => {
    const at = { x: 300, y: 200 };
    expect(stepByKey(at, 'ArrowRight', false, PLAN)).toEqual({ point: { x: 310, y: 200 }, edge: null });
    expect(stepByKey(at, 'ArrowLeft', true, PLAN)).toEqual({ point: { x: 200, y: 200 }, edge: null });
    // Up moves towards the top edge, so it increases y (D-206).
    expect(stepByKey(at, 'ArrowUp', false, PLAN)).toEqual({ point: { x: 300, y: 210 }, edge: null });
    expect(stepByKey(at, 'ArrowDown', true, PLAN)).toEqual({ point: { x: 300, y: 100 }, edge: null });
    expect(stepByKey(at, 'Home', false, PLAN)).toEqual({ point: { x: 0, y: 200 }, edge: 'left' });
    expect(stepByKey(at, 'End', false, PLAN)).toEqual({ point: { x: 600, y: 200 }, edge: 'right' });
    expect(stepByKey(at, 'PageUp', false, PLAN)).toEqual({ point: { x: 300, y: 400 }, edge: 'top' });
    expect(stepByKey(at, 'PageDown', false, PLAN)).toEqual({ point: { x: 300, y: 0 }, edge: 'bottom' });
    expect(stepByKey({ x: 300, y: 395 }, 'ArrowUp', false, PLAN)).toEqual({ point: { x: 300, y: 400 }, edge: 'top' });
    // The preview stops at the edge.
    expect(stepByKey({ x: 595, y: 200 }, 'ArrowRight', false, PLAN)).toEqual({
      point: { x: 600, y: 200 },
      edge: 'right',
    });
    expect(stepByKey(at, 'a', false, PLAN)).toBeNull();
    expect(edgeText(createAppIntl('en'), 'right')).toBe('At the right edge.');
    expect(edgeText(createAppIntl('de'), 'right')).toBe('Am rechten Rand.');
  });

  it('RP-16 parses a position in metres from 0 to the plan side into whole centimetres', () => {
    expect(parsePositionMetres('0', 600)).toEqual({ ok: true, cm: 0 });
    expect(parsePositionMetres('1,255', 600)).toEqual({ ok: true, cm: 126 });
    expect(parsePositionMetres('6', 600)).toEqual({ ok: true, cm: 600 });
    expect(parsePositionMetres('6.01', 600)).toEqual({ ok: false, problem: 'out_of_range' });
    expect(parsePositionMetres('', 600)).toEqual({ ok: false, problem: 'empty' });
    expect(parsePositionMetres('two', 600)).toEqual({ ok: false, problem: 'not_a_number' });
  });
});
