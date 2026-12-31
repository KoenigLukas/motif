import { useEffect, useId, useMemo, useState, type ReactNode } from 'react';
import { Button as RacButton, GridList, GridListItem, ListLayout, Virtualizer, type Key } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { searchText, type LibrarySort } from '../api';
import { shownTitle } from '../api/entryName';
import { CheckIcon } from '../icons/library';
import { Button } from './Button';
import { EntityIcon } from './EntityIcon';
import { FilterField } from './FilterField';
import { FolderGrid } from './FolderGrid';
import { SkeletonBlock, SkeletonList } from './Skeleton';
import { SONG_ROW_HEIGHT, SongRow } from './SongRow';
import { SortSelect } from './SortSelect';
import { joinClasses } from './classNames';
import styles from './LibraryBrowser.module.css';
import vhStyles from './visuallyHidden.module.css';

/** Entry of a folder listing: the item of `browseLibrary`'s `LibraryFolder.entries`. */
export interface LibraryEntryItem {
  itemId: string;
  name: string;
  type: 'folder' | 'file';
  /** Files only; absent is treated as supported (browse-library BL-6). */
  supported?: boolean;
  /** The announced cover (FR-AUDIO-021); absent: no cover is requested. */
  coverItemId?: string;
  /** Files only: the title tag, shown in place of the name (D-228); absent: the name is shown. */
  title?: string;
  /** Files only: the artist tag (D-228). */
  artist?: string;
  /** Where the cover is, in a list of songs from several libraries. */
  libraryId?: string;
}

export type LibraryBrowserMode = 'start' | 'preview' | 'append';

/** Folder listings of this many entries or more get the filter field (browse-library BL-13). */
export const LIBRARY_FILTER_THRESHOLD = 30;

/** From this many songs on only the rows near the visible part are in the page. */
const SONG_WINDOW_THRESHOLD = 60;
const SONG_GAP = 2;

export interface LibraryBrowserProps {
  /** `start`: choose what plays (play sheet); `append`: choose what to add; `preview`: no choice (admin). */
  mode: LibraryBrowserMode;
  libraryId: string;
  /** The open folder, or the library at its root. */
  name: string;
  /** Stands for the open folder, the same one when the reader comes back up to it; by default its name. */
  place?: unknown;
  isRoot: boolean;
  /** Entries of the open folder in server order. Absent while the first load runs. */
  entries?: readonly LibraryEntryItem[] | undefined;
  /** A load is running; with `entries` still set, the previous ones stay visible and dimmed. */
  isLoading?: boolean;
  /** What was chosen is being added: nothing can be chosen until that is done. */
  isBusy?: boolean;
  /** The chosen file. */
  selectedId?: string | null;
  /** The folder that is chosen, or on the way to what is chosen. */
  chosenFolderId?: string | null;
  onSelect?: (itemId: string | null) => void;
  onOpenFolder: (entry: LibraryEntryItem) => void;
  /** `start`: the choice of everything here, the whole folder or library. Absent: not offered. */
  whole?: { readonly isChosen: boolean; readonly onToggle: () => void } | undefined;
  /** Reports how many entries a filter leaves; null without one. */
  onFilter?: (shown: number | null) => void;
  /** Retry after a slow load. */
  onRetryLoad?: () => void;
  /** The folder to focus once it is in the grid: the one just left by going up (browse-library BL-5). */
  focusFolderId?: string | null;
  sort: LibrarySort;
  onSortChange: (sort: LibrarySort) => void;
}

function isPlayable(entry: LibraryEntryItem): boolean {
  return entry.type === 'file' && entry.supported !== false;
}

/**
 * What one folder of a library holds (browse-library): its folders as covers, its files as song rows, with
 * the sort, the filter from 30 entries and the states. The play sheet, the append dialog and the
 * administrator's preview share it. It fetches nothing and scrolls with what it lies in.
 */
