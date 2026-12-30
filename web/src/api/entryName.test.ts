import { describe, expect, it } from 'vitest';
import { entryNameFieldProblem as mockEntryNameProblem } from '../mock/libraryFiles';
import { entryNameProblem } from './entryName';
import { codePointLength } from './textLength';
import { uploadNameProblem } from './uploadQueue';

// Verifies: BUG-024 (A-16, the server's library.ValidateName)
describe('entryNameProblem', () => {
  it('accepts an ordinary name and a name of emoji at the byte limit', () => {
    expect(entryNameProblem('Song.flac')).toBeNull();
    expect(entryNameProblem(`${'\u{1F3B5}'.repeat(63)}abc`)).toBeNull(); // 4 bytes each, 255 bytes
  });

  it('refuses an empty name, separators, a leading dot and too many bytes', () => {
    expect(entryNameProblem('')).toBe('empty');
    expect(entryNameProblem('a/b')).toBe('characters');
    expect(entryNameProblem('a\\b')).toBe('characters');
    expect(entryNameProblem('.hidden')).toBe('characters');
    expect(entryNameProblem('\u{1F3B5}'.repeat(64))).toBe('tooLong');
  });

  it.each(['a\u0000b', 'a\u001fb', 'a\u007fb', 'a\u0080b', 'a\u0085b', 'a\u009fb'])(
    'refuses the control character in %j (C0, DEL and C1 as the server does)',
    (name) => {
      expect(entryNameProblem(name)).toBe('characters');
      expect(uploadNameProblem(name)).toBe('characters');
      expect(mockEntryNameProblem(name)).toBe('invalid_format');
    },
  );

  it('accepts U+00A0, the first character after the C1 range', () => {
    expect(entryNameProblem('a b')).toBeNull();
  });
});

// Verifies: BUG-024 (L-01)
describe('codePointLength', () => {
  it('counts an emoji as one', () => {
    expect(codePointLength('\u{1F3B5}\u{1F3B5}')).toBe(2);
    expect('\u{1F3B5}\u{1F3B5}'.length).toBe(4);
  });
});
