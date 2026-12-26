import type { ReactNode } from 'react';
import { GridList, GridListItem, ListLayout, Virtualizer } from 'react-aria-components';
import { type LibraryEntry, shownTitle } from '../../api';
import { FOLDER_WINDOW_THRESHOLD, type PlayAction, SONG_ROW_HEIGHT, SongRow } from '../../components';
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
}

/** The songs of the open folder, scrolling with the page. From 60 on only the rows near the window are in it. */
export function SongList({ 'aria-label': label, libraryId, songs, play, menu, currentId }: SongListProps) {
  const list = (
    <GridList
      aria-label={label}
      className={styles.songs}
      // The menu is reached with Tab; the arrows move between the songs.
      keyboardNavigationBehavior="tab"
      items={songs.map((song) => ({ ...song, id: song.itemId }))}
      dependencies={[libraryId, play, menu, currentId]}
    >
      {(song) => {
        const action = song.supported === false ? undefined : play(song);
        return (
          <GridListItem
            id={song.id}
            textValue={shownTitle(song.title, song.name)}
            className={styles.song!}
            {...(action ? { onAction: () => (action.isDisabled || action.isPending ? undefined : action.onPress()) } : {})}
          >
            <SongRow isInGrid libraryId={libraryId} entry={song} play={action} actions={menu(song)} isCurrent={song.itemId === currentId} />
          </GridListItem>
        );
      }}
    </GridList>
  );
  return songs.length >= FOLDER_WINDOW_THRESHOLD ? (
    <Virtualizer layout={ListLayout} layoutOptions={ROW_LAYOUT}>
      {list}
    </Virtualizer>
  ) : (
    list
  );
}
