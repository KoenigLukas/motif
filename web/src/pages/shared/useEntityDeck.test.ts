import { renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import type { PlaybackSession, TargetKind } from '../../api';
import { rememberPlay } from '../playback/playMemory';
import { useEntityDeck } from './useEntityDeck';

const USER = 'user-1';
const items = [{ id: 'a' }, { id: 'b' }, { id: 'c' }];

function session(kind: TargetKind, id: string, startedAt: string): PlaybackSession {
  return { id: `s-${kind}-${id}`, startedAt, origin: { kind, id } } as unknown as PlaybackSession;
}

function remember(kind: TargetKind, id: string, savedAt: string) {
  rememberPlay(USER, { kind, id }, { source: 'bluetooth', name: id, savedAt });
}

describe('useEntityDeck', () => {
  beforeEach(() => window.localStorage.clear());

  describe.each<TargetKind>(['room', 'speakerGroup'])('for %s', (kind) => {
    const other: TargetKind = kind === 'room' ? 'speakerGroup' : 'room';

    // Verifies: FR-ROOM-004, FR-PLAY-009 (session items lead, newest first)
    it('puts session items first, newest first', () => {
      const sessions = [
        session(kind, 'a', '2026-01-01T10:00:00Z'),
        session(kind, 'c', '2026-01-01T12:00:00Z'),
        session(other, 'b', '2026-01-01T13:00:00Z'),
      ];
      const { result } = renderHook(() => useEntityDeck(items, sessions, kind, USER));
      expect(result.current.sessionItems.map((entry) => entry.item.id)).toEqual(['c', 'a']);
      expect(result.current.otherItems.map((item) => item.id)).toEqual(['b']);
    });

    // Verifies: FR-APP-002, FR-ROOM-008 (without a session the item played last here leads)
    it('moves the item played last on this browser to the front', () => {
      remember(kind, 'a', '2026-01-01T10:00:00.000Z');
      remember(kind, 'c', '2026-01-02T10:00:00.000Z');
      remember(other, 'b', '2026-01-03T10:00:00.000Z');
      const { result } = renderHook(() => useEntityDeck(items, [], kind, USER));
      expect(result.current.sessionItems).toEqual([]);
      expect(result.current.otherItems.map((item) => item.id)).toEqual(['c', 'a', 'b']);
      expect(result.current.memory.get('a')?.name).toBe('a');
      expect(result.current.memory.get('b')).toBeNull();
    });

    // Verifies: FR-APP-002 (with no session and no memory the given order stays)
    it('keeps the given order without a session or a memory', () => {
      const { result } = renderHook(() => useEntityDeck(items, [], kind, USER));
      expect(result.current.otherItems.map((item) => item.id)).toEqual(['a', 'b', 'c']);
    });
  });

  // Verifies: FR-PLAY-010, FR-APP-002 (Home mixes the kinds: each item is matched by its own kind)
  it('matches each item of a mixed list by its own kind', () => {
    const mixed = [{ id: 'a', kind: 'room' }, { id: 'b', kind: 'speakerGroup' }, { id: 'c', kind: 'speaker' }] as const;
    const ownKind = (item: (typeof mixed)[number]) => item.kind;
    const sessions = [session('speakerGroup', 'b', '2026-01-01T10:00:00Z'), session('speakerGroup', 'a', '2026-01-01T11:00:00Z')];
    const { result } = renderHook(() => useEntityDeck(mixed, sessions, ownKind, USER));
    expect(result.current.sessionItems.map((entry) => entry.item.id)).toEqual(['b']);
    expect(result.current.otherItems.map((item) => item.id)).toEqual(['a', 'c']);
  });
});
