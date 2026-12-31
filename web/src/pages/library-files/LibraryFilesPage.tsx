import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { useLocation, useNavigate, useParams, useSearchParams } from 'react-router';
import {
  callApi,
  type FolderCreator,
  type LibraryEntry,
  type LibrarySort,
  MAX_DROP_FILES,
  searchText,
  shownTitle,
  uploadDroppedFolders,
  type UploadQueue,
  type UploadTarget,
  useUploadQueue,
  useUploadsActive,
} from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  Button,
  ConfirmDialog,
  EmptyState,
  EntityIcon,
  ErrorAlert,
  FilterField,
  FolderGrid,
  Message,
  Pane,
  SkeletonBlock,
  type UploadDropZoneProps,
  useKeptPlace,
  useSegmentsFit,
  useToast,
} from '../../components';
import { LIBRARY_FILTER_THRESHOLD } from '../../components/LibraryBrowser';
import vhStyles from '../../components/visuallyHidden.module.css';
import { normalizeNetworkError } from '../../errors/catalogue';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { usePageTitle } from '../../hooks/usePageTitle';
import { PlayIcon } from '../../icons';
import { isPublishableLibrary, UnpublishedLibrary } from '../libraries';
import { type LibraryItem, PlaceChips, playsIn, storeLastLibrary, useLibraryPlay, usePlaces, canPlayFrom } from '../libraries/play';
import { NotFoundPage } from '../NotFoundPage';
import { useChosenPlayback, useSwitchPlayback } from '../playback/player/ChosenPlayback';
import { NowPane } from '../shared/NowPane';
import { DeleteEntryDialog } from './DeleteEntryDialog';
import { EntryList, type MoveVia } from './EntryList';
import { EntryMenu } from './EntryMenu';
import { FolderHeader, type UpperLevel } from './FolderHeader';
import { LibraryTabs } from '../music/LibraryTabs';
import { FolderPageSearch } from './LibrarySearch';
import { FolderTools, toolsMenuButton } from './FolderTools';
import { ReadOnlyMark } from './ReadOnlyMark';
import styles from './LibraryFiles.module.css';
import { LibraryUploads } from './LibraryUploads';
import { LoadingTiles } from './LoadingTiles';
import { NewFolderDialog } from './NewFolderDialog';
import { RemoveCoverDialog } from './RemoveCoverDialog';
import { groupRange, stepEntry } from './reorder';
import { allLibrariesHref, LibrarySwitch, SortSwitch } from './Segments';
import { SongList } from './SongList';
import { sessionWave } from '../playback/playbackPresentation';
import { useCurrentSong } from './useCurrentSong';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { useFolderListing } from './useFolderListing';
import { useLateNotice } from '../shared/useLateNotice';
import { useFolderOrder } from './useFolderOrder';
import { useFolderTrail } from './useFolderTrail';
import { useLibraryList } from './useLibraryList';
import { usePacedReread } from './usePacedReread';
import { useUploadLeaveGuard } from './useUploadLeaveGuard';

type FocusTarget =
  | { readonly kind: 'actions'; readonly id: string }
  | { readonly kind: 'handle'; readonly id: string }
  | { readonly kind: 'upload' };

/**
 * Focuses the element `find` returns. The rows of the grid list appear a moment after the data
 * does, so it looks again for about half a second before it gives up.
 */
function focusWhenPresent(find: () => HTMLElement | null, tries = 30): void {
  const element = find();
  if (element) {
    element.focus();
  } else if (tries > 0) {
    window.setTimeout(() => focusWhenPresent(find, tries - 1), 16);
  }
}

/** On a phone, up to this many songs are an album whose order needs no choice. */
const SHORT_ALBUM = 20;

const NO_ENTRIES: readonly LibraryEntry[] = [];

const countOf = (entries: readonly LibraryEntry[], type: LibraryEntry['type']) => entries.filter((entry) => entry.type === type).length;

/**
 * /libraries/:libraryId?folder=&sort= (LF-2 to LF-16, D-244): the open folder of a library, its folders as
 * covers and its songs, started in the chosen place. Who manages the library has tools beside the heading, a menu
 * on every entry and "Arrange"; the rights and `canUpload` of `listLibraries` decide that, never the role.
 * No Use reads "Page not found".
 */
