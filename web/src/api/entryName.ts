/** The most bytes of a library path (the folders above and the entry name, joined by `/`). */
export const MAX_ENTRY_PATH_BYTES = 960;

/** The most bytes of one name, as Linux takes it. */
const MAX_ENTRY_NAME_BYTES = 255;

/** The UTF-8 bytes of a path: the names joined by `/`. */
export function pathBytes(segments: readonly string[]): number {
  return new TextEncoder().encode(segments.join('/')).length;
}

/** What is wrong with an entry name: empty, a character the server refuses, or too many bytes. */
export type EntryNameProblem = 'empty' | 'characters' | 'tooLong';

/** True for a control character as the server's `unicode.IsControl`: C0 (U+0000 to U+001F), U+007F and C1 (U+0080 to U+009F). */
export function isControlCodePoint(code: number): boolean {
  return code < 0x20 || (code >= 0x7f && code <= 0x9f);
}

/**
 * The entry-name rule of the server (`library.ValidateName`, ADR 0063): one path segment, not empty,
 * no `/` or `\`, no control character (C0, DEL, C1), no leading dot, at most 255 bytes of UTF-8.
 * Returns the first problem, or null when the name is fine.
 */
export function entryNameProblem(name: string): EntryNameProblem | null {
  if (name.length === 0) {
    return 'empty';
  }
  if (name.startsWith('.') || /[/\\]/.test(name)) {
    return 'characters';
  }
  for (const char of name) {
    if (isControlCodePoint(char.codePointAt(0) ?? 0)) {
      return 'characters';
    }
  }
  return new TextEncoder().encode(name).length <= MAX_ENTRY_NAME_BYTES ? null : 'tooLong';
}

/**
 * The name shown for a file (FR-APP-016, D-228): its title tag, otherwise its full file name, with
 * no placeholder. Delete and upload-conflict dialogs keep the file name and do not use it.
 */
export function shownTitle(title: string | null | undefined, fileName: string): string {
  return title ? title : fileName;
}
