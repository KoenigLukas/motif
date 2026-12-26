import { describe, expect, it } from 'vitest';
import { createAppIntl } from '../i18n';
import { catalogueMessage, catalogueRecovery, ERROR_DISPLAY_CLASS } from './index';

const en = createAppIntl('en');
const de = createAppIntl('de');

describe('error texts of the upload codes', () => {
  // Verifies: FR-AUDIO-018
  it('classifies the codes upload can answer', () => {
    expect(ERROR_DISPLAY_CLASS.library_read_only).toBe('conflict');
    expect(ERROR_DISPLAY_CLASS.library_unavailable).toBe('conflict');
    expect(ERROR_DISPLAY_CLASS.storage_full).toBe('rate_or_size');
    expect(ERROR_DISPLAY_CLASS.body_too_large).toBe('rate_or_size');
    expect(ERROR_DISPLAY_CLASS.rate_limited).toBe('rate_or_size');
    expect(ERROR_DISPLAY_CLASS.name_taken).toBe('validation');
    expect(ERROR_DISPLAY_CLASS.item_unsupported).toBe('validation');
  });

  // Verifies: FR-AUDIO-018, NFR-APP-001
  it('words library_read_only and storage_full as the design says, in English and German', () => {
    expect(catalogueMessage(en, 'library_read_only')).toBe("This library is read-only. motif can't add or remove files here.");
    expect(catalogueMessage(en, 'storage_full')).toBe('The server has no space left for this file.');
    expect(catalogueRecovery(en, 'storage_full')).toBe('Ask an administrator to free space.');
    expect(catalogueMessage(de, 'library_read_only')).toContain('schreibgeschützt');
    expect(catalogueMessage(de, 'storage_full')).toContain('kein Platz');
  });
});
