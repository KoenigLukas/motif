import { useEffect, useRef } from 'react';
import { useIntl } from 'react-intl';
import type { PlaybackSession } from '../../../api';
import { sessionCoverUrl } from '../../../components';
import { AlertErrorIcon, ClockIcon, PauseIcon } from '../../../icons';
import { OriginSymbol } from '../OriginSymbol';
import { sessionWave } from '../playbackPresentation';
import { sessionTrack, trackLine } from '../sessionText';
import { litProps, usePlaceLight } from '../../../theme';
import { PlaybackCover, PlaybackLevelMark, playbackWords } from './PlaybackBarSong';
import styles from './PlayerBar.module.css';

/** Why a playback does not sound, as a sign over its picture. */
function QuietSign({ session }: { readonly session: PlaybackSession }) {
  if (session.sourceStatus === 'source_error') return <AlertErrorIcon />;
  return sessionWave(session) === 'still' ? <PauseIcon /> : <ClockIcon />;
}

function Entry({
  session,
  name,
  isChosen,
  onChoose,
}: {
  readonly session: PlaybackSession;
  readonly name: string;
  readonly isChosen: boolean;
  readonly onChoose: () => void;
}) {
  const intl = useIntl();
  const { light } = usePlaceLight(session.origin.id, { coverUrl: sessionCoverUrl(session) });
  const words = playbackWords(intl, session);
  const sounds = sessionWave(session) === 'moving';
  const track = sessionTrack(session);
  const song = [track ? trackLine(track) : words.title, words.state].filter((word, i, all) => all.indexOf(word) === i);
  return (
    <button
      type="button"
      className={styles.entry}
      aria-current={isChosen || undefined}
      onClick={onChoose}
      {...litProps(light)}
    >
      <span className={styles.entryPicture} aria-hidden="true">
        <PlaybackCover session={session} className={styles.entryCover} />
        {/* Phone: the picture is all there is room for. */}
        {sounds ? null : (
          <span className={styles.sign} data-player-sign="">
            <QuietSign session={session} />
          </span>
        )}
      </span>
      {/* The whole name as text, so it holds what is drawn beside the cover (WCAG 2.5.3). */}
      <span className={styles.hidden}>
        {intl.formatMessage({ id: 'shell.playbackBar.entry' }, { name, song: song.join(', ') })}
      </span>
      <span className={styles.entryText} aria-hidden="true">
        <span className={styles.entryPlace}>
          <OriginSymbol origin={session.origin} name={name} />
          <b>{name}</b>
          <PlaybackLevelMark session={session} />
        </span>
        <span className={styles.entrySong}>{sounds ? words.title : words.state}</span>
      </span>
    </button>
  );
}

/**
 * Everything that plays, one entry each, by start time: a new playback joins at the end and no entry
 * moves. The chosen one is marked and kept in view.
 */
export function PlaybackBarRow({
  sessions,
  chosenId,
  nameOf,
  onChoose,
}: {
  readonly sessions: readonly PlaybackSession[];
  readonly chosenId: string | undefined;
  readonly nameOf: (session: PlaybackSession) => string;
  readonly onChoose: (sessionId: string) => void;
}) {
  const intl = useIntl();
  const waits = chosenId === undefined;
  const rowRef = useRef<HTMLDivElement>(null);
  const asked = intl.formatMessage({ id: 'shell.playbackBar.selectionEnded' });

  useEffect(() => {
    // Only the row scrolls (scrollIntoView could move the page too).
    const row = rowRef.current;
    const entry = row?.querySelector<HTMLElement>('[aria-current]');
    if (!row || !entry) return;
    const [box, own] = [row.getBoundingClientRect(), entry.getBoundingClientRect()];
    if (own.left < box.left) row.scrollLeft -= box.left - own.left + 24;
    else if (own.right > box.right) row.scrollLeft += own.right - box.right + 24;
  }, [chosenId, sessions.length]);

  return (
    <div className={styles.rowBox}>
      {waits ? (
        <p className={styles.ask} aria-hidden="true">
          {asked}
        </p>
      ) : null}
      <div
        ref={rowRef}
        role="group"
        tabIndex={-1}
        className={styles.row}
        aria-label={waits ? asked : intl.formatMessage({ id: 'shell.playbackBar.all' })}
        data-player-row=""
      >
        {sessions.map((session) => (
          <Entry
            key={session.id}
            session={session}
            name={nameOf(session)}
            isChosen={session.id === chosenId}
            onChoose={() => onChoose(session.id)}
          />
        ))}
      </div>
    </div>
  );
}