export function LibraryBrowser({
  mode,
  libraryId,
  name,
  place = name,
  isRoot,
  entries,
  isLoading = false,
  isBusy = false,
  selectedId = null,
  chosenFolderId = null,
  onSelect,
  onOpenFolder,
  whole,
  onFilter,
  onRetryLoad,
  focusFolderId = null,
  sort,
  onSortChange,
}: LibraryBrowserProps) {
  const intl = useIntl();
  const countId = useId();
  // The folder whose entries are on screen: it stays while the next folder loads.
  const [loaded, setLoaded] = useState({ name, place });
  // What was typed in each folder: it is there again on the way back up.
  const [filters, setFilters] = useState<ReadonlyMap<unknown, string>>(new Map());
  const filter = filters.get(loaded.place) ?? '';
  const setFilter = (text: string) => setFilters((before) => new Map(before).set(loaded.place, text));
  // Goes up when the browser itself changes the filter, so its field begins anew.
  const [filterRound, setFilterRound] = useState(0);
  const clearFilter = () => {
    setFilter('');
    setFilterRound(filterRound + 1);
  };
  if (!isLoading && (loaded.name !== name || loaded.place !== place)) {
    setLoaded({ name, place });
    setFilterRound(filterRound + 1);
  }
  const listName = isLoading ? loaded.name : name;

  const all = useMemo(() => entries ?? [], [entries]);
  const hasFilter = all.length >= LIBRARY_FILTER_THRESHOLD;
  const query = hasFilter ? searchText(filter.trim()) : '';
  const shown = useMemo(
    () => (query === '' ? all : all.filter((entry) => [entry.name, entry.title ?? ''].some((text) => searchText(text).includes(query)))),
    [all, query],
  );
  const folders = useMemo(() => shown.filter((entry) => entry.type === 'folder'), [shown]);
  const songs = useMemo(() => shown.filter((entry) => entry.type === 'file'), [shown]);
  const folderCount = all.filter((entry) => entry.type === 'folder').length;
  const filtered = query === '' ? null : shown.length;
  useEffect(() => {
    onFilter?.(filtered);
  }, [filtered, onFilter]);

  if (entries === undefined) {
    return (
      <div className={styles.browser} aria-busy="true">
        <SkeletonList
          statusText={intl.formatMessage({ id: 'components.library.loading' }, { name })}
          rows={0}
          slowMessage={intl.formatMessage({ id: 'components.library.slow' })}
          {...(onRetryLoad ? { onRetry: onRetryLoad } : {})}
        />
        <CoverSkeleton />
      </div>
    );
  }

  const isDimmed = isLoading || isBusy;
  return (
    <div className={styles.browser} aria-busy={isDimmed || undefined} data-busy={isLoading || undefined}>
      {isDimmed ? (
        <p role="status" className={vhStyles.visuallyHidden}>
          {intl.formatMessage({ id: 'components.library.loading' }, { name })}
        </p>
      ) : null}
      {all.length > 0 && (whole || all.length > 1) ? (
        <div className={styles.tools}>
          {whole ? (
            <RacButton className={styles.whole} aria-pressed={whole.isChosen} isDisabled={isDimmed} onPress={whole.onToggle}>
              {whole.isChosen ? <CheckIcon size="sm" /> : <EntityIcon kind={isRoot ? 'library' : 'folder'} size="sm" />}
              {intl.formatMessage({ id: isRoot ? 'playback.files.wholeLibrary' : 'playback.files.wholeFolder' })}
            </RacButton>
          ) : null}
          {all.length > 1 ? <SortSelect value={sort} onChange={onSortChange} isDisabled={isDimmed} className={styles.sort} /> : null}
        </div>
      ) : null}
      {hasFilter ? (
        <FilterField
          key={filterRound}
          label={intl.formatMessage({ id: 'components.library.filterLabel' })}
          clearLabel={intl.formatMessage({ id: 'components.library.clearFilter' })}
          value={filter}
          onChange={setFilter}
          status={
            filtered === null ? undefined : intl.formatMessage({ id: 'components.library.filterStatus' }, { shown: filtered, total: all.length })
          }
        />
      ) : null}
      <p id={countId} className={vhStyles.visuallyHidden}>
        {intl.formatMessage({ id: 'components.library.count' }, { files: all.length - folderCount, folders: folderCount })}
      </p>
      {all.length === 0 ? (
        <Nothing
          text={intl.formatMessage({
            id: !isRoot ? 'components.library.emptyFolder' : mode === 'preview' ? 'components.library.emptyRootPreview' : 'components.library.emptyRoot',
          })}
        />
      ) : null}
      {filtered === 0 ? (
        <Nothing text={intl.formatMessage({ id: 'components.library.noMatch' })}>
          <Button variant="secondary" onPress={clearFilter}>
            {intl.formatMessage({ id: 'components.library.clearFilter' })}
          </Button>
        </Nothing>
      ) : null}
      {/* Covers of folders say by themselves where to go on (BL-10). */}
      {all.length > 0 && folderCount === 0 && !all.some(isPlayable) ? (
        <p className={styles.note}>{intl.formatMessage({ id: 'components.library.noSupported' })}</p>
      ) : null}
      {folders.length > 0 ? (
        <div className={joinClasses(styles.part, isDimmed && styles.dimmed)}>
          <FolderGrid
            aria-label={intl.formatMessage({ id: 'playback.files.folders' }, { name: listName })}
            libraryId={libraryId}
            folders={folders}
            onOpen={onOpenFolder}
            selectedId={chosenFolderId}
            focusItemId={focusFolderId}
          />
        </div>
      ) : null}
      {songs.length > 0 ? (
        <div className={joinClasses(styles.part, isDimmed && styles.dimmed)}>
          <SongGrid
            label={intl.formatMessage({ id: 'components.library.listLabel' }, { name: listName })}
            describedBy={countId}
            libraryId={libraryId}
            songs={songs}
            selectedId={selectedId}
            onSelect={mode === 'preview' || isBusy ? undefined : onSelect}
          />
        </div>
      ) : null}
    </div>
  );
}

