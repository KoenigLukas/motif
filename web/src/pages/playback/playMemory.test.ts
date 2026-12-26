import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  PLAY_MEMORY_KEY,
  PLAY_MEMORY_MAX_ENTRIES,
  forgetPlay,
  readPlayMemory,
  rememberPlay,
  type PlayMemoryEntry,
} from './playMemory';

// Verifies: FR-PLAY-009, FR-APP-005

const room = { kind: 'room', id: 'r1' } as const;
const speaker = { kind: 'speaker', id: 'r1' } as const;

function fileEntry(name: string, savedAt = '2026-01-01T00:00:00.000Z'): PlayMemoryEntry {
  return {
    source: 'file',
    name,
    savedAt,
    sort: 'name',
    folder: { libraryId: 'l1', path: [] },
    choice: {
      libraryId: 'l1',
      itemId: 'i1',
      kind: 'file',
      name,
      trail: [],
      supportedFileCount: 1,
      firstFileName: name,
      unsupportedFileCount: 0,
      folderPath: [],
      sort: 'name',
    },
  } as unknown as PlayMemoryEntry;
}

beforeEach(() => window.localStorage.clear());
afterEach(() => vi.restoreAllMocks());

describe('play memory', () => {
  it('round-trips an entry per user and per target', () => {
    rememberPlay('u1', room, fileEntry('a.mp3'));
    rememberPlay('u1', speaker, { source: 'bluetooth', name: 'Phone', savedAt: '2026-01-02T00:00:00Z' });
    expect(readPlayMemory('u1', room)).toEqual(fileEntry('a.mp3'));
    expect(readPlayMemory('u1', speaker)?.source).toBe('bluetooth');
    expect(readPlayMemory('u2', room)).toBeNull();
    expect(readPlayMemory('u1', { kind: 'room', id: 'r2' })).toBeNull();
  });

  it('forgets one entry only', () => {
    rememberPlay('u1', room, fileEntry('a'));
    rememberPlay('u2', room, fileEntry('b'));
    forgetPlay('u1', room);
    expect(readPlayMemory('u1', room)).toBeNull();
    expect(readPlayMemory('u2', room)).not.toBeNull();
  });

  it('keeps at most 50 entries and drops the oldest first', () => {
    for (let i = 0; i < PLAY_MEMORY_MAX_ENTRIES + 3; i++) {
      const at = new Date(Date.UTC(2026, 0, 1, 0, i)).toISOString();
      rememberPlay('u', { kind: 'room', id: `r${i}` }, fileEntry(`f${i}`, at));
    }
    const stored = JSON.parse(window.localStorage.getItem(PLAY_MEMORY_KEY) ?? '{}') as {
      version: number;
      entries: Record<string, unknown>;
    };
    expect(stored.version).toBe(1);
    expect(Object.keys(stored.entries)).toHaveLength(PLAY_MEMORY_MAX_ENTRIES);
    expect(readPlayMemory('u', { kind: 'room', id: 'r0' })).toBeNull();
    expect(readPlayMemory('u', { kind: 'room', id: 'r2' })).toBeNull();
    expect(readPlayMemory('u', { kind: 'room', id: 'r3' })).not.toBeNull();
  });

  it('reads broken JSON, a wrong version or a wrong shape as empty and recovers on write', () => {
    window.localStorage.setItem(PLAY_MEMORY_KEY, '{nope');
    expect(readPlayMemory('u', room)).toBeNull();
    window.localStorage.setItem(PLAY_MEMORY_KEY, JSON.stringify({ version: 2, entries: {} }));
    expect(readPlayMemory('u', room)).toBeNull();
    window.localStorage.setItem(
      PLAY_MEMORY_KEY,
      JSON.stringify({ version: 1, entries: { 'u|room:r1': { x: 1 } } }),
    );
    expect(readPlayMemory('u', room)).toBeNull();
    window.localStorage.setItem(PLAY_MEMORY_KEY, '[]');
    rememberPlay('u', room, fileEntry('a'));
    expect(readPlayMemory('u', room)).not.toBeNull();
  });

  it('drops an entry of a malformed shape, field by field', () => {
    const good = fileEntry('a') as unknown as Record<string, unknown>;
    const choice = good.choice as Record<string, unknown>;
    const malformed: Record<string, unknown>[] = [
      { ...good, name: 5 },
      { ...good, sort: 'loudest' },
      { ...good, sort: 3 },
      { ...good, folder: 'x' },
      { ...good, folder: { path: [] } },
      { ...good, folder: { libraryId: 'l1', path: 'x' } },
      { ...good, folder: { libraryId: 'l1', path: [{ folderId: 1, name: 'x' }] } },
      { ...good, choice: { ...choice, kind: 'album' } },
      { ...good, choice: { ...choice, name: 1 } },
      { ...good, choice: { ...choice, trail: 'x' } },
      { ...good, choice: { ...choice, trail: [1] } },
      { ...good, choice: { ...choice, folderPath: {} } },
      { ...good, choice: { ...choice, sort: 'x' } },
      { ...good, choice: null },
    ];
    for (const entry of malformed) {
      window.localStorage.setItem(PLAY_MEMORY_KEY, JSON.stringify({ version: 1, entries: { 'u|room:r1': entry } }));
      expect(readPlayMemory('u', room)).toBeNull();
    }
    window.localStorage.setItem(PLAY_MEMORY_KEY, JSON.stringify({ version: 1, entries: { 'u|room:r1': good } }));
    expect(readPlayMemory('u', room)).not.toBeNull();
  });

  it('never throws when storage throws', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('quota');
    });
    expect(readPlayMemory('u', room)).toBeNull();
    expect(() => rememberPlay('u', room, fileEntry('a'))).not.toThrow();
    expect(() => forgetPlay('u', room)).not.toThrow();
  });
});
