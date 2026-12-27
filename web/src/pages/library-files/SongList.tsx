import type { ReactNode } from 'react';
import { GridList, GridListItem, ListLayout, Virtualizer } from 'react-aria-components';
import { type LibraryEntry, shownTitle } from '../../api';
import { FOLDER_WINDOW_THRESHOLD, type PlayAction, RowContent, RowContents, SONG_ROW_HEIGHT, SongRow } from '../../components';
import { useLatest } from '../../hooks/useTimers';
import styles from './LibraryFiles.module.css';

const ROW_LAYOUT = { estimatedRowHeight: SONG_ROW_HEIGHT };

export interface SongListProps {
  readonly 'aria-label': string;
  readonly libraryId: string;
  readonly songs: readonly LibraryEntry[];
  readonly play: (song: LibraryEntry) => PlayAction | undefined;
  readonly menu: (song: LibraryEntry) => ReactNode;
  /** The song that plays in the chosen place. */
  readonly currentId: string | null;
  /** The current song is heard now, not paused. */
  readonly sounds: boolean;
}

function press(action: PlayAction | undefined): void {
  if (action && !action.isDisabled && !action.isPending) action.onPress();
}

/** The songs of the open folder, scrolling with the page. From 60 on only the rows near the window are in it. */
export function SongList({ 'aria-label': label, libraryId, songs, play, menu, currentId, sounds }: SongListProps) {
  const latest = useLatest(play);
  // Songs that can play all do or none does: it depends on the place (`useLibraryPlay`).
  const canPlay = songs.some((song) => song.supported !== false && play(song) !== undefined);
  const list = (
    <GridList
      aria-label={label}
      className={styles.songs}
      // The menu is reached with Tab; the arrows move between the songs.
      keyboardNavigationBehavior="tab"
      // The list keeps a row as long as its song is the same object; what a row shows comes from RowContents.
      items={songs}
      dependencies={[canPlay]}
    >
      {(song) => (
        <GridListItem
          id={song.itemId}
          textValue={shownTitle(song.title, song.name)}
          className={styles.song!}
          {...(canPlay && song.supported !== false ? { onAction: () => press(latest.current(song)) } : {})}
        >
          <RowContent item={song} />
        </GridListItem>
      )}
    </GridList>
  );
  const row = (song: LibraryEntry) => (
    <SongRow
      isInGrid
      libraryId={libraryId}
      entry={song}
      play={song.supported === false ? undefined : play(song)}
      actions={menu(song)}
      isCurrent={song.itemId === currentId}
      sounds={sounds}
    />
  );
  return (
    <RowContents render={row}>
      {songs.length >= FOLDER_WINDOW_THRESHOLD ? (
        <Virtualizer layout={ListLayout} layoutOptions={ROW_LAYOUT}>
          {list}
        </Virtualizer>
      ) : (
        list
      )}
    </RowContents>
  );
}
