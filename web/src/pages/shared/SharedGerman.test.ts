import { describe, expect, it } from 'vitest';
import { normalizeHttpError } from '../../errors';
import { createAppIntl } from '../../i18n';
import { errorTextFor } from './errorText';
import { formatIsoDate } from './format';
import { memberFailureText, playingReason } from './membersText';

const de = createAppIntl('de');
const en = createAppIntl('en');

function nodeError() {
  return normalizeHttpError({
    status: 502,
    body: { error: { code: 'node_refused', message: 'x', details: { speakerIds: ['k', 'd'] } } },
  });
}

describe('the shared page helpers in German', () => {
  // Verifies: NFR-APP-001 (D-165), FR-APP-004
  it('names the speakers of a node error in German and in English', () => {
    const speakers = [
      { id: 'k', name: 'Küche' },
      { id: 'd', name: 'Deck' },
    ];
    expect(errorTextFor(de, nodeError(), speakers)).toBe(
      'Küche und Deck haben die Anfrage abgelehnt. Versuche es noch einmal oder prüfe den Lautsprecher.',
    );
    expect(errorTextFor(en, nodeError(), speakers)).toBe(
      'Küche and Deck refused the request. Try again or check the speaker.',
    );
  });

  it('gives member failures and dates in German', () => {
    expect(playingReason(de, 'Terrasse')).toBe(
      'Die Lautsprecher lassen sich nicht ändern, solange in Terrasse etwas läuft.',
    );
    const refused = normalizeHttpError({ status: 409, body: { error: { code: 'target_playing', message: 'x' } } });
    expect(memberFailureText(de, refused, 'Terrasse').body).toBe('Beende zuerst die Wiedergabe.');
    expect(formatIsoDate(de, '2026-03-05T10:00:00Z')).toMatch(/05\.03\.2026/);
    expect(formatIsoDate(en, '2026-03-05T10:00:00Z')).toBe('Mar 5, 2026');
  });
});
