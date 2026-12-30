import type { IntlShape } from 'react-intl';
import { expect, it } from 'vitest';
import { nameCheck } from './libraryFilesText';

// Verifies: FR-AUDIO-019 (ADR 0180: at most 255 bytes a name, 960 bytes the path)
it('counts the bytes of the name and of the whole path', () => {
  const intl = { formatMessage: ({ id }: { id: string }) => id } as IntlShape;
  const path = ['ä'.repeat(120), 'b'.repeat(240), 'c'.repeat(240)]; // 723 bytes with the slashes
  expect(nameCheck(intl, 'x'.repeat(255))).toBeNull();
  expect(nameCheck(intl, 'x'.repeat(256))).toBe('libraries.files.nameTooLong');
  expect(nameCheck(intl, 'x'.repeat(237), path)).toBeNull();
  expect(nameCheck(intl, 'x'.repeat(238), path)).toBe('libraries.files.nameTooLong');
});
