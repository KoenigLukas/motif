import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type MusicLyrics, type PlaybackSession, receivedAtOf } from '../../../api';
import { IconButton, useToast } from '../../../components';
import { joinClasses } from '../../../components/classNames';
import { isCalm } from '../../../hooks/useChosenInView';
import { LyricsIcon } from '../../../icons/library';
import { useSession } from '../../../session/SessionContext';
import { useCurrentSong } from '../../library-files/useCurrentSong';
import { playbackAbilities } from './PlaybackBarAbilities';
import { useFileControl } from './PlaybackBarFile';
import styles from './LyricsPlace.module.css';

/** After a scroll by hand the words stay where they are for this long. */
export const LYRICS_REST_MS = 4000;

/** The words of the song that plays; null: none, or not known yet. */
function useLyrics(libraryId: string | undefined, itemId: string | undefined): MusicLyrics | null {
  const { api } = useSession();
  const key = libraryId === undefined || itemId === undefined ? null : `${libraryId}|${itemId}`;
  const [read, setRead] = useState<{ readonly key: string; readonly lyrics: MusicLyrics } | null>(null);
  useEffect(() => {
    if (!api || key === null || libraryId === undefined || itemId === undefined) return undefined;
    const abort = new AbortController();
    void callApi(() => api.client.GET('/music/lyrics', { params: { query: { libraryId, itemId } }, signal: abort.signal })).then((result) => {
      // Without an answer there is no key for them: nothing is missing that was promised.
      if (result.ok && !abort.signal.aborted) setRead({ key, lyrics: result.data });
    });
    return () => abort.abort();
  }, [api, key, libraryId, itemId]);
  return read !== null && read.key === key && read.lyrics.lines.length > 0 ? read.lyrics : null;
}

/** The place of the line sung now, -1 before the first one. A timer waits for the next line, so nothing ticks in between. */
function useLineNow(session: PlaybackSession, { timed, lines }: MusicLyrics): number {
  const from = session.file?.mediaPositionMs ?? 0;
  const at = receivedAtOf(session);
  const isMoving = session.lifecycle === 'active' && session.sourceStatus === 'connected';
  const [now, setNow] = useState(-1);
  useEffect(() => {
    if (!timed) return undefined;
    let timer: number | undefined;
    const follow = () => {
      const position = from + (isMoving && at !== undefined ? Math.max(0, Date.now() - at) : 0);
      const next = lines.findIndex((line) => (line.atMs ?? 0) > position);
      setNow((next === -1 ? lines.length : next) - 1);
      if (isMoving && next !== -1) timer = window.setTimeout(follow, Math.max(20, (lines[next]?.atMs ?? 0) - position));
    };
    timer = window.setTimeout(follow, 0);
    return () => window.clearTimeout(timer);
  }, [timed, lines, from, at, isMoving]);
  return now;
}

function Lyrics({ session, lyrics, name }: { readonly session: PlaybackSession; readonly lyrics: MusicLyrics; readonly name: string }) {
  const intl = useIntl();
  const { addToast } = useToast();
  const now = useLineNow(session, lyrics);
  const box = useRef<HTMLDivElement>(null);
  const isPlaced = useRef(false);
  const restsUntil = useRef(0);
  const rest = () => {
    restsUntil.current = Date.now() + LYRICS_REST_MS;
  };

  useLayoutEffect(() => {
    const place = box.current;
    const line = place?.querySelector<HTMLElement>(`[data-line="${Math.max(0, now)}"]`);
    if (!place || !line || !lyrics.timed || Date.now() < restsUntil.current) return;
    const top = line.offsetTop - (place.clientHeight - line.offsetHeight) * 0.4;
    if (isPlaced.current && !isCalm()) place.scrollTo({ top, behavior: 'smooth' });
    else place.scrollTop = top;
    if (now >= 0) isPlaced.current = true;
  }, [now, lyrics]);

  const { error, seek } = useFileControl(session);
  useEffect(() => {
    if (error) addToast({ variant: error.kind === 'unconfirmed' ? 'warning' : 'danger', title: error.text });
  }, [error, addToast]);
  const canSeek = lyrics.timed && playbackAbilities(session).seek && error?.kind !== 'removed';
  const singFrom = (positionMs: number) => {
    restsUntil.current = 0;
    void seek(positionMs);
  };

  return (
    // A box that scrolls takes the focus, so that the arrow keys scroll it; what it listens to only delays the following.
    // eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
    <div
      ref={box}
      className={styles.lyrics}
      role="region"
      aria-label={intl.formatMessage({ id: 'playback.lyrics.label' }, { name })}
      // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
      tabIndex={0}
      data-timed={lyrics.timed || undefined}
      onWheel={rest}
      onTouchMove={rest}
      onKeyDown={rest}
    >
      <ol className={styles.lines}>
        {lyrics.lines.map(({ text, atMs }, index) => (
          <li key={index} className={styles.line} data-line={index} data-now={index === now || undefined} data-sung={index < now || undefined} aria-current={index === now || undefined}>
            {canSeek && atMs !== undefined ? (
              <button type="button" tabIndex={-1} onClick={() => singFrom(atMs)}>
                {text || <Pause />}
              </button>
            ) : (
              text || <Pause />
            )}
          </li>
        ))}
      </ol>
      {lyrics.source === 'lrclib' ? <p className={styles.source}>{intl.formatMessage({ id: 'playback.lyrics.source' })}</p> : null}
    </div>
  );
}

/** A line without words. */
function Pause() {
  const intl = useIntl();
  return <span role="img" aria-label={intl.formatMessage({ id: 'playback.lyrics.pause' })}>♪</span>;
}

/**
 * The place of the cover on Playing. A song with words has a key on its cover; pressed, the words take the place of
 * the cover and follow the song, and a pressed line is played. The choice stays for the next songs.
 */
export function LyricsPlace({ session, className, children }: {
  readonly session: PlaybackSession | undefined;
  /** What gives the place its size, where the cover does not fill it itself. */
  readonly className?: string | undefined;
  readonly children: ReactNode;
}) {
  const intl = useIntl();
  const song = useCurrentSong(session, true);
  const lyrics = useLyrics(song?.libraryId, song?.itemId);
  const [isOpen, setIsOpen] = useState(false);
  const label = intl.formatMessage({ id: isOpen ? 'playback.lyrics.hide' : 'playback.lyrics.show' });
  const shown = useMemo(() => (isOpen ? lyrics : null), [isOpen, lyrics]);
  return (
    <div className={joinClasses(styles.place, className)} data-open={shown !== null || undefined} data-fills={className === undefined || undefined}>
      {shown !== null && session && song ? <Lyrics key={`${song.libraryId}|${song.itemId}`} session={session} lyrics={shown} name={song.title ?? song.fileName} /> : children}
      <span className={styles.corner}>
        {lyrics !== null ? (
          <IconButton variant="quiet" aria-label={label} aria-pressed={isOpen} onPress={() => setIsOpen(!isOpen)}>
            <LyricsIcon size="md" />
          </IconButton>
        ) : null}
      </span>
    </div>
  );
}
