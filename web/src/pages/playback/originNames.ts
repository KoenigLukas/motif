import { useCallback } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import type { PlaybackSession } from '../../api';
import { originNameAfterFailedRead } from './playbackPresentation';

/**
 * The name to show for a session's origin (PB-3): `PlaybackSession.originName` (D-206), with no
 * read of the room, speaker or speaker group. An empty name (the origin is gone) shows "Playback".
 * Never a member name or an ID.
 */
export function originNameOf(intl: IntlShape, session: Pick<PlaybackSession, 'originName'>): string {
  return session.originName || originNameAfterFailedRead(intl);
}

/** "Kitchen: the words" for what is told away from its playback; the words alone without a place. */
export const placed = (place: string | undefined, words: string): string => (place === undefined ? words : `${place}: ${words}`);

/**
 * The origin name of each session (see `originNameOf`), for the bar, the list and the toasts. The
 * sessions argument is kept for the callers; the name comes with each session read.
 */
export function useOriginNames(
  // eslint-disable-next-line @typescript-eslint/no-unused-vars -- the callers pass the listed sessions
  _sessions?: readonly PlaybackSession[],
): (session: PlaybackSession) => string | null {
  const intl = useIntl();
  return useCallback((session: PlaybackSession) => originNameOf(intl, session), [intl]);
}
