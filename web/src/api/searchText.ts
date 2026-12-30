/**
 * A text as the searches of the lists compare it: without upper case, and with a letter such as "ü" always as one
 * character. A Mac may write it into file names as "u" and two dots, which looks the same (BUG-160).
 */
export const searchText = (text: string): string => text.normalize('NFC').toLowerCase();
