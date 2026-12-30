import { useIntl } from 'react-intl';
import type { PlaybackSession } from '../../../api';
import { SpotifyMark } from '../../../components';
import { sessionTrack } from '../sessionText';
import { playbackWords } from './PlaybackBarSong';
import type { AttachPlace } from './usePlayerPlaces';
import vhStyles from '../../../components/visuallyHidden.module.css';
import styles from './PlayerWords.module.css';

/** The steps of the title's size: a long title is drawn smaller, never cut. */
function titleStep(title: string): 'short' | 'long' | 'longest' {
  return title.length > 64 ? 'longest' : title.length > 32 ? 'long' : 'short';
}

/** The song of a playback on Playing: the whole title, the artist, and a state that nothing else shows. */
export function PlayerWords({
  session,
  attachStop,
}: {
  readonly session: PlaybackSession;
  /** Phone: Stop stands beside the words. */
  readonly attachStop?: AttachPlace | undefined;
}) {
  const intl = useIntl();
  const words = playbackWords(intl, session);
  const track = sessionTrack(session);
  const lines = [track?.title ? track.artist : null, words.line].filter(
    (line, index, all): line is string => Boolean(line) && all.indexOf(line) === index,
  );
  const url = session.spotifyTrack?.url;
  const saysState = words.title === words.state || lines.includes(words.state);
  return (
    <div className={styles.words}>
      <p className={styles.title} data-step={titleStep(words.title)}>
        {url ? (
          <a className={styles.titleLink} href={url} target="_blank" rel="noopener noreferrer">
            {words.title}
          </a>
        ) : (
          words.title
        )}
      </p>
      {lines.map((line) => (
        <p key={line} className={styles.line} data-state={line === words.state || undefined}>
          {line}
        </p>
      ))}
      {session.source.kind === 'spotify' ? (
        <div className={styles.spotify}>
          <SpotifyMark session={session} full link={false} />
          {url ? (
            <a className={styles.listen} href={url} target="_blank" rel="noopener noreferrer">
              {intl.formatMessage({ id: 'playback.session.listenOnSpotify' })}
            </a>
          ) : null}
        </div>
      ) : null}
      {saysState ? null : <p className={vhStyles.visuallyHidden}>{words.state}</p>}
      {attachStop ? <div ref={attachStop} className={styles.stop} /> : null}
    </div>
  );
}