/** Gray covers, while a folder opens for the first time. */
export function CoverSkeleton() {
  return (
    <div className={styles.ghosts} aria-hidden="true">
      {Array.from({ length: 6 }, (_, index) => (
        <span key={index} className={styles.ghost}>
          <SkeletonBlock ball={{ at: index, of: 6 }} className={styles.ghostCover} />
          <SkeletonBlock width="long" />
        </span>
      ))}
    </div>
  );
}

function Nothing({ text, children }: { readonly text: string; readonly children?: ReactNode }) {
  return (
    <div className={styles.nothing}>
      <EntityIcon kind="folder" size="lg" />
      <p>{text}</p>
      {children}
    </div>
  );
}

interface SongsProps {
  readonly label: string;
  readonly describedBy?: string;
  readonly libraryId?: string;
  readonly songs: readonly LibraryEntryItem[];
  readonly selectedId: string | null;
  /** Absent: the rows only show. */
  readonly onSelect: ((itemId: string | null) => void) | undefined;
}

/** The files of a folder or the songs of a playlist, at most one chosen. */
export function SongGrid({ label, describedBy, libraryId = '', songs, selectedId, onSelect }: SongsProps) {
  const intl = useIntl();
  const disabledKeys = useMemo(() => new Set<Key>(songs.filter((song) => !isPlayable(song)).map((song) => song.itemId)), [songs]);
  const list = (
    <GridList
      aria-label={label}
      {...(describedBy ? { 'aria-describedby': describedBy } : {})}
      className={styles.songs}
      // The list keeps a row as long as its song is the same object.
      items={songs}
      dependencies={[libraryId, selectedId]}
      selectionMode={onSelect ? 'single' : 'none'}
      selectionBehavior="toggle"
      escapeKeyBehavior="none"
      disabledBehavior="selection"
      disabledKeys={disabledKeys}
      selectedKeys={selectedId === null ? [] : [selectedId]}
      onSelectionChange={(keys) => {
        if (keys === 'all') return;
        const [first] = keys;
        onSelect?.(first === undefined ? null : String(first));
      }}
    >
      {(song) => {
        const isSelected = song.itemId === selectedId;
        const isUnsupported = !isPlayable(song);
        const title = shownTitle(song.title, song.name);
        return (
          <GridListItem
            id={song.itemId}
            textValue={title}
            aria-label={intl.formatMessage(
              { id: isSelected ? 'components.library.entrySelected' : 'components.library.entry' },
              { kind: intl.formatMessage({ id: isUnsupported ? 'components.library.kindUnsupported' : 'components.library.kindAudio' }), name: title },
            )}
            // GridListItem sets no aria-disabled of its own with disabledBehavior="selection". The window reuses
            // row elements and React does not own the attribute: a supported file would inherit it.
            ref={(row: HTMLDivElement | null) => {
              if (isUnsupported) row?.setAttribute('aria-disabled', 'true');
              else row?.removeAttribute('aria-disabled');
            }}
            className={joinClasses(styles.song, onSelect && !isUnsupported && styles.pick)}
          >
            <SongRow isInGrid libraryId={song.libraryId ?? libraryId} entry={song} actions={isSelected ? <CheckIcon className={styles.check} /> : undefined} />
          </GridListItem>
        );
      }}
    </GridList>
  );
  if (songs.length < SONG_WINDOW_THRESHOLD) return list;
  return (
    <Virtualizer layout={ListLayout} layoutOptions={{ estimatedRowHeight: SONG_ROW_HEIGHT, gap: SONG_GAP }}>
      {list}
    </Virtualizer>
  );
}
