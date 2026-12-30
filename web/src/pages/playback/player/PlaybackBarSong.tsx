import { useState } from 'react';
import type { IntlShape } from 'react-intl';
import type { PlaybackSession } from '../../../api';
import { FigureBars, PlaceHills, sessionCoverUrl } from '../../../components';
import { joinClasses } from '../../../components/classNames';
import { hueProps, usePlaceFigure, usePlaceHue } from '../../../theme';
import { sessionSourceLabel, sessionStatusText, sessionWave, waitsForPhone } from '../playbackPresentation';
import { sessionTrack } from '../sessionText';
import { playbackAbilities } from './PlaybackBarAbilities';
import styles from './PlayerBar.module.css';

/** The words of a playback, in the bar and in the row above it. */
export interface PlaybackWords {
  /** The song; without one what the playback waits for, else the kind of source. Never empty. */
  readonly title: string;
  readonly line: string | null;
  /** The line is a state the user should see, not the artist. */
  readonly lineIsState: boolean;
  readonly state: string;
  /** The state is among the words shown; otherwise the level mark or the play button shows it. */
  readonly showsState: boolean;
}

export function playbackWords(intl: IntlShape, session: PlaybackSession): PlaybackWords {
  const track = sessionTrack(session);
  const state = sessionStatusText(intl, session);
  const sounds = session.lifecycle === 'active' && session.sourceStatus === 'connected';
  const paused = session.lifecycle === 'active' && session.sourceStatus === 'paused';
  // Paused shows in the play button; a playback without one says it in words.
  const showsState = !sounds && !(paused && playbackAbilities(session).toggle !== null);
  const song = track?.title ?? track?.artist ?? null;
  const source = sessionSourceLabel(intl, session);
  if (song === null) {
    const title = showsState && !paused ? state : source;
    const line = paused && showsState ? state : title === state && !waitsForPhone(session) ? source : null;
    return { title, line, lineIsState: line === state, state, showsState };
  }
  const artist = track?.title ? track.artist : null;
  return { title: song, line: showsState ? state : artist, lineIsState: showsState, state, showsState };
}

/**
 * The cover of what plays; without one, or when it cannot be read, the hills of its place (ADR 0144): an
 * empty tile until the household is known. Decorative.
 */
export function PlaybackCover({
  session,
  moving = sessionWave(session) === 'moving',
  className,
}: {
  readonly session: PlaybackSession;
  /** The ball of the hills goes from note to note; by default while the music sounds. */
  readonly moving?: boolean;
  readonly className?: string | undefined;
}) {
  const url = sessionCoverUrl(session);
  const [failedUrl, setFailedUrl] = useState<string | null>(null);
  const hue = usePlaceHue(session.origin.id);
  const figure = usePlaceFigure(session.origin.id);
  return (
    <span
      className={joinClasses(styles.cover, className)}
      {...hueProps(hue)}
      data-spotify-cover={(session.source.kind === 'spotify' && url !== null && url !== failedUrl) || undefined}
      aria-hidden="true"
    >
      {url !== null && url !== failedUrl ? (
        <img src={url} alt="" decoding="async" onError={() => setFailedUrl(url)} />
      ) : figure ? (
        <PlaceHills figure={figure} moving={moving} />
      ) : null}
    </span>
  );
}

/**
 * The mark of a place that plays: its own figure as five small moving bars (ADR 0144), only while its music
 * sounds (ADR 0160). Left out where the picture beside it shows the hills, so for a
 * playback without a cover; one whose image fails to load keeps both. Decorative: the words beside it say the state, with or without the mark.
 */
export function PlaybackLevelMark({
  session,
  besideHills = true,
}: {
  readonly session: PlaybackSession;
  /** False on a surface that never shows hills, such as one with a drawn speaker: the bars always show. */
  readonly besideHills?: boolean;
}) {
  const figure = usePlaceFigure(session.origin.id);
  if (figure === null || sessionWave(session) !== 'moving' || (besideHills && sessionCoverUrl(session) === null)) return null;
  return <FigureBars figure={figure} className={styles.mark} />;
}
