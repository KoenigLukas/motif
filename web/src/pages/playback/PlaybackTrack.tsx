import type { PlaybackSummary } from '../../api';
import { joinClasses } from '../../components/classNames';
import { useSession } from '../../session/SessionContext';
import { sessionTrack, trackLine } from './sessionText';
import styles from './PlaybackTrack.module.css';

/**
 * What a room, speaker group or speaker plays, wherever it is shown as playing (ADR 0119): the song of the
 * session it is part of (`sessionTrack`), also when that session started on another target. Nothing is drawn
 * without a song, as for a phone that names none.
 */
export function PlaybackTrack({ playback, className }: { readonly playback: PlaybackSummary; readonly className?: string }) {
  const { sessions } = useSession();
  const session = playback.sessionId ? sessions.find((candidate) => candidate.id === playback.sessionId) : undefined;
  const song = session ? sessionTrack(session) : null;
  if (!song) {
    return null;
  }
  const track = trackLine(song);
  return (
    <p className={joinClasses(styles.track, className)} title={track}>
      {track}
    </p>
  );
}
