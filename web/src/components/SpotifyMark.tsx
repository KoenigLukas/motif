import { useIntl } from 'react-intl';
import type { PlaybackSession } from '../api';
import { joinClasses } from './classNames';
import iconBlack from './spotify/Primary_Logo_Black_RGB.svg';
import iconWhite from './spotify/Primary_Logo_White_RGB.svg';
import logoBlack from './spotify/Full_Logo_Black_RGB.svg';
import logoWhite from './spotify/Full_Logo_White_RGB.svg';
import styles from './SpotifyMark.module.css';

export interface SpotifyMarkProps {
  readonly session: Pick<PlaybackSession, 'source' | 'spotifyTrack'>;
  /** Spotify's full logo where there is room for it, else its icon. */
  readonly full?: boolean;
  /** False inside a button or a link, which may hold no second link. */
  readonly link?: boolean;
  readonly className?: string | undefined;
}

/**
 * Spotify's logo beside what comes from Spotify, and the way to the song there (FR-AUDIO-004). Draws nothing for
 * any other source, so a surface places it without asking for the kind. Black on light and white on dark
 * surfaces, never recoloured; the box around it is its clear space.
 */
export function SpotifyMark({ session, full = false, link = true, className }: SpotifyMarkProps) {
  const intl = useIntl();
  if (session.source.kind !== 'spotify') return null;
  const track = session.spotifyTrack;
  const url = link ? track?.url : undefined;
  const pictures = (
    <>
      <img className={styles.onLight} src={full ? logoBlack : iconBlack} alt="" />
      <img className={styles.onDark} src={full ? logoWhite : iconWhite} alt="" />
    </>
  );
  const classes = joinClasses(styles.mark, full ? styles.full : styles.icon, className);
  return url && track ? (
    <a
      className={joinClasses(classes, styles.link)}
      href={url}
      target="_blank"
      rel="noopener noreferrer"
      aria-label={intl.formatMessage({ id: 'components.spotify.listen' }, { title: track.title })}
    >
      {pictures}
    </a>
  ) : (
    <span className={classes} role="img" aria-label={intl.formatMessage({ id: 'components.spotify.name' })}>
      {pictures}
    </span>
  );
}
