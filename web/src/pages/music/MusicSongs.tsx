import { useState, type ReactNode } from 'react';
import { Button as RacButton, Collection, DropIndicator, GridList, GridListHeader, GridListItem, GridListSection, ListLayout, type Selection, useDragAndDrop, Virtualizer } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { useNavigate } from 'react-router';
import type { MusicSelection, MusicSong } from '../../api';
import {
  Button,
  FOLDER_WINDOW_THRESHOLD,
  formatClock,
  IconButton,
  pressPlay,
  RowContent,
  RowContents,
  RowMenu,
  type RowMenuItem,
  SONG_ROW_HEIGHT,
  SongRow,
} from '../../components';
import { useLatest } from '../../hooks/useTimers';
import { CheckIcon } from '../../icons';
import { CloseIcon, PlayIcon } from '../../icons/controls';
import { GripVerticalIcon } from '../../icons/queue';
import { HeartIcon } from '../../icons/library';
import type { MusicItem } from '../libraries/play';
import { End } from './End';
import styles from './Music.module.css';
import { useMusic } from './musicContext';
import { SelectionMenu } from './Tiles';
import { albumHref, artistHref, refOf, songKey, songLine } from './musicText';

const ROW_LAYOUT = { estimatedRowHeight: SONG_ROW_HEIGHT, estimatedHeadingHeight: 40 };

interface Disc {
  readonly id: string;
  readonly number: number;
  readonly songs: readonly MusicSong[];
}

/** The discs of an album in their order; none when it has only one. */
function discsOf(songs: readonly MusicSong[]): readonly Disc[] {
  const discs = new Map<number, MusicSong[]>();
  for (const song of songs) {
    const number = song.discNumber || 1;
    const held = discs.get(number);
    if (held) held.push(song);
    else discs.set(number, [song]);
  }
  return discs.size > 1 ? [...discs].map(([number, each]) => ({ id: `disc-${number}`, number, songs: each })) : [];
}

export interface MusicSongsProps {
  readonly 'aria-label': string;
  readonly songs: readonly MusicSong[];
  /** What the list shows: a pressed song starts, and the others follow in this order. */
  readonly selection: MusicSelection;
  /** An album: numbers in place of the covers, and no word on the album. */
  readonly isAlbum?: boolean;
  /** Whether the artist is said (an album of one artist says it above). */
  readonly showsArtist?: boolean;
  /** More entries for the menu of a song. */
  readonly extra?: (song: MusicSong, index: number) => readonly (RowMenuItem & { readonly onPress: () => void })[];
  readonly onEnd?: () => void;
  /** Above the list, for example how many songs there are; the bar of the chosen songs takes its place. */
  readonly head?: ReactNode;
  /** The songs can be dragged to another place in the list. */
  readonly onMove?: ((from: number, to: number) => void) | undefined;
}

/** So many songs a request takes (`MusicSelection.songs`). */
const MOST_CHOSEN = 500;

