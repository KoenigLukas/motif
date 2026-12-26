import { createContext, useCallback, useContext, useMemo, type ReactNode } from 'react';
import { matchPath, useLocation, useNavigate } from 'react-router';
import type { PlaybackSession } from '../../../api';
import { usePlaybackChoice } from './PlaybackBarChoice';

export interface ChosenPlayback {
  /**
   * The one playback that page, player bar and side pane show (ADR 0124 point 5). Null while
   * nothing plays, and after the chosen one ended until the user chooses: it never jumps by itself.
   */
  readonly chosen: PlaybackSession | null;
  /** The user chose it in this tab, or started it here; false for one the tab took because it is new. */
  readonly isPicked: boolean;
  /** Makes a playback the chosen one, a new one as soon as it is listed. For a control use `useSwitchPlayback`. */
  readonly choose: (sessionId: string) => void;
}

const ChosenPlaybackContext = createContext<ChosenPlayback>({ chosen: null, isPicked: false, choose: () => undefined });

/** Where on Playing the user is; null on every other page. `sessionId`: the playback the address names. */
export interface PlayingAddress {
  readonly sessionId: string | undefined;
}

export function playingAddress(pathname: string): PlayingAddress | null {
  const match = matchPath('/playback/:sessionId?', pathname);
  return match === null ? null : { sessionId: match.params.sessionId };
}

/** Holds the choice of this tab once, above everything that shows it. The shell renders it. */
export function PlaybackChoiceProvider({
  sessions,
  userId,
  children,
}: {
  readonly sessions: readonly PlaybackSession[];
  readonly userId: string | undefined;
  readonly children: ReactNode;
}) {
  const address = playingAddress(useLocation().pathname);
  const { chosen, isPicked, choose } = usePlaybackChoice(sessions, address?.sessionId, userId);
  const value = useMemo(() => ({ chosen, isPicked, choose }), [chosen, isPicked, choose]);
  return <ChosenPlaybackContext.Provider value={value}>{children}</ChosenPlaybackContext.Provider>;
}

/** The chosen playback. Outside the shell (a page alone in a test) nothing is chosen. */
export function useChosenPlayback(): ChosenPlayback {
  return useContext(ChosenPlaybackContext);
}

/**
 * The one way to switch: every control that chooses a playback calls it. The choice changes; when the
 * address names a playback it follows in place, so Back still leaves Playing in one step.
 */
export function useSwitchPlayback(): (sessionId: string) => void {
  const { choose } = useChosenPlayback();
  const navigate = useNavigate();
  const named = playingAddress(useLocation().pathname)?.sessionId;
  return useCallback(
    (sessionId: string) => {
      choose(sessionId);
      if (named !== undefined && named !== sessionId) void navigate(`/playback/${sessionId}`, { replace: true });
    },
    [choose, named, navigate],
  );
}
