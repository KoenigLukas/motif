import type { LibraryEntry } from '../../api';

/** The rows of an entry's own group: folders and files are reordered only within their group (LF-12). */
export function groupRange(entries: readonly LibraryEntry[], index: number): { start: number; end: number } {
  const type = entries[index]?.type;
  let start = index;
  while (start > 0 && entries[start - 1]?.type === type) {
    start -= 1;
  }
  let end = index + 1;
  while (end < entries.length && entries[end]?.type === type) {
    end += 1;
  }
  return { start, end };
}

/** The entries with the one at `from` moved to final index `to`. */
export function moveEntry<T>(entries: readonly T[], from: number, to: number): T[] {
  const next = [...entries];
  const [moved] = next.splice(from, 1);
  if (moved !== undefined) {
    next.splice(to, 0, moved);
  }
  return next;
}

/** True when both entries are in the folder and in the same group (folders or files). Looked up by ID, never by index. */
export function sameGroup(entries: readonly LibraryEntry[], movedId: string, targetId: string): boolean {
  const moved = entries.find((entry) => entry.itemId === movedId);
  const target = entries.find((entry) => entry.itemId === targetId);
  return moved !== undefined && target !== undefined && moved.type === target.type;
}

/** The folder with one entry a place further up or down in its own group; null at the end of the group. */
export function stepEntry(entries: readonly LibraryEntry[], itemId: string, direction: 'up' | 'down'): LibraryEntry[] | null {
  const from = entries.findIndex((entry) => entry.itemId === itemId);
  const to = direction === 'up' ? from - 1 : from + 1;
  return from >= 0 && entries[from]?.type === entries[to]?.type ? moveEntry(entries, from, to) : null;
}

/**
 * The folder in the order a drop asks for: `movedId` placed before or after `targetId`. Both are
 * found by ID in the entries as they are now, so a re-read during a drag cannot misplace the drop.
 * Null when either is gone, they are in different groups, or nothing would move.
 */
export function dropOrder(
  entries: readonly LibraryEntry[],
  movedId: string,
  targetId: string,
  position: 'before' | 'after',
): LibraryEntry[] | null {
  const from = entries.findIndex((entry) => entry.itemId === movedId);
  const at = entries.findIndex((entry) => entry.itemId === targetId);
  if (from < 0 || at < 0 || from === at || !sameGroup(entries, movedId, targetId)) {
    return null;
  }
  const slot = position === 'before' ? at : at + 1;
  const to = from < slot ? slot - 1 : slot;
  return to === from ? null : moveEntry(entries, from, to);
}
