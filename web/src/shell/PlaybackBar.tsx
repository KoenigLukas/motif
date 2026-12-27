import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { useLocation } from 'react-router';
import type { PlaybackSession } from '../api';
import { useSession } from '../session/SessionContext';
import { Link, sessionCoverUrl } from '../components';
import { mainHeading } from '../hooks/useFocusHelpers';
import { originNameOf } from '../pages/playback/originNames';
import { hasPairingCue, sortSessionsNewestFirst } from '../pages/playback/playbackPresentation';
import { litProps, useSessionLight } from '../theme';
import { playingAddress, useChosenPlayback, useSwitchPlayback } from '../pages/playback/player/ChosenPlayback';
import { useIsPhonePlayer } from '../pages/playback/player/usePlayerPlaces';
import { PlaybackBarRow } from '../pages/playback/player/PlaybackBarRow';
import { PlaybackBarSession } from './PlaybackBarSession';
import noticeStyles from '../pages/playback/player/PlaybackBarNotice.module.css';
import styles from '../pages/playback/player/PlayerBar.module.css';

export interface PlaybackBarProps {
  readonly sessions: readonly PlaybackSession[];
}

function PairingCue({ session }: { readonly session: PlaybackSession }) {
  const intl = useIntl();
  return (
    <p className={styles.cue}>
      <Link variant="inline" href={`/playback/${session.id}`} className={styles.cueLink}>
        {intl.formatMessage({ id: 'shell.playbackBar.comparePhone' })}
      </Link>
    </p>
  );
}

/**
 * The player bar (ADR 0124 point 5): the controls of one chosen playback and, from two playbacks up,
 * a row that names each and chooses. The bar wears the light of the chosen one. On Playing
 * only its notices and the pairing cue are left; it stays mounted, so no answer to a request is lost. On Home
 * a phone gets no row: each playback has its own card there.
 */
export function PlaybackBar({ sessions }: PlaybackBarProps) {
  const intl = useIntl();
  const { me } = useSession();
  // Playing is the player itself: the bar is not drawn there, only what happened to a playback appears.
  const { pathname } = useLocation();
  const onPlaying = playingAddress(pathname) !== null;
  const amongCards = useIsPhonePlayer() && pathname === '/rooms';
  const { chosen } = useChosenPlayback();
  const switchTo = useSwitchPlayback();
  const { light } = useSessionLight(chosen, chosen && sessionCoverUrl(chosen));

  const sectionRef = useRef<HTMLElement>(null);
  const hadFocus = useRef(false);
  const waits = chosen === null && sessions.length > 0;
  /** The choice is asked for in words, because the focus was not in the bar and did not go to the row. */
  const [asks, setAsks] = useState(false);
  useLayoutEffect(() => {
    // After every change: the control that had the focus went with its playback, the row or a notice.
    if (hadFocus.current && document.activeElement === document.body) {
      hadFocus.current = false;
      const inBar = ['[data-player-row] [aria-current]', '[data-player-row]', 'a[href^="/playback/"]']
        .map((target) => sectionRef.current?.querySelector<HTMLElement>(target))
        .find(Boolean);
      if (inBar) inBar.focus();
      else mainHeading()?.focus({ preventScroll: true });
    }
  });
  useLayoutEffect(() => {
    setAsks(waits && !onPlaying && !amongCards && !sectionRef.current?.contains(document.activeElement));
  }, [waits, onPlaying, amongCards]);

  const [noticesPlace, setNoticesPlace] = useState<HTMLElement | null>(null);
  const [alertCounts, setAlertCounts] = useState<Readonly<Record<string, number>>>({});
  const onAlertCount = useCallback(
    (id: string, count: number) => setAlertCounts((counts) => ({ ...counts, [id]: count })),
    [],
  );

  const byStart = [...sortSessionsNewestFirst(sessions)].reverse();
  const nameOf = (session: PlaybackSession) => originNameOf(intl, session);
  const showsRow = !onPlaying && !amongCards && (sessions.length > 1 || waits);
  if (sessions.length === 0) {
    return null;
  }
  // Playing shows the code of the chosen one itself.
  const pairing = sessions.find((session) => !(onPlaying && session === chosen) && hasPairingCue(session, me?.id));
  const cue = pairing ? <PairingCue session={pairing} /> : null;
  const isEmpty = (onPlaying || (amongCards && waits)) && cue === null && !sessions.some((session) => (alertCounts[session.id] ?? 0) > 0);

  return (
    <section
      ref={sectionRef}
      className={styles.player}
      hidden={isEmpty}
      aria-label={intl.formatMessage({ id: 'shell.playbackBar.label' })}
      onFocus={() => {
        hadFocus.current = true;
      }}
      onBlur={(event) => {
        // Focus that moves on has left; a removed button leaves no new target and no blur in React.
        // When the window loses the focus, the element keeps it for the return.
        hadFocus.current =
          event.currentTarget.contains(event.relatedTarget) || event.currentTarget.contains(document.activeElement);
      }}
      {...litProps(light)}
    >
      {showsRow ? (
        <PlaybackBarRow sessions={byStart} chosenId={chosen?.id} nameOf={nameOf} onChoose={switchTo} />
      ) : null}
      {byStart.map((session) => (
        <PlaybackBarSession
          key={session.id}
          session={session}
          name={nameOf(session)}
          isShown={session === chosen && !onPlaying}
          cue={cue}
          noticesPlace={noticesPlace}
          onAlertCount={onAlertCount}
        />
      ))}
      <div ref={setNoticesPlace} className={noticeStyles.notices} />
      {chosen === null || onPlaying ? cue : null}
      <p role="status" className={styles.hidden}>
        {asks ? intl.formatMessage({ id: 'shell.playbackBar.selectionEnded' }) : ''}
      </p>
    </section>
  );
}
