import { describe, expect, it } from 'vitest';
import { createAppIntl } from '../../i18n';
import { libraryFieldText, serverFieldText, splitPathEnd } from './libraryText';

const intl = createAppIntl('en');

describe('serverFieldText (the server codes of A6)', () => {
  // Verifies: FR-AUDIO-012, FR-AUDIO-015 (unavailable root), DR-AUDIO-002, NFR-APP-001
  it('maps unavailable on /rootPath to the unreadable text', () => {
    expect(serverFieldText(intl, '/rootPath', 'unavailable')).toBe(libraryFieldText(intl, 'unreadable'));
  });

  // Verifies: DR-AUDIO-002 (no credentials)
  it('maps credentials_not_allowed on both fields to the password text', () => {
    expect(serverFieldText(intl, '/rootPath', 'credentials_not_allowed')).toBe(libraryFieldText(intl, 'password'));
    expect(serverFieldText(intl, '/expectedMountSource', 'credentials_not_allowed')).toBe(
      libraryFieldText(intl, 'password'),
    );
  });

  // Verifies: NFR-APP-001 (the limits read as plain numbers)
  it('names the limits without a thousands separator', () => {
    expect(libraryFieldText(intl, 'pathTooLong')).toBe('Use at most 1024 characters.');
    expect(libraryFieldText(intl, 'nameTooLong')).toBe('Use at most 100 characters.');
  });
});

describe('splitPathEnd (the path line shortened in the middle, LB-2)', () => {
  // Verifies: NFR-APP-002 (the end of a long path stays readable)
  it('keeps the last folder whole, at most its last 24 characters', () => {
    expect(splitPathEnd('/srv/motif-library/Album')).toEqual({ start: '/srv/motif-library', end: '/Album' });
    expect(splitPathEnd('/music')).toEqual({ start: '/music', end: '' });
    const long = '/srv/' + 'x'.repeat(40);
    expect(splitPathEnd(long).end).toBe('x'.repeat(24));
    expect(splitPathEnd(long).start + splitPathEnd(long).end).toBe(long);
  });
});
