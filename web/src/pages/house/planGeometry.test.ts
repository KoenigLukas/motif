import { describe, expect, it } from 'vitest';
import { createAppIntl } from '../../i18n';
import { clampToPlan, exceedsDragThreshold } from './planGeometry';
import { formatMetres, parsePositionMetres, parseSizeMetres } from './planUnits';

describe('planGeometry', () => {
  // Verifies: FR-SPKR-009 (RP-14: a click or tap never saves by itself)
  it('RP-14 counts a press as a drag only after the pointer moved more than 5 px', () => {
    const from = { x: 100, y: 100 };
    expect(exceedsDragThreshold(from, { x: 103, y: 102 })).toBe(false);
    expect(exceedsDragThreshold(from, { x: 105, y: 100 })).toBe(false);
    expect(exceedsDragThreshold(from, { x: 100, y: 106 })).toBe(true);
    expect(exceedsDragThreshold(from, { x: 104, y: 104 })).toBe(true);
  });

  // Verifies: FR-ROOM-010, FR-SPKR-009 (D-206: metres on screen, whole centimetres inside the plan)
  it('formats metres, parses sizes and positions, and keeps a point inside the plan', () => {
    expect(formatMetres(createAppIntl('en'), 435)).toBe('4.35');
    expect(formatMetres(createAppIntl('de'), 450)).toBe('4,5');
    expect(parseSizeMetres('4,5')).toEqual({ ok: true, cm: 450 });
    expect(parseSizeMetres('3.255')).toEqual({ ok: true, cm: 326 });
    expect(parseSizeMetres(' ')).toEqual({ ok: false, problem: 'empty' });
    expect(parseSizeMetres('4 m')).toEqual({ ok: false, problem: 'not_a_number' });
    expect(parseSizeMetres('0.004')).toEqual({ ok: false, problem: 'out_of_range' });
    expect(parseSizeMetres('100.01')).toEqual({ ok: false, problem: 'out_of_range' });
    // A negative number is out of range, not "not a number".
    expect(parseSizeMetres('-2')).toEqual({ ok: false, problem: 'out_of_range' });
    expect(parsePositionMetres('0', 600)).toEqual({ ok: true, cm: 0 });
    expect(parsePositionMetres('1,255', 600)).toEqual({ ok: true, cm: 126 });
    expect(parsePositionMetres('6.01', 600)).toEqual({ ok: false, problem: 'out_of_range' });
    expect(clampToPlan({ x: 12.4, y: -3 }, { width: 600, height: 400 })).toEqual({ x: 12, y: 0 });
  });
});
