import { useIntl } from 'react-intl';
import type { PlaybackSession } from '../../../api';
import { sessionTrack } from '../sessionText';
import { playbackWords } from './PlaybackBarSong';
import vhStyles from '../../../components/visuallyHidden.module.css';
import styles from './PlayerWords.module.css';

/** The steps of the title's size: a long title is drawn smaller, never cut. */
function titleStep(title: string): 'short' | 'long' | 'longest' {
  return title.length > 64 ? 'longest' : title.length > 32 ? 'long' : 'short';
}

/** The song of a playback on Playing: the whole title, the artist, and a state that nothing else shows. */
export function PlayerWords({ session }: { readonly session: PlaybackSession }) {
  const intl = useIntl();
  const words = playbackWords(intl, session);
  const track = sessionTrack(session);
  const lines = [track?.title ? track.artist : null, words.line].filter(
    (line, index, all): line is string => Boolean(line) && all.indexOf(line) === index,
  );
  const saysState = words.title === words.state || lines.includes(words.state);
  return (
    <div className={styles.words}>
      <p className={styles.title} data-step={titleStep(words.title)}>
        {words.title}
      </p>
      {lines.map((line) => (
        <p key={line} className={styles.line} data-state={line === words.state || undefined}>
          {line}
        </p>
      ))}
      {saysState ? null : <p className={vhStyles.visuallyHidden}>{words.state}</p>}
    </div>
  );
}
