import { useMemo } from 'react';
import type { PlaybackSession, TargetKind } from '../../api';
import { readPlayMemory, type PlayMemoryEntry } from '../playback/playMemory';

export interface DeckSessionItem<T> {
  readonly item: T;
  readonly session: PlaybackSession;
}

export interface EntityDeck<T> {
  /** Items with a playback session of this kind, newest session first. */
  readonly sessionItems: readonly DeckSessionItem<T>[];
  /** The rest, in the given order, the last-played item moved to the front when none has a session. */
  readonly otherItems: readonly T[];
  readonly memory: ReadonlyMap<string, PlayMemoryEntry | null>;
}

function kindOf<T>(item: T, kind: TargetKind | ((item: T) => TargetKind)): TargetKind {
  return typeof kind === 'function' ? kind(item) : kind;
}

/**
 * The order of the places: session origins lead, newest first. `items` is the list to
 * show; `known` the full list the play memory is read for. `kind` tells what an item is, for a list of
 * several kinds as a function that stays the same between renders.
 */
export function useEntityDeck<T extends { readonly id: string }>(
  items: readonly T[],
  sessions: readonly PlaybackSession[],
  kind: TargetKind | ((item: T) => TargetKind),
  userId: string | undefined,
  known: readonly T[] = items,
): EntityDeck<T> {
  const { sessionItems, byName } = useMemo(() => {
    const byId = new Map(items.map((item) => [item.id, item]));
    const found: DeckSessionItem<T>[] = [];
    for (const session of sessions) {
      const item = byId.get(session.origin.id);
      if (!item || session.origin.kind !== kindOf(item, kind)) continue;
      // Keep a stopping item in the Sessions list until its session leaves.
      if (!found.some((entry) => entry.item.id === item.id)) {
        found.push({ item, session });
      }
    }
    found.sort((a, b) => Date.parse(b.session.startedAt) - Date.parse(a.session.startedAt));
    const withSession = new Set(found.map((entry) => entry.item.id));
    return { sessionItems: found, byName: items.filter((item) => !withSession.has(item.id)) };
  }, [items, sessions, kind]);

  // Read again whenever the sessions change: a start has just written the memory (FEAT-084.6).
  const memory = useMemo(
    () => new Map(userId
      ? known.map((item) => [item.id, readPlayMemory(userId, { kind: kindOf(item, kind), id: item.id })] as const)
      : []),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- sessions is the refresh signal.
    [userId, known, kind, sessions],
  );

  const otherItems = useMemo(() => {
    if (sessionItems.length > 0) return byName;
    let last: T | undefined;
    let lastAt = '';
    for (const item of byName) {
      const savedAt = memory.get(item.id)?.savedAt;
      if (savedAt !== undefined && savedAt > lastAt) {
        last = item;
        lastAt = savedAt;
      }
    }
    return last ? [last, ...byName.filter((item) => item !== last)] : byName;
  }, [sessionItems, byName, memory]);

  return { sessionItems, otherItems, memory };
}