/** Songs from the index as rows that play, each with a heart and a menu. */
export function MusicSongs({ 'aria-label': label, songs, selection, isAlbum = false, showsArtist = true, extra, onEnd, head, onMove }: MusicSongsProps) {
  const intl = useIntl();
  const navigate = useNavigate();
  const music = useMusic();
  const itemOf = (song: MusicSong): MusicItem => ({ kind: 'music', name: song.title, artist: song.artist || undefined, selection, startAt: refOf(song) });
  const alone = (song: MusicSong): MusicItem => ({ kind: 'music', name: song.title, selection: { view: 'songs', songs: [refOf(song)] } });
  const playOf = (song: MusicSong) => music.play.playAction(itemOf(song));
  const latest = useLatest(playOf);
  // Null: songs play when they are pressed. A set: a press chooses them.
  const [chosen, setChosen] = useState<ReadonlySet<string> | null>(null);
  const choose = (keys: Selection) => setChosen(new Set((keys === 'all' ? songs.map(songKey) : [...keys].map(String)).slice(0, MOST_CHOSEN)));
  const isChoosing = chosen !== null;

  const { dragAndDropHooks } = useDragAndDrop({
    isDisabled: !onMove || isChoosing,
    getItems: (keys) => [...keys].map((key) => ({ 'text/plain': String(key) })),
    getAllowedDropOperations: () => ['move'],
    getDropOperation: (target) => (target.type === 'item' && target.dropPosition !== 'on' ? 'move' : 'cancel'),
    onReorder({ keys, target }) {
      const place = (key: unknown) => songs.findIndex((song) => songKey(song) === key);
      const from = place([...keys][0]);
      const beside = place(target.key) + (target.dropPosition === 'after' ? 1 : 0);
      const to = beside > from ? beside - 1 : beside;
      if (from >= 0 && to !== from) onMove?.(from, to);
    },
    renderDropIndicator: (target) => (
      <DropIndicator target={target} className={styles.dropIndicator!}>
        <span />
      </DropIndicator>
    ),
  });

  const menuOf = (song: MusicSong): ReactNode => {
    const next = music.play.nextAction(alone(song));
    const append = music.play.appendAction(alone(song));
    const more = extra?.(song, songs.indexOf(song)) ?? [];
    const items: (RowMenuItem & { readonly onPress: () => void })[] = [
      ...(next ? [{ id: 'next', label: intl.formatMessage({ id: 'libraryPlay.playNext' }), isDisabled: Boolean(next.isDisabled), onPress: () => pressPlay(next) }] : []),
      ...(append ? [{ id: 'append', label: intl.formatMessage({ id: 'libraryPlay.addToQueue' }), isDisabled: Boolean(append.isDisabled), onPress: () => pressPlay(append) }] : []),
      { id: 'addTo', label: intl.formatMessage({ id: 'music.addTo.action' }), onPress: () => music.addTo({ view: 'songs', songs: [refOf(song)] }, song.title) },
      ...(!isAlbum && song.albumId ? [{ id: 'album', label: intl.formatMessage({ id: 'music.toAlbum' }), separatorBefore: true, onPress: () => void navigate(albumHref(song.albumId)) }] : []),
      ...(song.artist ? [{ id: 'artist', label: intl.formatMessage({ id: 'music.toArtist' }), separatorBefore: isAlbum || !song.albumId, onPress: () => void navigate(artistHref(song.artistId)) }] : []),
      ...(music.managed.has(song.libraryId) ? [{ id: 'correct', label: intl.formatMessage({ id: 'music.correct.action' }), separatorBefore: true, onPress: () => music.correct([song]) }] : []),
      { id: 'about', label: intl.formatMessage({ id: 'music.about.action' }), separatorBefore: !music.managed.has(song.libraryId), onPress: () => music.about(song) },
      { id: 'choose', label: intl.formatMessage({ id: 'music.choose' }), separatorBefore: true, onPress: () => setChosen(new Set([songKey(song)])) },
      // On a phone the handle takes the place of the heart.
      ...(onMove ? [{ id: 'heart', label: intl.formatMessage({ id: music.isFavourite(song) ? 'music.heart.remove' : 'music.choose.heart' }), onPress: () => music.setFavourite([song], !music.isFavourite(song)) }] : []),
      ...more,
    ];
    return (
      <RowMenu
        label={intl.formatMessage({ id: 'libraries.files.actions' }, { name: song.title })}
        items={items}
        onAction={(id) => items.find((item) => item.id === id)?.onPress()}
      />
    );
  };

  const row = (song: MusicSong) => {
    const isFavourite = music.isFavourite(song);
    const { current } = music;
    const isCurrent = current !== null && current.libraryId === song.libraryId && current.itemId === song.itemId;
    return (
      <SongRow
        isInGrid
        className={styles.songRow}
        libraryId={song.libraryId}
        entry={{
          itemId: song.itemId,
          name: song.title,
          type: 'file',
          title: song.title,
          artist: isAlbum ? (showsArtist ? song.artist : undefined) : song.artist || undefined,
          coverItemId: song.coverItemId,
        }}
        art={isChoosing ? <span className={styles.tick} data-on={chosen.has(songKey(song)) || undefined}><CheckIcon size="sm" /></span> : isAlbum ? <span className={styles.number}>{song.trackNumber || '·'}</span> : undefined}
        detail={
          <>
            {isAlbum ? null : <span className={styles.album}>{song.album}</span>}
            <span className={styles.time}>{song.durationMs ? formatClock(song.durationMs) : ''}</span>
          </>
        }
        play={isChoosing ? undefined : playOf(song)}
        isCurrent={isCurrent}
        sounds={music.sounds}
        actions={isChoosing ? undefined :
          <>
            <IconButton
              variant="quiet"
              tooltip=""
              className={styles.heart}
              aria-label={intl.formatMessage({ id: 'music.heart' }, { name: song.title })}
              aria-pressed={isFavourite}
              onPress={() => music.setFavourite([song], !isFavourite)}
            >
              <HeartIcon size="sm" />
            </IconButton>
            {menuOf(song)}
            {onMove ? (
              <RacButton slot="drag" className={styles.handle!} aria-label={intl.formatMessage({ id: 'libraries.files.dragHandle' }, { name: song.title })}>
                <GripVerticalIcon size="sm" />
              </RacButton>
            ) : null}
          </>
        }
      />
    );
  };
  const item = (song: MusicSong) => (
    <GridListItem id={songKey(song)} textValue={[song.title, songLine(song)].join(', ')} className={styles.song!} {...(isChoosing ? {} : { onAction: () => pressPlay(latest.current(song)) })}>
      <RowContent item={song} />
    </GridListItem>
  );
  const discs = isAlbum ? discsOf(songs) : [];
  const shared = {
    'aria-label': label,
    className: styles.songs!,
    keyboardNavigationBehavior: 'tab',
    // The rows draw what is chosen, and only what this list depends on makes them anew.
    dependencies: [chosen, onMove !== undefined],
    selectionMode: isChoosing ? 'multiple' : 'none',
    selectedKeys: chosen ?? [],
    onSelectionChange: choose,
  } as const;
  const list = discs.length > 0 ? (
    <GridList {...shared} items={discs}>
      {(disc) => (
        <GridListSection>
          <GridListHeader className={styles.disc!}>{intl.formatMessage({ id: 'music.disc' }, { number: disc.number })}</GridListHeader>
          <Collection items={disc.songs} dependencies={shared.dependencies}>
            {item}
          </Collection>
        </GridListSection>
      )}
    </GridList>
  ) : (
    <GridList {...shared} items={songs} {...(onMove ? { dragAndDropHooks } : {})}>
      {item}
    </GridList>
  );
  const picked = chosen ? songs.filter((song) => chosen.has(songKey(song))) : [];
  const text = intl.formatMessage({ id: 'music.chosen' }, { count: picked.length });
  const pickedItem: MusicItem = { kind: 'music', name: text, selection: { view: 'songs', songs: picked.map(refOf) } };
  const playPicked = music.play.playAction(pickedItem);
  const correctable = picked.length > 0 && picked.every((song) => music.managed.has(song.libraryId));
  return (
    <RowContents render={row}>
      {isChoosing ? (
        <div className={styles.chosenBar} role="group" aria-label={text}>
          <IconButton variant="quiet" aria-label={intl.formatMessage({ id: 'music.choose.end' })} onPress={() => setChosen(null)}>
            <CloseIcon size="sm" />
          </IconButton>
          <span className={styles.chosenCount} role="status">{text}</span>
          {picked.length > 0 ? (
            <>
              {playPicked ? (
                <Button variant="primary" isDisabled={Boolean(playPicked.isDisabled)} onPress={() => { pressPlay(playPicked); setChosen(null); }}>
                  <PlayIcon size="sm" />
                  {intl.formatMessage({ id: 'music.play' })}
                </Button>
              ) : null}
              <SelectionMenu
                name={text}
                selection={pickedItem.selection}
                more={[
                  { id: 'heart', label: intl.formatMessage({ id: 'music.choose.heart' }), separatorBefore: true },
                  ...(correctable ? [{ id: 'correct', label: intl.formatMessage({ id: 'music.correct.action' }) }] : []),
                  { id: 'all', label: intl.formatMessage({ id: 'music.choose.all' }), separatorBefore: true },
                ]}
                onMore={(id) => {
                  if (id === 'heart') music.setFavourite(picked, true);
                  else if (id === 'correct') music.correct(picked);
                  else choose('all');
                }}
              />
            </>
          ) : null}
        </div>
      ) : head}
      {songs.length >= FOLDER_WINDOW_THRESHOLD ? (
        <Virtualizer layout={ListLayout} layoutOptions={ROW_LAYOUT}>
          {list}
        </Virtualizer>
      ) : (
        list
      )}
      {onEnd ? <End onReached={onEnd} /> : null}
    </RowContents>
  );
}
