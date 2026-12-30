import { useEffect, useRef, type KeyboardEvent } from 'react';
import { useIntl } from 'react-intl';
import type { PlaybackSession } from '../../../api';
import { sessionCoverUrl, SpotifyMark } from '../../../components';
import { litProps, usePlaceLight } from '../../../theme';
import { SessionCover } from '../../shared/SessionCover';
import { OriginSymbol } from '../OriginSymbol';
import { originNameOf } from '../originNames';
import { sessionWave } from '../playbackPresentation';
import { sessionTrack, trackLine } from '../sessionText';
import { PlaybackLevelMark, playbackWords } from './PlaybackBarSong';
import vhStyles from '../../../components/visuallyHidden.module.css';
import styles from './PlayingSwitcher.module.css';

function SwitchKey({
  session,
  isShown,
  isLarge,
  onChoose,
}: {
  readonly session: PlaybackSession;
  readonly isShown: boolean;
  readonly isLarge: boolean;
  readonly onChoose: () => void;
}) {
  const intl = useIntl();
  const { light } = usePlaceLight(session.origin.id, { coverUrl: sessionCoverUrl(session) });
  const name = originNameOf(intl, session);
  const words = playbackWords(intl, session);
  const track = sessionTrack(session);
  const song = [track ? trackLine(track) : words.title, words.state].filter((word, i, all) => all.indexOf(word) === i);
  const sounds = sessionWave(session) === 'moving';
  const symbol = <OriginSymbol origin={session.origin} name={name} />;
  return (
    <button
      type="button"
      className={isLarge ? styles.large : styles.place}
      aria-current={isShown || undefined}
      data-playback={session.id}
      data-spotify={session.source.kind === 'spotify' || undefined}
      data-low={sounds ? undefined : ''}
      onClick={onChoose}
      {...litProps(light)}
    >
      {/* The whole name as text, so it holds what is drawn (WCAG 2.5.3). */}
      <span className={vhStyles.visuallyHidden}>
        {intl.formatMessage({ id: 'shell.playbackBar.entry' }, { name, song: song.join(', ') })}
      </span>
      <SessionCover session={session} moving={sounds} className={styles.cover} />
      <span className={styles.symbol} aria-hidden="true">
        {symbol}
      </span>
      <span className={styles.words} aria-hidden="true">
        <span className={styles.name}>
          {symbol}
          <b>{name}</b>
          {isShown ? null : <PlaybackLevelMark session={session} />}
        </span>
        <span className={styles.song}>{words.title}</span>
        {isLarge && words.line ? <span className={styles.line}>{words.line}</span> : null}
      </span>
      <SpotifyMark session={session} full={isLarge} link={false} className={styles.spotify} />
    </button>
  );
}

/**
 * Everything that plays, on Playing: one place each, in the light of its own song, by start time, so no
 * place moves. A press or an arrow key chooses. `large`: nothing is shown yet, the panes ask for a choice.
 */
export function PlayingSwitcher({
  sessions,
  shownId,
  large = false,
  onChoose,
}: {
  readonly sessions: readonly PlaybackSession[];
  readonly shownId: string | undefined;
  readonly large?: boolean;
  readonly onChoose: (sessionId: string) => void;
}) {
  const intl = useIntl();
  const rowRef = useRef<HTMLDivElement>(null);
  const waits = !sessions.some((session) => session.id === shownId);

  useEffect(() => {
    // Only the row scrolls (scrollIntoView could move the page too).
    const row = rowRef.current;
    const place = row?.querySelector<HTMLElement>('[aria-current]');
    if (!row || !place) return;
    row.scrollLeft = place.offsetLeft - (row.clientWidth - place.offsetWidth) / 2;
  }, [shownId, sessions.length]);

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const step = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0;
    if (step === 0) return;
    const places = [...event.currentTarget.querySelectorAll<HTMLElement>('[data-playback]')];
    const next = places[places.indexOf(document.activeElement as HTMLElement) + step];
    event.preventDefault();
    if (next?.dataset.playback === undefined) return;
    next.focus();
    if (!large) onChoose(next.dataset.playback);
  };

  return (
    // The arrow keys come from the buttons in the group.
    // eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
    <div
      ref={rowRef}
      role="group"
      className={large ? styles.panes : styles.row}
      aria-label={intl.formatMessage({ id: waits ? 'shell.playbackBar.selectionEnded' : 'shell.playbackBar.all' })}
      data-playing-switcher=""
      onKeyDown={onKeyDown}
    >
      {sessions.map((session) => (
        <SwitchKey
          key={session.id}
          session={session}
          isShown={session.id === shownId}
          isLarge={large}
          onChoose={() => onChoose(session.id)}
        />
      ))}
    </div>
  );
}