export function LibraryFilesPage() {
  const intl = useIntl();
  const navigate = useNavigate();
  const location = useLocation();
  const { addToast } = useToast();
  const { libraryId = '' } = useParams();
  const [search, setSearch] = useSearchParams();
  const folderId = search.get('folder');
  // LF-5a: the sort is per viewer, kept in the address (`?sort=name`) and not saved on the server.
  const sortParam = search.get('sort');
  const sort: LibrarySort = sortParam === 'name' || sortParam === 'newest' ? sortParam : 'default';
  const { me, sessions, refreshMe, endLocalSession, api } = useSession();
  // The width at which the head of the folder and the row of places change too (FolderHeader.module.css).
  const isPhone = useMediaQuery('(max-width: 700px)');
  const libraries = useLibraryList();
  const listing = useFolderListing(libraryId, folderId, sort);
  const [status, setStatus] = useState('');
  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [resetOpen, setResetOpen] = useState(false);
  const [resetPending, setResetPending] = useState(false);
  const [resetError, setResetError] = useState<{ message: string; details?: string } | null>(null);
  const [deleting, setDeleting] = useState<LibraryEntry | null>(null);
  const [removingCover, setRemovingCover] = useState(false);
  const focusTarget = useRef<FocusTarget | null>(null);
  const { focusAfterDialog } = useFocusHelpers();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const songsId = useId();

  // What belongs to one folder only, and the folder just left: on the way up the focus lands on it.
  const scope = `${libraryId}|${folderId ?? ''}`;
  const kept = useKeptPlace();
  const [view, setView] = useState<{
    readonly scope: string;
    readonly folderId: string | null;
    readonly filter: string;
    /** Goes up when the page itself empties the filter, so its field begins anew. */
    readonly filterRound: number;
    readonly isArranging: boolean;
    readonly focusFolder: string | null;
  }>(() => ({ scope, folderId, filter: kept.read().query, filterRound: 0, isArranging: false, focusFolder: null }));
  if (view.scope !== scope) {
    setView({ scope, folderId, filter: kept.read().query, filterRound: view.filterRound + 1, isArranging: false, focusFolder: view.folderId });
    // What was said about one library says nothing about another one.
    if (!view.scope.startsWith(`${libraryId}|`)) setStatus('');
  }

  useEffect(() => kept.keep({ query: view.filter }), [kept, view.filter]);

  const { refresh: refreshLibraries } = libraries;
  const { refresh: refreshListing, replace: replaceListing } = listing;
  const library = libraries.state.status === 'ready' ? libraries.state.data.find((l) => l.id === libraryId) : undefined;
  const canManage = Boolean(library?.rights.manage);
  const canWrite = canManage && Boolean(library?.canUpload);
  const readFolder = listing.state.status === 'ready' ? listing.state.folder : null;
  const reload = (rightsChanged: boolean) => {
    if (rightsChanged) {
      void refreshMe();
    }
    void refreshLibraries();
    void refreshListing();
  };
  const late = useLateNotice();
  const order = useFolderOrder({ libraryId, folderId, sort, folder: readFolder, replace: replaceListing, onReload: reload });
  const { folder } = order;
  const crumbs = useFolderTrail(libraryId, folder, folderId);
  // The move last sent, so the E10 alert's Retry can send it again.
  const [lastMove, setLastMove] = useState<{ next: readonly LibraryEntry[]; movedId: string; via: MoveVia } | null>(null);
  // Reorder controls need Manage, the Default sort asked for and the rows of that sort on screen.
  const canReorder = canManage && sort === 'default' && folder?.sort === 'default';
  const canReset = canReorder && folder?.order === 'custom';
  // The rows shown carry another sort than the one asked for: the sort read is in flight, or it failed (then the alert has Retry and the selector stays usable).
  const sortMismatch = folder !== null && folder.sort !== sort;
  const sortReadFailed = sortMismatch && listing.readFailure?.sort === sort;

  const showStored = usePacedReread(refreshListing);
  const queue: UploadQueue = useUploadQueue({
    uploadOptions: {
      onSessionEnded: () => endLocalSession('session_ended'),
      refresh: api?.refreshSingleFlight,
      wasRenewedSince: api?.wasRenewedSince,
    },
    onUploaded: showStored,
    onFailed: (_item, failure) => {
      if (failure.kind !== 'api' || failure.error.kind === 'network') {
        return;
      }
      const code = failure.error.code;
      if (code === 'forbidden' || code === 'not_found') {
        // E9: the remaining rows would fail the same way; they say why.
        queue.cancelAll('rightsLost');
      }
      if (code === 'forbidden') {
        void refreshMe();
        void refreshLibraries();
      } else if (code === 'library_read_only' || code === 'library_unavailable') {
        void refreshLibraries();
      } else if (code === 'not_found') {
        void refreshListing();
      }
    },
  });
  const { cancelAll } = queue;
  const leaveQuestion = useUploadLeaveGuard(useUploadsActive(queue), cancelAll);

  // LF-16: lost Manage removes the controls in place, stops the running and waiting uploads (they
  // could only fail with E9) and says so politely: the rows carry the E9 text, the status line
  // the sentence.
  const managed = useRef<string | null>(null);
  useEffect(() => {
    if (library) {
      if (managed.current === library.id && !library.rights.manage) {
        cancelAll('rightsLost');
        setStatus(intl.formatMessage({ id: 'libraries.files.rightsLost' }));
      }
      managed.current = library.rights.manage ? library.id : null;
    }
  }, [library, intl, cancelAll]);

  /** E11/E12: a 404 of the folder means a deleted folder (go to the root) or a deleted library (Page not found). */
  const onNotFound = useCallback(() => {
    void refreshLibraries().then((result) => {
      if (result.ok && result.data.some((l) => l.id === libraryId) && folderId !== null) {
        void navigate(`/libraries/${libraryId}`, { replace: true, state: { itemGone: true } });
      }
    });
  }, [refreshLibraries, libraryId, folderId, navigate]);

  const readAll = useCallback(async () => {
    const [list, folderResult] = await Promise.all([refreshLibraries(), refreshListing()]);
    return folderResult.ok ? list : folderResult;
  }, [refreshLibraries, refreshListing]);
  const live = useLiveRead({ resourceTypes: ['library', 'rights'], read: readAll, onNotFound });

  const listingError = listing.state.status === 'error' ? listing.state.error : null;
  useEffect(() => {
    if (listingError && listingError.kind !== 'network' && listingError.code === 'not_found') {
      onNotFound();
    }
  }, [listingError, onNotFound]);

  // Focus: the heading as soon as another folder opens (LF-2). It stays in the page while the folder loads;
  // on the way up the grid then takes the focus to the folder just left.
  const shownScope = useRef(scope);
  useEffect(() => {
    if (shownScope.current === scope) return;
    // Another library is another address: the shell moves the focus then.
    const isSameLibrary = shownScope.current.startsWith(`${libraryId}|`);
    shownScope.current = scope;
    if (!isSameLibrary) return;
    // From the top, so the way back above the heading is in view too.
    headingRef.current?.focus({ preventScroll: true });
    headingRef.current?.closest('header')?.scrollIntoView?.({ block: 'start' });
  }, [scope, libraryId]);
  useEffect(() => {
    if (library?.rights.use) storeLastLibrary(me?.id, library.id);
  }, [library, me?.id]);
  const applyFocus = useCallback(() => {
    const target = focusTarget.current;
    if (!target) {
      return;
    }
    focusTarget.current = null;
    if (target.kind === 'handle' || target.kind === 'actions') {
      // Another row's menu is open (BUG-029, BUG-032): leave focus in it; the menu gives focus back
      // to its own Actions button when it closes.
      const otherMenuOpen = [...document.querySelectorAll('[data-entry-actions][aria-expanded="true"]')].some(
        (button) => button.getAttribute('data-entry-actions') !== target.id,
      );
      if (otherMenuOpen) {
        return;
      }
    }
    if (target.kind === 'handle') {
      // Focus has meanwhile gone elsewhere: leave it there.
      const active = document.activeElement;
      const inMovedRow = active?.closest(`[data-entry-id="${target.id}"]`) != null;
      if (active && active !== document.body && !inMovedRow) {
        return;
      }
    }
    const find = (): HTMLElement | null => {
      let element: Element | null = null;
      if (target.kind === 'upload') {
        element = document.querySelector('[data-testid="upload-drop-zone"] button');
      } else if (target.kind === 'handle') {
        element = document.querySelector(`[data-entry-handle="${target.id}"]`);
      } else {
        element = document.querySelector(`[data-entry-actions="${target.id}"]`);
      }
      return element instanceof HTMLElement ? element : null;
    };
    focusWhenPresent(find);
  }, []);
  useEffect(() => {
    applyFocus();
  }, [folder, applyFocus]);

  /** One move (drop or menu): shown at once; "Moved ..." is said with the answer (LF-12, LF-13, ADR 0145). */
  const runMove = async (next: readonly LibraryEntry[], movedId: string, via: MoveVia) => {
    setLastMove({ next, movedId, via });
    focusTarget.current = { kind: via === 'handle' ? 'handle' : 'actions', id: movedId };
    setStatus('');
    const answered = await order.save(next, (failure) => late.tell({ variant: 'danger', title: `${openName ?? libraryName}: ${failure.message}` }));
    if (!answered) {
      // Refused: the old order is back; focus stays with the control the move came from.
      focusTarget.current = { kind: via === 'handle' ? 'handle' : 'actions', id: movedId };
      applyFocus();
      return;
    }
    const at = answered.entries.findIndex((entry) => entry.itemId === movedId);
    const moved = answered.entries[at];
    const name = moved ? shownTitle(moved.title, moved.name) : '';
    const values = { name, position: at + 1, total: answered.entries.length };
    setStatus(intl.formatMessage({ id: via === 'handle' ? 'libraries.files.drag.movedTo' : `libraries.files.moved.${via}` }, values));
  };

  // The sort stays while the viewer moves between folders (LF-5a).
  const sortQuery = sort === 'default' ? '' : `sort=${sort}`;
  const folderHref = (id: string) => `/libraries/${libraryId}?folder=${encodeURIComponent(id)}${sortQuery ? `&${sortQuery}` : ''}`;
  const rootHref = `/libraries/${libraryId}${sortQuery ? `?${sortQuery}` : ''}`;
  const changeSort = (next: LibrarySort) => {
    setSearch(
      (previous) => {
        const params = new URLSearchParams(previous);
        if (next === 'default') {
          params.delete('sort');
        } else {
          params.set('sort', next);
        }
        return params;
      },
      { replace: true },
    );
    setStatus(next === 'default' ? '' : intl.formatMessage({ id: `libraries.files.orderHint.${next}` }));
  };

  // Playing from here (D-244): in the chosen place, and the user stays.
  const { chosen } = useChosenPlayback();
  const switchPlayback = useSwitchPlayback();
  const places = usePlaces(chosen);
  const music = useLibraryPlay({
    places,
    library: library ?? null,
    onStarted: switchPlayback,
  });
  const { chosen: place } = places;
  const placeSession = place ? sessions.find((session) => playsIn(session, place)) : undefined;
  const currentSong = useCurrentSong(placeSession);
  const sounds = placeSession !== undefined && sessionWave(placeSession) === 'moving';

  const openName = folderId === null ? library?.name : crumbs[crumbs.length - 1]?.name;
  const usable = libraries.state.status === 'ready' ? libraries.state.data.filter((l) => l.rights.use) : [];
  const { ruler, fits: rowFits } = useSegmentsFit(
    usable.map((l) => l.name),
    usable.filter((l) => l.symbol).length,
  );
  // More libraries than the row holds: they are tiles on a page of their own (LF-1a).
  const hasTiles = usable.length > 1 && rowFits === false;

  const list = folder?.entries ?? NO_ENTRIES;
  const folderCount = countOf(list, 'folder');
  const canArrange = canManage && (folderCount > 1 || list.length - folderCount > 1);
  // Arranging ends for good when it is no longer possible: it does not come back with the right or the entries.
  if (view.isArranging && folder !== null && !canArrange) setView({ ...view, isArranging: false });
  const isArranging = view.isArranging && canReorder && canArrange;
  const hasFilter = list.length >= LIBRARY_FILTER_THRESHOLD && !isArranging;
  const query = hasFilter ? searchText(view.filter.trim()) : '';
  // The same arrays as long as nothing changed: the lists take a new one as a new content of thousands of rows.
  const { shown, folders, songs } = useMemo(() => {
    const found = query === '' ? list : list.filter(({ name, title }) => [name, title ?? ''].some((text) => searchText(text).includes(query)));
    return { shown: found, folders: found.filter((entry) => entry.type === 'folder'), songs: found.filter((entry) => entry.type === 'file') };
  }, [list, query]);

  const isMissing = libraries.state.status === 'ready' && !library?.rights.use;
  const screen = isMissing
    ? intl.formatMessage({ id: 'errors.unknownRoute.heading' })
    : (openName ?? intl.formatMessage({ id: 'shell.nav.library' }));
  usePageTitle(intl.formatMessage({ id: 'shell.title.format' }, { screen }));

  if (isMissing) {
    // LF-3: the way back leads to the Library only for those who have one.
    const hasLibrary = Boolean(me?.isAdmin) || (libraries.state.status === 'ready' && libraries.state.data.some((l) => l.rights.use));
    return <NotFoundPage variant="item" recovery={hasLibrary ? 'libraries' : 'rooms'} />;
  }

  const libraryName = library?.name ?? '';
  const loadingText = intl.formatMessage({ id: 'libraries.pane.loading' });
  const levels = crumbs.map((crumb) => ({ name: crumb.name ?? loadingText, href: folderHref(crumb.folderId) }));
  const allLibraries = intl.formatMessage({ id: 'libraries.pane.all' });
  const wayToAll: UpperLevel[] = hasTiles ? [{ name: allLibraries, href: allLibrariesHref(sortQuery), label: allLibraries }] : [];
  const above: UpperLevel[] = folderId === null || !library ? wayToAll : [{ name: library.name, href: rootHref }, ...levels.slice(0, -1)];
  const parentPath = crumbs.map((crumb) => crumb.name ?? '');
  const target: UploadTarget = {
    libraryId,
    ...(folderId !== null ? { folderId } : {}),
    ...(folderId !== null && openName ? { folderName: openName } : {}),
    path: parentPath,
  };

  const path = [{ folderId: null, name: libraryName }, ...crumbs.map((crumb) => ({ folderId: crumb.folderId, name: crumb.name ?? '' }))];
  const itemOf = (entry: LibraryEntry): LibraryItem => ({
    kind: entry.type,
    libraryId,
    itemId: entry.itemId,
    name: shownTitle(entry.title, entry.name),
    artist: entry.artist,
    path,
    sort,
  });
  // The songs of every folder below play too, so only one with neither a song nor a folder offers nothing (D-224, D-251).
  const hasMusic = folderId === null ? list.length > 0 : list.some((entry) => entry.type === 'folder' || entry.supported !== false);
  const openItem: LibraryItem | null = hasMusic
    ? { kind: folderId === null ? 'library' : 'folder', libraryId, itemId: folderId ?? undefined, name: openName ?? libraryName, path, sort }
    : null;
  const playOpen = openItem && music.playAction(openItem);
  const appendOpen = openItem && music.appendAction(openItem);

  // What plays in the chosen place: the song, and each folder on the way to it.
  const songPath = currentSong?.libraryId === libraryId ? currentSong.folderNames : undefined;
  const isOnPath = songPath !== undefined && parentPath.every((name, index) => songPath[index] === name);
  const currentFolder = isOnPath ? list.find((entry) => entry.type === 'folder' && entry.name === songPath[parentPath.length]) : undefined;

  const itemGone = (location.state as { itemGone?: boolean } | null)?.itemGone === true;
  const setFilter = (filter: string) => setView((held) => ({ ...held, filter, focusFolder: null }));
  const menuOf = (entry: LibraryEntry) => {
    const { start, end } = groupRange(list, list.indexOf(entry));
    return (
      <EntryMenu
        entry={entry}
        append={entry.supported === false ? undefined : music.appendAction(itemOf(entry))}
        move={
          // Among filtered entries a step past a hidden one would look like none.
          canReorder && query === ''
            ? {
                isFirst: list[start] === entry,
                isLast: list[end - 1] === entry,
                isBusy: order.isResetting,
                onMove: (direction) => {
                  const next = stepEntry(list, entry.itemId, direction);
                  if (next) void runMove(next, entry.itemId, direction);
                },
              }
            : undefined
        }
        onDelete={canWrite ? setDeleting : undefined}
      />
    );
  };
  const byId = (entry: { readonly itemId: string }) => list.find(({ itemId }) => itemId === entry.itemId);

  const upload: UploadDropZoneProps | undefined = canWrite
    ? {
        ...(target.folderName !== undefined ? { folderName: target.folderName } : {}),
        onFiles: (files, dropped) => {
          queue.add(files, target);
          queue.addFolders(dropped, target);
        },
        onFolders: (walk, droppedNames) => {
          if (walk.tooMany) {
            queue.addFailed([{ name: droppedNames.join(', '), failure: { kind: 'tooMany', limit: MAX_DROP_FILES } }], target);
            return;
          }
          if (walk.skipped > 0) {
            addToast(
              walk.folders.length === 0
                ? { variant: 'warning', title: intl.formatMessage({ id: 'libraryPlay.noSongs' }, { name: droppedNames.join(', ') }) }
                : { variant: 'info', title: intl.formatMessage({ id: 'libraries.files.leftOut' }, { count: walk.skipped }) },
            );
          }
          const createFolder: FolderCreator = async (parentFolderId, name) => {
            if (!api) {
              return { ok: false, error: normalizeNetworkError() };
            }
            const result = await callApi(() =>
              api.client.POST('/libraries/{libraryId}/folders', {
                params: { path: { libraryId } },
                body: { parentFolderId: parentFolderId ?? null, name },
              }),
            );
            return result.ok ? { ok: true, itemId: result.data.itemId } : { ok: false, error: result.error };
          };
          void uploadDroppedFolders({ folders: walk.folders, target, parentPath, queue, createFolder }).then(() => refreshListing());
        },
      }
    : undefined;

  // An album is seen at once: on a phone its songs come before a choice of their order.
  const isShortAlbum = isPhone && sort === 'default' && countOf(list, 'folder') === 0 && list.length <= SHORT_ALBUM;
  const sortSwitch = !isArranging && !isShortAlbum && (list.length > 1 || sort !== 'default') ? <SortSwitch value={sort} onChange={changeSort} /> : null;

  let body;
  const libraryLoading = intl.formatMessage({ id: 'libraries.files.loadingLibrary' });
  if (libraries.state.status === 'loading') {
    body = <LoadingTiles statusText={libraryLoading} onRetry={libraries.retry} />;
  } else if (libraries.state.status === 'error') {
    body = <ErrorAlert error={libraries.state.error} onRetry={libraries.retry} fills />;
  } else if (listing.state.status === 'loading') {
    body = <LoadingTiles statusText={intl.formatMessage({ id: 'libraries.files.loading' }, { name: libraryName })} onRetry={listing.retry} />;
  } else if (listing.state.status === 'error') {
    const { error } = listing.state;
    if (error.code === 'library_unavailable') {
      body = (
        <Alert
          variant="danger"
          title={intl.formatMessage({ id: 'libraries.files.unavailableTitle' })}
          body={intl.formatMessage({ id: 'libraries.files.unavailableBody' })}
          action={{ label: intl.formatMessage({ id: 'common.action.retry' }), onPress: listing.retry }}
        />
      );
    } else if (error.code === 'not_found') {
      // `onNotFound` leads on.
      body = <LoadingTiles statusText={intl.formatMessage({ id: 'libraries.files.loading' }, { name: libraryName })} />;
    } else {
      body = <ErrorAlert error={error} onRetry={listing.retry} fills />;
    }
  } else if (list.length === 0) {
    body = (
      <EmptyState
        icon={<EntityIcon kind="folder" />}
        title={intl.formatMessage({ id: !canWrite && folderId === null ? 'libraries.files.emptyReadOnly' : 'libraries.files.empty' })}
      />
    );
  } else if (isArranging) {
    body = (
      <Pane className={styles.songsPane}>
        <EntryList
          label={intl.formatMessage({ id: 'libraries.files.listLabel' }, { name: openName ?? libraryName })}
          libraryId={libraryId}
          entries={list}
          folderHref={folderHref}
          canDelete={canWrite}
          onDelete={setDeleting}
          canReorder={canReorder}
          isBusy={order.isResetting}
          onReorder={(next, movedId, via) => void runMove(next, movedId, via)}
        />
      </Pane>
    );
  } else {
    body = (
      <>
        {hasFilter ? (
          <FilterField
            key={view.filterRound}
            className={styles.filter}
            label={intl.formatMessage({ id: 'components.library.filterLabel' })}
            clearLabel={intl.formatMessage({ id: 'components.library.clearFilter' })}
            value={view.filter}
            onChange={setFilter}
            onTyped={(query) => kept.keep({ query })}
            {...(query === '' ? {} : { status: intl.formatMessage({ id: 'components.library.filterStatus' }, { shown: shown.length, total: list.length }) })}
            statusDelay={500}
          />
        ) : null}
        {/* Without songs the order of the folders is chosen above them. */}
        {countOf(list, 'file') === 0 && sortSwitch ? <div className={styles.sortRow}>{sortSwitch}</div> : null}
        {folders.length > 0 ? (
          <FolderGrid
            aria-label={intl.formatMessage({ id: 'libraries.files.folders' }, { name: openName ?? libraryName })}
            libraryId={libraryId}
            folders={folders}
            onOpen={({ itemId }) => void navigate(folderHref(itemId))}
            play={(entry) => {
              const found = byId(entry);
              return found && music.playAction(itemOf(found));
            }}
            menu={(entry) => {
              const found = byId(entry);
              return found && menuOf(found);
            }}
            currentId={currentFolder?.itemId ?? null}
            sounds={sounds}
            focusItemId={view.focusFolder}
          />
        ) : null}
        {countOf(list, 'file') > 0 ? (
          <Pane as="section" aria-labelledby={songsId} className={styles.songsPane}>
            <div className={styles.songsHead}>
              <h2 id={songsId}>{intl.formatMessage({ id: 'libraries.files.songs' })}</h2>
              {sortSwitch}
            </div>
            {songs.length > 0 ? (
              <SongList
                aria-label={intl.formatMessage({ id: 'libraries.files.songsIn' }, { name: openName ?? libraryName })}
                libraryId={libraryId}
                songs={songs}
                play={(song) => music.playAction(itemOf(song))}
                menu={menuOf}
                currentId={isOnPath ? (currentSong?.itemId ?? null) : null}
                sounds={sounds}
              />
            ) : (
              <p className={styles.note}>{intl.formatMessage({ id: 'components.library.noMatch' })}</p>
            )}
          </Pane>
        ) : query !== '' && folders.length === 0 ? (
          <p className={styles.note}>{intl.formatMessage({ id: 'components.library.noMatch' })}</p>
        ) : null}
      </>
    );
  }

  const hasTools = folder !== null && (canWrite || canArrange || canReset);
  const isReadOnly = canManage && !library?.canUpload;
  const showsPlaces = library !== undefined && canPlayFrom(library);
  return (
    <div className={styles.layout}>
      <div className={styles.page}>
        <FolderHeader
          headingRef={headingRef}
          title={folderId === null && !hasTiles ? intl.formatMessage({ id: 'shell.nav.library' }) : (openName ?? loadingText)}
          {...(folderId === null && !hasTiles && library ? { spoken: library.name } : {})}
          above={above}
          search={folderId === null ? <FolderPageSearch /> : null}
          cover={folder?.coverItemId !== undefined ? { libraryId, itemId: folder.coverItemId } : null}
          mark={isReadOnly && (usable.length < 2 || hasTiles) && folderId === null ? <ReadOnlyMark /> : null}
          tools={
            hasTools || (isPhone && appendOpen) ? (
              <FolderTools
                append={isPhone && appendOpen ? appendOpen : undefined}
                upload={upload}
                onNewFolder={canWrite ? () => setNewFolderOpen(true) : undefined}
                arrange={
                  canArrange
                    ? {
                        isOn: isArranging,
                        onChange: (isOn) => {
                          // Only the saved order can be arranged (LF-5a).
                          if (isOn && sort !== 'default') changeSort('default');
                          setView((held) => ({ ...held, isArranging: isOn, focusFolder: null }));
                        },
                      }
                    : undefined
                }
                reset={
                  canReset
                    ? {
                        isDisabled: order.isSaving,
                        onPress: () => {
                          setResetError(null);
                          setResetOpen(true);
                        },
                      }
                    : undefined
                }
                onRemoveCover={canWrite && folder?.coverKind === 'image' && folder.coverItemId !== undefined ? () => setRemovingCover(true) : undefined}
                isEmpty={list.length === 0}
              />
            ) : null
          }
          actions={
            playOpen ? (
              <>
                {appendOpen && !isPhone ? (
                  <Button
                    variant="onPane"
                    aria-label={intl.formatMessage({ id: 'libraries.files.addOpen' }, { name: openName ?? libraryName, place: place?.name ?? '' })}
                    aria-disabled={appendOpen.isDisabled ? true : undefined}
                    isPending={appendOpen.isPending ?? false}
                    onPress={() => {
                      if (!appendOpen.isDisabled) appendOpen.onPress();
                    }}
                  >
                    {intl.formatMessage({ id: 'libraryPlay.addToQueue' })}
                  </Button>
                ) : null}
                <Button
                  variant="onPaneMain"
                  aria-label={playOpen.label}
                  aria-disabled={playOpen.isDisabled ? true : undefined}
                  aria-describedby={playOpen.isDisabled ? playOpen.describedBy : undefined}
                  isPending={playOpen.isPending ?? false}
                  onPress={() => {
                    if (!playOpen.isDisabled) playOpen.onPress();
                  }}
                >
                  {playOpen.isPending ? null : <PlayIcon size="sm" />}
                  <span data-word="">{intl.formatMessage({ id: 'common.action.play' })}</span>
                </Button>
              </>
            ) : null
          }
        />
        {folderId === null ? <LibraryTabs current="folders" canTidy={usable.some(({ rights }) => rights.manage)} /> : null}
        {showsPlaces && places.status === 'loading' ? (
          <div className={styles.loadingPlaces}>
            <SkeletonBlock variant="pill" />
            <SkeletonBlock variant="pill" />
            <SkeletonBlock variant="pill" />
          </div>
        ) : null}
        {/* Someone who may play nowhere is refused the lists: there is no place to choose, and nothing to say. */}
        {showsPlaces && places.error && places.error.code !== 'forbidden' ? (
          <ErrorAlert error={places.error} missing={intl.formatMessage({ id: 'libraryPlay.places.failed' })} onRetry={places.retry} fills />
        ) : null}
        {showsPlaces ? <PlaceChips places={places} reason={music.reason} reasonId={music.reasonId} /> : null}
        {ruler}
        {folderId === null && !hasTiles ? (
          <LibrarySwitch
            libraries={usable}
            currentId={libraryId}
            isReadOnly={isReadOnly}
            href={(id) => `/libraries/${id}${sortQuery ? `?${sortQuery}` : ''}`}
          />
        ) : null}
        {library && isPublishableLibrary(library) ? (
          <UnpublishedLibrary
            key={libraryId}
            library={library}
            onAnswer={async (isPublished, hasFocus) => {
              await libraries.refresh();
              if (!isPublished) return;
              if (hasFocus) headingRef.current?.focus();
              addToast({ variant: 'success', title: intl.formatMessage({ id: 'admin.libraries.toast.published' }, { name: library.name }) });
            }}
          />
        ) : null}
        <p role="status" className={vhStyles.visuallyHidden}>
          {status}
        </p>
        {itemGone ? (
          <Message
            variant="danger"
            title={intl.formatMessage({ id: 'libraries.files.itemGone' })}
            onDismiss={() => void navigate(`${location.pathname}${location.search}`, { replace: true, state: null })}
          />
        ) : null}
        {live.failure ? (
          <ErrorAlert error={live.failure} onRetry={live.retry} />
        ) : null}
        {order.error ? (
          <Message
            variant="danger"
            title={order.error.message}
            body={order.error.details}
            onDismiss={order.clearError}
            action={
              order.error.retryable && lastMove
                ? {
                    label: intl.formatMessage({ id: 'common.action.retry' }),
                    onPress: () => void runMove(lastMove.next, lastMove.movedId, lastMove.via),
                  }
                : undefined
            }
          />
        ) : null}
        {sortReadFailed && listing.readFailure ? (
          <ErrorAlert error={listing.readFailure.error} onRetry={() => void refreshListing()} />
        ) : null}
        <LibraryUploads
          queue={queue}
          libraryId={libraryId}
          onCleared={() => {
            // The list unmounts when nothing is left; focus goes to Upload files (LF-7).
            focusTarget.current = canWrite ? { kind: 'upload' } : null;
            applyFocus();
          }}
        />
        {body}
        {deleting ? (
          <DeleteEntryDialog
            libraryId={libraryId}
            entry={deleting}
            onClose={() => setDeleting(null)}
            onReload={reload}
            onDeleted={() => {
              const at = list.findIndex((e) => e.itemId === deleting.itemId);
              const neighbour = list[at + 1] ?? list[at - 1];
              setDeleting(null);
              focusTarget.current = neighbour ? { kind: 'actions', id: neighbour.itemId } : { kind: 'upload' };
              addToast({ variant: 'success', title: intl.formatMessage({ id: 'libraries.files.deleted' }, { name: deleting.name }) });
              void refreshListing();
            }}
          />
        ) : null}
        {removingCover && folder?.coverItemId !== undefined ? (
          <RemoveCoverDialog
            libraryId={libraryId}
            coverItemId={folder.coverItemId}
            folderName={openName ?? libraryName}
            onClose={() => {
              setRemovingCover(false);
              focusAfterDialog(toolsMenuButton);
            }}
            onReload={reload}
            onRemoved={() => {
              setRemovingCover(false);
              addToast({ variant: 'success', title: intl.formatMessage({ id: 'libraries.files.coverRemoved' }, { name: openName ?? libraryName }) });
              headingRef.current?.focus();
              void refreshListing();
            }}
          />
        ) : null}
        {newFolderOpen ? (
          <NewFolderDialog
            libraryId={libraryId}
            parentFolderId={folderId}
            parentPath={parentPath}
            onClose={() => {
              setNewFolderOpen(false);
              focusAfterDialog(toolsMenuButton);
            }}
            onReload={reload}
            onCreated={(itemId, name) => {
              setNewFolderOpen(false);
              setView((held) => ({ ...held, filter: '', filterRound: held.filterRound + 1, focusFolder: itemId }));
              addToast({ variant: 'success', title: intl.formatMessage({ id: 'libraries.files.folderCreated' }, { name }) });
              void refreshListing();
            }}
          />
        ) : null}
        {resetOpen ? (
          <ConfirmDialog
            isOpen
            title={intl.formatMessage({ id: 'libraries.files.resetTitle' }, { name: openName ?? libraryName })}
            description={intl.formatMessage({ id: 'libraries.files.resetBody' })}
            confirmLabel={intl.formatMessage({ id: resetPending ? 'libraries.files.resetting' : 'libraries.files.resetOrder' })}
            confirmVariant="primary"
            cancelLabel={intl.formatMessage({ id: resetError ? 'common.action.close' : 'common.action.cancel' })}
            isConfirming={resetPending}
            error={resetError}
            onCancel={() => {
              setResetOpen(false);
              focusAfterDialog(toolsMenuButton);
            }}
            onConfirm={() => {
              setResetPending(true);
              setResetError(null);
              void order.reset().then((failure) => {
                setResetPending(false);
                if (failure) {
                  setResetError(failure);
                  return;
                }
                setResetOpen(false);
                addToast({ variant: 'success', title: intl.formatMessage({ id: 'libraries.files.orderReset' }, { name: openName ?? libraryName }) });
                headingRef.current?.focus();
              });
            }}
          />
        ) : null}
        {music.dialog}
        {leaveQuestion}
      </div>
      <NowPane />
    </div>
  );
}
