import type { PaneChoice, PaneInitialFolder } from '../libraries';
import type { LibrarySort } from '../../api';
import { LIBRARY_SORTS } from '../../components';
import type { PlayTarget } from './playText';

// The last successfully started source per user and playback target (ADR 0090, FR-PLAY-009).
// IDs and display names only, never a credential (FR-APP-005). Storage that is missing, full
// or broken reads as empty and never throws.

export const PLAY_MEMORY_KEY = 'motif.play.last.v1';
export const PLAY_MEMORY_VERSION = 1;
export const PLAY_MEMORY_MAX_ENTRIES = 50;

export type PlayMemoryTarget = Pick<PlayTarget, 'kind' | 'id'>;

/** A choice of the play sheet's Files source: a file, a folder or a whole library. */
export type PlayChoice = PaneChoice;

interface PlayMemoryBase {
  /** Display name for the card line "Last played: <name>". */
  readonly name: string;
  /** ISO timestamp of the successful start. */
  readonly savedAt: string;
}

export interface PlayMemoryFileEntry extends PlayMemoryBase {
  readonly source: 'file';
  readonly choice: PlayChoice;
  /** The folder the library pane reopens in. */
  readonly folder: PaneInitialFolder | null;
  readonly sort: LibrarySort;
}

export interface PlayMemoryBluetoothEntry extends PlayMemoryBase {
  readonly source: 'bluetooth';
}

export type PlayMemoryEntry = PlayMemoryFileEntry | PlayMemoryBluetoothEntry;

interface Stored {
  version: number;
  entries: Record<string, PlayMemoryEntry>;
}

function memoryKey(userId: string, target: PlayMemoryTarget): string {
  return `${userId}|${target.kind}:${target.id}`;
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isStringArray(value: unknown): boolean {
  return Array.isArray(value) && value.every((item) => typeof item === 'string');
}

function isLevels(value: unknown): boolean {
  return (
    Array.isArray(value) &&
    value.every(
      (level) =>
        isObject(level) &&
        typeof level.name === 'string' &&
        (level.folderId === null || typeof level.folderId === 'string'),
    )
  );
}

function isChoice(value: unknown): boolean {
  return (
    isObject(value) &&
    typeof value.libraryId === 'string' &&
    (((value.kind === 'file' || value.kind === 'folder') && typeof value.itemId === 'string') ||
      (value.kind === 'library' && value.itemId === undefined)) &&
    typeof value.name === 'string' &&
    isStringArray(value.trail) &&
    isLevels(value.folderPath) &&
    typeof value.sort === 'string' &&
    (LIBRARY_SORTS as readonly unknown[]).includes(value.sort)
  );
}

function isEntry(value: unknown): value is PlayMemoryEntry {
  if (!isObject(value)) return false;
  if (typeof value.name !== 'string' || typeof value.savedAt !== 'string') return false;
  if (value.source === 'bluetooth') return true;
  if (value.source !== 'file') return false;
  return (
    isChoice(value.choice) &&
    (value.folder === null ||
      (isObject(value.folder) && typeof value.folder.libraryId === 'string' && isLevels(value.folder.path))) &&
    typeof value.sort === 'string' &&
    (LIBRARY_SORTS as readonly unknown[]).includes(value.sort)
  );
}

function load(): Stored {
  const empty: Stored = { version: PLAY_MEMORY_VERSION, entries: {} };
  try {
    const raw = window.localStorage.getItem(PLAY_MEMORY_KEY);
    if (raw === null) return empty;
    const parsed: unknown = JSON.parse(raw);
    if (!isObject(parsed) || parsed.version !== PLAY_MEMORY_VERSION || !isObject(parsed.entries)) {
      return empty;
    }
    const entries: Record<string, PlayMemoryEntry> = {};
    for (const [key, value] of Object.entries(parsed.entries)) {
      if (isEntry(value)) entries[key] = value;
    }
    return { version: PLAY_MEMORY_VERSION, entries };
  } catch {
    return empty;
  }
}

function save(stored: Stored): void {
  try {
    window.localStorage.setItem(PLAY_MEMORY_KEY, JSON.stringify(stored));
  } catch {
    /* storage blocked or full: the memory is optional */
  }
}

export function readPlayMemory(userId: string, target: PlayMemoryTarget): PlayMemoryEntry | null {
  return load().entries[memoryKey(userId, target)] ?? null;
}

export function rememberPlay(userId: string, target: PlayMemoryTarget, entry: PlayMemoryEntry): void {
  const stored = load();
  stored.entries[memoryKey(userId, target)] = entry;
  const pairs = Object.entries(stored.entries);
  if (pairs.length > PLAY_MEMORY_MAX_ENTRIES) {
    pairs
      .sort(([, a], [, b]) => a.savedAt.localeCompare(b.savedAt))
      .slice(0, pairs.length - PLAY_MEMORY_MAX_ENTRIES)
      .forEach(([key]) => {
        delete stored.entries[key];
      });
  }
  save(stored);
}

/** Used when a remembered choice is refused at Start. */
export function forgetPlay(userId: string, target: PlayMemoryTarget): void {
  const stored = load();
  const key = memoryKey(userId, target);
  if (!(key in stored.entries)) return;
  delete stored.entries[key];
  save(stored);
}
