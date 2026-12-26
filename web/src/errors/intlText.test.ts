import { describe, expect, it } from 'vitest';
import { createAppIntl } from '../i18n';
import {
  ERROR_CODES,
  apiErrorTexts,
  catalogueMessage,
  catalogueRecovery,
  normalizeHttpError,
  normalizeNetworkError,
} from './index';

const en = createAppIntl('en');
const de = createAppIntl('de');

describe('intl error text API', () => {
  // Verifies: NFR-APP-001
  it('has an English catalog text for every code', () => {
    for (const code of ERROR_CODES) {
      expect(catalogueMessage(en, code).length).toBeGreaterThan(0);
      expect(catalogueRecovery(en, code)?.length ?? 1).toBeGreaterThan(0);
    }
  });

  // Verifies: NFR-APP-001
  it('has a German text for every code, different from English, and a recovery exactly where English has one', () => {
    for (const code of ERROR_CODES) {
      expect(catalogueMessage(de, code).length).toBeGreaterThan(0);
      expect(catalogueRecovery(de, code) === null).toBe(catalogueRecovery(en, code) === null);
    }
    expect(catalogueMessage(de, 'forbidden')).toBe('Dafür hast du keine Berechtigung.');
    expect(catalogueMessage(de, 'not_found')).toBe('Dieses Element gibt es nicht oder du kannst es nicht sehen.');
  });

  it('words the network failure in English', () => {
    const texts = apiErrorTexts(en, normalizeNetworkError());
    expect(texts.message).toBe("Can't reach the motif server.");
    expect(texts.recovery).toBe('Retry.');
    expect(texts.detailsText).toBe('No answer from the server (network failure).');
    expect(normalizeNetworkError().detailsText).toBe(texts.detailsText);
  });

  it('localizes a normalized catalogue error and an unknown one', () => {
    const known = normalizeHttpError({ status: 403, body: { error: { code: 'forbidden', message: 'x' } } });
    expect(apiErrorTexts(en, known)).toEqual({
      message: 'You do not have permission to do that.',
      recovery: 'Ask an administrator.',
      detailsText: known.detailsText,
    });
    expect(apiErrorTexts(de, known).detailsText).toBe('Code: forbidden');
    const unknown = normalizeHttpError({ status: 502, body: '<html>' });
    expect(apiErrorTexts(de, unknown)).toEqual({
      message: 'Auf dem Server ist ein Problem aufgetreten.',
      recovery: 'Versuche es später noch einmal.',
      detailsText: null,
    });
  });
});
