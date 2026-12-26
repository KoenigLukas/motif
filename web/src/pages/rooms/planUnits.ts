/**
 * Units of the room plan (CD4 RP-3, RP-5, RP-8; D-105): the contract counts whole centimetres,
 * the screen speaks metres with at most 2 decimals.
 */
import type { IntlShape } from 'react-intl';
import type { RoomPlan } from '../../api';

/** The largest side or coordinate the contract allows, in centimetres (100 m). */
export const PLAN_MAX_CM = 10_000;
/** The smallest side the contract allows, in centimetres (0.01 m). */
export const PLAN_MIN_CM = 1;

/**
 * "6" for 600 cm, "4.35" for 435 cm, "0.5" for 50 cm (German "4,35"): whole metres without
 * decimals, else up to 2, with the locale's decimal mark.
 */
export function formatMetres(intl: IntlShape, cm: number): string {
  return intl.formatNumber(cm / 100, {
    minimumFractionDigits: 0,
    maximumFractionDigits: 2,
    useGrouping: false,
  });
}

/** "6 m wide, 4 m deep" (RP-3 size line). */
export function sizeText(intl: IntlShape, width: number, height: number): string {
  return intl.formatMessage(
    { id: 'rooms.plan.sizeText' },
    { width: formatMetres(intl, width), height: formatMetres(intl, height) },
  );
}

/** "6 m wide and 4 m deep" (RP-16 help, E5). */
export function sizeSentence(intl: IntlShape, width: number, height: number): string {
  return intl.formatMessage(
    { id: 'rooms.plan.sizeSentence' },
    { width: formatMetres(intl, width), height: formatMetres(intl, height) },
  );
}

/** "1.2 m from the left, 2.5 m from the bottom" (RP-5). The origin is the bottom-left corner (D-206). */
export function positionText(intl: IntlShape, x: number, y: number): string {
  return intl.formatMessage(
    { id: 'rooms.plan.positionText' },
    { x: formatMetres(intl, x), y: formatMetres(intl, y) },
  );
}

/** "Left 1.2 m, bottom 2.5 m": the same place in fewer words, for the eye (the sentence above is for screen readers). */
export function positionShort(intl: IntlShape, x: number, y: number): string {
  return intl.formatMessage(
    { id: 'rooms.plan.positionShort' },
    { x: formatMetres(intl, x), y: formatMetres(intl, y) },
  );
}

export type MetresParse =
  | { readonly ok: true; readonly cm: number }
  | { readonly ok: false; readonly problem: 'empty' | 'not_a_number' | 'out_of_range' };

/**
 * A size field (RP-8): a comma is a decimal mark, extra decimals are rounded to whole centimetres,
 * and the rounded value must lie in 0.01 m to 100 m.
 */
export function parseSizeMetres(text: string): MetresParse {
  return parseMetres(text, PLAN_MIN_CM, PLAN_MAX_CM);
}

/**
 * A position field of "Enter position" (RP-16): as a size field, but from 0 m to the plan's width
 * or depth (`maxCm`).
 */
export function parsePositionMetres(text: string, maxCm: number): MetresParse {
  return parseMetres(text, 0, maxCm);
}

function parseMetres(text: string, minCm: number, maxCm: number): MetresParse {
  const trimmed = text.trim().replace(',', '.');
  if (trimmed === '') {
    return { ok: false, problem: 'empty' };
  }
  // A sign is a number too: "-2" is out of range, not "not a number" (C4.16 review D-3).
  if (!/^[+-]?(\d+(\.\d*)?|\.\d+)$/.test(trimmed)) {
    return { ok: false, problem: 'not_a_number' };
  }
  // toFixed first, so 3.255 m is 325.5 cm before rounding, not 325.49999...
  const cm = Math.round(Number((Number(trimmed) * 100).toFixed(6)));
  if (!Number.isFinite(cm) || cm < minCm || cm > maxCm) {
    return { ok: false, problem: 'out_of_range' };
  }
  return { ok: true, cm };
}

/** A name shortened with an ellipsis after 16 characters, for labels inside the drawing only (RP-3). */
export function shortName(name: string): string {
  const chars = Array.from(name);
  return chars.length > 16 ? `${chars.slice(0, 16).join('')}…` : name;
}

/** "2 speakers" / "1 speaker". */
export function speakerCount(intl: IntlShape, count: number): string {
  return intl.formatMessage({ id: 'rooms.plan.speakerCount' }, { count });
}

/** "Deck, Grill" (RP-9 lists the names with commas). */
export function nameList(intl: IntlShape, names: readonly string[]): string {
  return intl.formatList(names, { type: 'unit', style: 'long' });
}

/** The accessible name of the drawing (RP-3). */
export function planDescription(
  intl: IntlShape,
  roomName: string,
  plan: Pick<RoomPlan, 'width' | 'height'>,
  placedCount: number,
  memberCount: number,
): string {
  return intl.formatMessage(
    { id: 'rooms.plan.description' },
    {
      name: roomName,
      width: formatMetres(intl, plan.width),
      height: formatMetres(intl, plan.height),
      placed: placedCount,
      total: memberCount,
    },
  );
}
