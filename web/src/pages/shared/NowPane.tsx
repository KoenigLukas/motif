import { useId, useMemo, useRef, type JSX } from 'react';
import { useIntl } from 'react-intl';
import { GridList, GridListItem, ListLayout, Virtualizer } from 'react-aria-components';
import { shownTitle, type PlaybackSession, type Queue, type QueueItem } from '../../api';
import { CoverImage, ErrorAlert, LevelMeter, Message, Pane, sessionCoverUrl, SkeletonBlock, SpotifyMark } from '../../components';
import { listRow, RowContent, RowContents, RowElement } from '../../components/RowContent';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { useLatest } from '../../hooks/useTimers';
import { useSessionLight } from '../../theme';
import { queueItemErrorText, queueText } from '../playback/fileQueueText';
import { OriginSymbol } from '../playback/OriginSymbol';
import { originNameOf } from '../playback/originNames';
import { sessionWave } from '../playback/playbackPresentation';
import { useChosenPlayback } from '../playback/player/ChosenPlayback';
import { playbackWords } from '../playback/player/PlaybackBarSong';
import { SessionCover } from './SessionCover';
import { useCurrentRowInView, useSessionQueue, type SessionQueue } from './useSessionQueue';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './NowPane.module.css';

/** From this width the pane stands beside a page. */
export const NOW_PANE_QUERY = '(min-width: 1181px)';

/** As QueueList: from this many songs only the rows in view are in the page. */
const WINDOWED_FROM = 60;
const ROW_LAYOUT = { estimatedRowHeight: 56, gap: 4 };

/** The states of a row that decide how it is built. */
const PLAYABLE = 1;

/** Every song in order, the current one marked; a press plays one. Editing is on Playing, with QueueList. */
function Songs({ queue, songs, sounds }: { readonly queue: Queue; readonly songs: SessionQueue; readonly sounds: boolean }) {
  const intl = useIntl();
  const boxRef = useRef<HTMLDivElement>(null);
  const { currentPosition } = songs;
  useCurrentRowInView(boxRef, currentPosition);
  const { items } = queue;
  const total = items.length;
  const canPlay = songs.play !== null || songs.isPending;
  const play = useLatest(songs.play);
  const rows = useMemo(
    () => items.map((item) => listRow(item, canPlay && item.position !== currentPosition ? PLAYABLE : 0)),
    [items, canPlay, currentPosition],
  );
  const errorOf = (item: QueueItem) => (item.error ? queueItemErrorText(intl, item.error) : null);
  const contentOf = (item: QueueItem) => {
    const skipped = errorOf(item);
    return (
      <>
        <CoverImage libraryId={item.libraryId} itemId={item.coverItemId} size={40} />
        <span className={styles.songWords}>
          <span className={styles.songTitle}>{shownTitle(item.title, item.fileName)}</span>
          {item.artist ? <span className={styles.songLine}>{item.artist}</span> : null}
          {skipped ? <span className={styles.songLine}>{skipped}</span> : null}
        </span>
        {item.position === currentPosition && sounds ? <LevelMeter className={styles.mark} /> : null}
      </>
    );
  };
  const attributesOf = (item: QueueItem) => {
    const current = item.position === currentPosition;
    const place = { name: shownTitle(item.title, item.fileName), position: item.position + 1, total };
    const label = current
      ? intl.formatMessage({ id: 'components.queue.fileLabel' }, { ...place, state: intl.formatMessage({ id: 'components.queue.now' }) })
      : intl.formatMessage({ id: 'components.queue.playedLabel' }, place);
    return {
      'aria-label': [label, errorOf(item)].filter(Boolean).join(', '),
      'aria-current': current ? ('true' as const) : undefined,
    };
  };
  const list = (
    <GridList aria-label={queueText(intl).QUEUE_HEADING} className={styles.list} items={rows}>
      {({ item, state }) => (
        <GridListItem
          id={item.position}
          textValue={shownTitle(item.title, item.fileName)}
          className={styles.song}
          onAction={state === PLAYABLE ? () => play.current?.(item.position) : undefined}
          // GridListItem filters aria-current.
          render={(props) => <RowElement {...(props as JSX.IntrinsicElements['div'])} item={item} />}
        >
          <RowContent item={item} />
        </GridListItem>
      )}
    </GridList>
  );
  return (
    <RowContents render={contentOf} attributes={attributesOf}>
      <div ref={boxRef} className={styles.songs} aria-busy={songs.isPending || undefined}>
        {total >= WINDOWED_FROM ? (
          <Virtualizer layout={ListLayout} layoutOptions={ROW_LAYOUT}>
            {list}
          </Virtualizer>
        ) : (
          list
        )}
      </div>
    </RowContents>
  );
}

function PlaybackPane({ session }: { readonly session: PlaybackSession }) {
  const intl = useIntl();
  const headingId = useId();
  const songs = useSessionQueue(session);
  const { light } = useSessionLight(session, sessionCoverUrl(session));
  const name = originNameOf(intl, session);
  const words = playbackWords(intl, session);
  const { queue, error, problem } = songs;
  const sounds = sessionWave(session) === 'moving';
  return (
    <Pane
      as="aside"
      light={light}
      low={!sounds}
      className={styles.pane}
      aria-label={intl.formatMessage({ id: 'player.pane.label' }, { name })}
    >
      <SessionCover session={session} moving={sounds} className={styles.cover} full />
      <div className={styles.words}>
        <p className={styles.place}>
          <OriginSymbol origin={session.origin} name={name} />
          <span>{name}</span>
        </p>
        <p className={styles.title}>{words.title}</p>
        {words.line ? <p className={styles.line}>{words.line}</p> : null}
        {words.showsState ? null : <span className={vhStyles.visuallyHidden}>{words.state}</span>}
        <SpotifyMark session={session} full />
      </div>
      {songs.hasQueue ? (
        <section className={styles.queue} aria-labelledby={headingId}>
          <h2 id={headingId} className={styles.heading}>{queueText(intl).QUEUE_HEADING}</h2>
          {problem ? (
            <Message variant={problem.variant} title={problem.title} body={problem.body} onDismiss={songs.dismissProblem} />
          ) : null}
          {queue ? (
            <Songs queue={queue} songs={songs} sounds={sounds} />
          ) : error ? (
            <ErrorAlert error={error} onRetry={songs.retry} fills />
          ) : (
            <div className={styles.loading}>
              <SkeletonBlock />
              <SkeletonBlock />
              <SkeletonBlock />
            </div>
          )}
        </section>
      ) : null}
    </Pane>
  );
}

/**
 * The chosen playback beside a page (FEAT-162, desktop): cover, place, song and the queue, which plays a
 * pressed song. Draws nothing, and reads nothing, while nothing is chosen or the window is narrower.
 */
export function NowPane() {
  const isWide = useMediaQuery(NOW_PANE_QUERY);
  const { chosen } = useChosenPlayback();
  return isWide && chosen ? <PlaybackPane key={chosen.id} session={chosen} /> : null;
}
