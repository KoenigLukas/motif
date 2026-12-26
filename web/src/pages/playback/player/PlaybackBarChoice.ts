import { useCallback, useEffect, useState } from 'react';
import type { PlaybackSession } from '../../../api';
import { sortSessionsNewestFirst } from '../playbackPresentation';

/** The choice of this browser tab, with the user who made it. */
export const PLAYER_CHOICE_KEY = 'motif.player.chosen';

interface Choice {
  /** The chosen playback; null while the bar waits for a choice. */
  readonly id: string | null;
  /** The playbacks already seen, so a new one can be told apart. */
  readonly known: readonly string[];
  /** The user pressed it or opened its page in this tab; false for one the tab took by itself. */
  readonly isPicked: boolean;
  /**
   * Chosen in this tab but not listed yet: a playback that was just started here. The choice before holds
   * until it is listed; one that never is (it ended at once) changes nothing.
   */
  readonly next: string | null;
}

/** The choice this user made in this tab before the page was loaded. */
function readStored(userId: string | undefined): Choice | null {
  try {
    const stored = JSON.parse(sessionStorage.getItem(PLAYER_CHOICE_KEY) ?? 'null') as (Partial<Choice> & { user?: string }) | null;
    return stored !== null && stored.user === userId ? { id: stored.id ?? null, known: stored.known ?? [], isPicked: false, next: null } : null;
  } catch {
    return null;
  }
}

function store(userId: string | undefined, choice: Choice): void {
  try {
    if (choice.known.length === 0) {
      sessionStorage.removeItem(PLAYER_CHOICE_KEY);
    } else {
      sessionStorage.setItem(PLAYER_CHOICE_KEY, JSON.stringify({ user: userId, id: choice.id, known: choice.known }));
    }
  } catch {
    // Storage is refused: the choice lasts as long as the page.
  }
}

/** Forgets the choice: it names a user and their playbacks, so it ends with the session of this tab. */
export function forgetPlaybackChoice(): void {
  try {
    sessionStorage.removeItem(PLAYER_CHOICE_KEY);
  } catch {
    // Storage is refused: nothing was kept.
  }
}

/**
 * The choice for the playbacks now listed (ADR 0124 point 5): the one whose page is open, else the one
 * chosen last. When that one is gone and others play, nothing is chosen until the user chooses: the buttons
 * never move to another place by themselves. `startedBy` names the user, not the device, so a new
 * playback of this user counts as any other one unless this tab chose it.
 */
function nextChoice(
  prev: Choice | null,
  sessions: readonly PlaybackSession[],
  openId: string | undefined,
  userId: string | undefined,
): Choice | null {
  if (sessions.length === 0) {
    // Before the first list there is nothing to compare the stored choice with.
    return prev === null || prev.known.length === 0 ? prev : { id: null, known: [], isPicked: false, next: prev.next };
  }
  const listed = (id: string | null | undefined) => sessions.some((session) => session.id === id);
  const before = prev ?? readStored(userId);
  // Everything seen before has ended (or nothing was): the bar starts afresh.
  const startsAfresh = before === null || (prev === null ? !before.known.some(listed) : before.known.length === 0);
  const wanted = (listed(openId) ? openId : (before?.next ?? openId)) ?? null;
  const isThere = listed(wanted);

  let id: string | null;
  if (isThere) id = wanted;
  else if (startsAfresh) id = sortSessionsNewestFirst(sessions)[0]?.id ?? null;
  else id = listed(before.id) ? before.id : null;

  const isPicked = id !== null && (isThere || (id === before?.id && before.isPicked));
  // One that was listed before has ended: there is nothing to wait for.
  const next = isThere || wanted === null || before?.known.includes(wanted) ? null : wanted;
  const known = sessions.map((session) => session.id);
  const same =
    prev !== null && prev.id === id && prev.isPicked === isPicked && prev.next === next && prev.known.length === known.length && prev.known.every((each, i) => each === known[i]);
  return same ? prev : { id, known, isPicked, next };
}

/** The chosen playback of this tab and the way to choose another one. `openId`: the playback whose page is open. */
export function usePlaybackChoice(
  sessions: readonly PlaybackSession[],
  openId: string | undefined,
  userId: string | undefined,
): {
  readonly chosen: PlaybackSession | null;
  /** The user chose it in this tab; false for one that was taken because it is new. */
  readonly isPicked: boolean;
  readonly choose: (sessionId: string) => void;
} {
  const [state, setState] = useState<{ readonly userId: string | undefined; readonly choice: Choice | null }>({ userId, choice: null });
  // Another user in the same tab starts without the choice of the one before.
  const held = state.userId === userId ? state.choice : null;
  const choice = nextChoice(held, sessions, openId, userId);
  // Kept in state while rendering, so no view shows one frame of the choice before.
  if (choice !== held || state.userId !== userId) setState({ userId, choice });
  useEffect(() => {
    if (choice !== null) store(userId, choice);
  }, [choice, userId]);
  const choose = useCallback(
    (id: string) =>
      setState((current) => ({ ...current, choice: { ...(current.choice ?? { id: null, known: [], isPicked: false }), next: id } })),
    [],
  );
  return { chosen: sessions.find((session) => session.id === choice?.id) ?? null, isPicked: choice?.isPicked ?? false, choose };
}
