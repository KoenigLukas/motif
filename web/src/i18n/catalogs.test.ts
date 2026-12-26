import { describe, expect, it } from 'vitest';
import { deAreas, de } from './catalogs/de';
import { en, enAreas } from './catalogs/en';
import { createAppIntl } from './intl';

describe('message catalogs', () => {
  // Verifies: NFR-APP-001
  it('has identical key sets in English and German, area by area', () => {
    expect(Object.keys(deAreas).sort()).toEqual(Object.keys(enAreas).sort());
    for (const area of Object.keys(enAreas) as (keyof typeof enAreas)[]) {
      expect(Object.keys(deAreas[area]).sort(), area).toEqual(Object.keys(enAreas[area]).sort());
    }
    expect(Object.keys(de).sort()).toEqual(Object.keys(en).sort());
  });

  // Verifies: NFR-APP-001
  it('prefixes every key with its area and has no key in two areas', () => {
    let total = 0;
    for (const [area, messages] of Object.entries(enAreas)) {
      for (const key of Object.keys(messages)) {
        expect(key.startsWith(`${area}.`), key).toBe(true);
      }
      total += Object.keys(messages).length;
    }
    expect(Object.keys(en)).toHaveLength(total);
  });

  // Verifies: NFR-APP-001
  it('has no empty message in either language', () => {
    for (const [key, value] of [...Object.entries(en), ...Object.entries(de)]) {
      expect(value.trim(), key).not.toBe('');
    }
  });

  // Verifies: NFR-APP-001
  it('formats outside React through createAppIntl in either language', () => {
    expect(createAppIntl('en').formatMessage({ id: 'errors.unknownRoute.heading' })).toBe(
      'Page not found',
    );
    expect(createAppIntl('de').formatMessage({ id: 'errors.unknownRoute.heading' })).toBe(
      'Seite nicht gefunden',
    );
    // Numbers, dates and lists follow the same locale.
    const intl = createAppIntl('de');
    expect(intl.formatNumber(1234.5)).toBe('1.234,5');
  });
});
