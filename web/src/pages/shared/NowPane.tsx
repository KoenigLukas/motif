import { useId, useRef } from 'react';
import { useIntl } from 'react-intl';
import { GridList, GridListItem, ListLayout, Virtualizer } from 'react-aria-components';
import { shownTitle, type PlaybackSession, type Queue } from '../../api';
import { Alert, CoverImage, ErrorAlert, LevelMeter, Pane, sessionCoverUrl, SkeletonBlock } from '../../components';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { useSessionLight } from '../../theme';
import { queueItemErrorText, queueText } from '../playback/fileQueueText';
import { OriginSymbol } from '../playback/OriginSymbol';
import { originNameOf } from '../playback/originNames';
import { sessionWave } from '../playback/playbackPresentation';
import { useChosenPlayback } from '../playback/player/ChosenPlayback';
import { PlaybackLevelMark, playbackWords } from '../playback/player/PlaybackBarSong';
import { SessionCover } from './SessionCover';
import { useCurrentRowInView, useSessionQueue, type SessionQueue } from './useSessionQueue';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './NowPane.module.css';

/** From this width the pane stands beside a page. */
export const NOW_PANE_QUERY = '(min-width: 1181px)';

/** As QueueList: from this many songs only the rows in view are in the page. */
const WINDOWED_FROM = 60;
const ROW_LAYOUT = { estimatedRowHeight: 56, gap: 4 };

/** Every song in order, the current one marked; a press plays one. Editing is on Playing, with QueueList. */
function Songs({ queue, songs, sounds }: { readonly queue: Queue; readonly songs: SessionQueue; readonly sounds: boolean }) {
  const intl = useIntl();
  const boxRef = useRef<HTMLDivElement>(null);
  const { currentPosition, play } = songs;
  useCurrentRowInView(boxRef, currentPosition);
  const total = queue.items.length;
  const list = (
    <GridList
      aria-label={queueText(intl).QUEUE_HEADING}
      className={styles.list}
      // New objects on every render, so no row is served from the collection's cache.
      items={queue.items.map((item) => ({ ...item }))}
    >
      {(item) => {
        const current = item.position === currentPosition;
        const name = shownTitle(item.title, item.fileName);
        const skipped = item.error ? queueItemErrorText(intl, item.error) : null;
        const place = { name, position: item.position + 1, total };
        const label = current
          ? intl.formatMessage({ id: 'components.queue.fileLabel' }, { ...place, state: intl.formatMessage({ id: 'components.queue.now' }) })
          : intl.formatMessage({ id: 'components.queue.playedLabel' }, place);
        return (
          <GridListItem
            id={item.position}
            textValue={name}
            aria-label={[label, skipped].filter(Boolean).join(', ')}
            className={styles.song}
            onAction={!current && play ? () => play(item.position) : undefined}
            // GridListItem filters aria-current.
            render={(props) => (
              <div {...(props as React.JSX.IntrinsicElements['div'])} aria-current={current ? 'true' : undefined} />
            )}
          >
            <CoverImage libraryId={item.libraryId} itemId={item.coverItemId} size={40} />
            <span className={styles.songWords}>
              <span className={styles.songTitle}>{name}</span>
              {item.artist ? <span className={styles.songLine}>{item.artist}</span> : null}
              {skipped ? <span className={styles.songLine}>{skipped}</span> : null}
            </span>
            {current ? <LevelMeter active={sounds} className={styles.mark} /> : null}
          </GridListItem>
        );
      }}
    </GridList>
  );
  return (
    <div ref={boxRef} className={styles.songs} aria-busy={songs.isPending || undefined}>
      {total >= WINDOWED_FROM ? (
        <Virtualizer layout={ListLayout} layoutOptions={ROW_LAYOUT}>
          {list}
        </Virtualizer>
      ) : (
        list
      )}
    </div>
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
          <PlaybackLevelMark session={session} />
        </p>
        <p className={styles.title}>{words.title}</p>
        {words.line ? <p className={styles.line}>{words.line}</p> : null}
        {words.showsState ? null : <span className={vhStyles.visuallyHidden}>{words.state}</span>}
      </div>
      {songs.hasQueue ? (
        <section className={styles.queue} aria-labelledby={headingId}>
          <h2 id={headingId} className={styles.heading}>{queueText(intl).QUEUE_HEADING}</h2>
          {problem ? (
            <Alert variant={problem.variant} title={problem.title} body={problem.body} onDismiss={songs.dismissProblem} />
          ) : null}
          {queue ? (
            <Songs queue={queue} songs={songs} sounds={sounds} />
          ) : error ? (
            <ErrorAlert error={error} onRetry={songs.retry} />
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
