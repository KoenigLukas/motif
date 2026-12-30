import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { type ApiResult, callApi, type Library, type LibraryFolder, type LibrarySort, noClient, shownTitle } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  Button,
  CoverSkeleton,
  ErrorAlert,
  LibraryBreadcrumbs,
  LibraryBrowser,
  type LibraryEntryItem,
  SkeletonList,
} from '../../components';
import { normalizeNetworkError, type NormalizedApiError } from '../../errors';
import { joinClasses } from '../../components/classNames';
import type { RefreshResult } from '../../hooks/useResource';
import { bringsCovers, useCoverReread } from '../../hooks/useCoverReread';
import { useLiveRead } from '../../hooks/useLiveRead';
import { LibraryList } from './LibraryList';
import { UnpublishedLibrary } from './UnpublishedLibrary';
import { isPublishableLibrary, useUsableLibraries } from './useUsableLibraries';
import styles from './LibraryBrowserPane.module.css';

/** What the pane reports for a choice (browse-library "Reuse seam": output `choice`). */
export interface LibraryChoice {
  readonly libraryId: string;
  /** The chosen file's item ID, or the chosen folder's item ID. */
  readonly itemId: string;
  readonly kind: 'file' | 'folder';
  /** Display name of the file (its title, else its file name; D-228) or the folder. */
  readonly name: string;
  /** Display names from the library to the chosen folder (a file: the folder it is in). */
  readonly trail: readonly string[];
  /** A file: 1. A folder: the supported files directly in it. */
  readonly supportedFileCount: number;
  /** A folder with subfolders: they play too, so how many files that is is not known (D-251). */
  readonly hasFolders?: boolean;
  readonly firstFileName: string | null;
  /** A folder: the files directly in it the listing marks unsupported (skipped on a start). A file: 0. */
  readonly unsupportedFileCount: number;
  /** The levels from the library root to the folder the choice was made in (a folder choice: itself), for `initialFolder`. */
  readonly folderPath: readonly PanePathLevel[];
  /** The sort the choice was made in: the order a folder start or append uses (BL-6a). */
  readonly sort: LibrarySort;
  /** The announced cover of the file or folder (FR-AUDIO-021), as it was when it was chosen. */
  readonly coverItemId?: string;
}

/**
 * A whole library chosen at its root (browse-library BL-8, D-207, D-224): the start carries no
 * `itemId`, and the server queues the files of every folder. `name` and `trail` name the library.
 */
export type LibraryRootChoice = Omit<LibraryChoice, 'kind' | 'itemId'> & {
  readonly kind: 'library';
  readonly itemId?: undefined;
};

/** What the play sheet starts: a file, a folder or a whole library. */
export type PaneChoice = LibraryChoice | LibraryRootChoice;

/** One level of a place in a library: the root has a null `folderId`. */
export interface PanePathLevel {
  readonly folderId: string | null;
  readonly name: string;
}

/** Where a pane opens instead of its default place (browse-library BL-9 Change, BL-12). */
export interface PaneInitialFolder {
  readonly libraryId: string;
  /** From the library root to the folder, as `LibraryChoice.folderPath`. */
  readonly path: readonly PanePathLevel[];
}

interface PaneHostProps {
  /** The user lost the library right (E3): the host closes the pane and shows its own text. */
  readonly onRightsLost?: () => void;
  /** The library the pane was in is gone, unpublished, disabled or unavailable: clear a choice made there (BL-15). */
  readonly onLibraryLost?: (libraryId: string, libraryName: string) => void;
  /** An administrator published a library in the pane: a host with its own list reads it again (BL-4a). */
  readonly onPublished?: () => Promise<unknown>;
  /** Open here instead of the default place, when the library is still usable (`start` and `append`). */
  readonly initialFolder?: PaneInitialFolder | undefined;
  /** The sort the pane opens with (a host that remounts the pane keeps the viewer's choice). */
  readonly initialSort?: LibrarySort;
  /** Files the server refused as unsupported: shown as "Not supported" and not selectable. */
  readonly markedUnsupported?: readonly { readonly libraryId: string; readonly itemId: string }[];
}

/** The play sheet: opening a folder chooses it, pressing a song chooses the song. */
interface StartPaneProps extends PaneHostProps {
  readonly mode: 'start';
  readonly choice: PaneChoice | null;
  readonly onChoose: (choice: PaneChoice | null) => void;
  /** The user went somewhere else or sorted anew: where the pane opens when it is mounted again; null for the libraries. */
  readonly onPlaceChange?: (place: PaneInitialFolder | null, sort: LibrarySort) => void;
}

/** The append dialog: pick a file, or open a folder, then add it with the buttons at the foot. */
interface AppendPaneProps extends PaneHostProps {
  readonly mode: 'append';
  readonly onChoose: (choice: LibraryChoice) => void;
  readonly onDone: () => void;
  /** An add request is running. */
  readonly isChoosePending?: boolean;
  /** Polite status after an add. */
  readonly statusMessage?: string;
  /** The user changed the selection (an item ID, or null when cleared). */
  readonly onSelectionChange?: (itemId: string | null) => void;
  /** Stands at the foot while the whole open folder can be added and no file is picked (BL-9a). */
  readonly folderOption?: ReactNode;
}

/** The administrator's look into one library, read-only (BL-14). */
interface PreviewPaneProps extends PaneHostProps {
  readonly mode: 'preview';
  readonly libraryId: string;
}

export type LibraryBrowserPaneProps = StartPaneProps | AppendPaneProps | PreviewPaneProps;

interface FolderLevel {
  readonly libraryId: string;
  /** Null for the library root. */
  readonly folderId: string | null;
  readonly name: string;
  readonly coverItemId?: string | undefined;
}

interface Loaded {
  readonly key: string;
  readonly folder: LibraryFolder;
}

const SLOW_AFTER_MS = 10_000;
const OK: ApiResult<null> = { ok: true, data: null, status: 200 };

function levelKey(level: FolderLevel, attempt: number, sort: LibrarySort): string {
  return `${level.libraryId}|${level.folderId ?? ''}|${attempt}|${sort}`;
}

/** What a change of the folder is announced for. `detailed`: false while covers and tags are still being looked up. */
function signature(entries: LibraryFolder['entries'], detailed: boolean): string {
  return JSON.stringify(
    entries.map((e) => [e.itemId, e.name, e.type, e.supported ?? null, ...(detailed ? [e.coverItemId ?? null, e.title ?? null, e.artist ?? null] : [])]),
  );
}

function isSupported(entry: LibraryFolder['entries'][number]): boolean {
  return entry.type === 'file' && entry.supported !== false;
}

function toItem(entry: LibraryFolder['entries'][number]): LibraryEntryItem {
  return {
    itemId: entry.itemId,
    name: entry.name,
    type: entry.type,
    ...(entry.supported === undefined || entry.supported === null ? {} : { supported: entry.supported }),
    ...(entry.coverItemId ? { coverItemId: entry.coverItemId } : {}),
    ...(entry.title ? { title: entry.title } : {}),
    ...(entry.artist ? { artist: entry.artist } : {}),
  };
}

/** The "taking longer" line for a load that keeps the previous list (the skeleton has its own). */
function SlowLoadNotice({ onRetry }: { onRetry: () => void }) {
  const intl = useIntl();
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setSlow(true), SLOW_AFTER_MS);
    return () => window.clearTimeout(timer);
  }, []);
  if (!slow) {
    return null;
  }
  return (
    <div role="status" className={styles.note}>
      <p className={styles.note}>{intl.formatMessage({ id: 'libraries.pane.slow' })}</p>
      <Button variant="secondary" onPress={onRetry}>
        {intl.formatMessage({ id: 'common.action.retry' })}
      </Button>
    </div>
  );
}

function isSamePath(path: readonly PanePathLevel[], levels: readonly PanePathLevel[]): boolean {
  return path.length === levels.length && path.every((level, index) => level.folderId === levels[index]?.folderId);
}

type IsMarked = (libraryId: string, itemId: string) => boolean;

/** The open folder as a choice. Null at a root and without a supported file or a subfolder. */
function folderChoice(levels: readonly FolderLevel[], folder: LibraryFolder, sort: LibrarySort, isMarked: IsMarked): LibraryChoice | null {
  const level = levels[levels.length - 1];
  if (!level || level.folderId === null) return null;
  const files = folder.entries.filter((entry) => entry.type === 'file');
  const playable = files.filter((entry) => isSupported(entry) && !isMarked(level.libraryId, entry.itemId));
  const [first] = playable;
  const hasFolders = folder.entries.length > files.length;
  if (!first && !hasFolders) return null;
  return {
    libraryId: level.libraryId,
    itemId: level.folderId,
    kind: 'folder',
    name: level.name,
    trail: levels.map(({ name }) => name),
    supportedFileCount: playable.length,
    firstFileName: first ? shownTitle(first.title, first.name) : null,
    unsupportedFileCount: files.length - playable.length,
    hasFolders,
    folderPath: levelPath(levels),
    sort,
    ...(level.coverItemId ? { coverItemId: level.coverItemId } : {}),
  };
}

/** BL-8 (D-207, D-224): a whole library, in the sort shown at its root. The server counts its files. */
function rootChoice({ libraryId, name }: FolderLevel, sort: LibrarySort): LibraryRootChoice {
  return {
    kind: 'library',
    libraryId,
    name,
    trail: [name],
    supportedFileCount: 0,
    firstFileName: null,
    unsupportedFileCount: 0,
    folderPath: [{ folderId: null, name }],
    sort,
  };
}

/** The levels as a host stores them. */
function levelPath(levels: readonly FolderLevel[]): PanePathLevel[] {
  return levels.map(({ folderId, name }) => ({ folderId, name }));
}

/** The folder on the way from the open folder to what is chosen, or the chosen folder itself. */
function folderTowards(choice: PaneChoice | null, levels: readonly FolderLevel[]): string | null {
  if (!choice || choice.libraryId !== levels[0]?.libraryId) return null;
  const isInside = levels.every((level, index) => choice.folderPath[index]?.folderId === level.folderId);
  return isInside ? (choice.folderPath[levels.length]?.folderId ?? null) : null;
}

/**
 * The connected library browser (CD6, browse-library): LibraryBrowser with `listLibraries` and
 * `browseLibrary`, for the play sheet, the append dialog and the administrator's preview. It sends nothing
 * else; the host sends the request a choice leads to. No paging: the contract returns a whole folder at once.
 */
export function LibraryBrowserPane(props: LibraryBrowserPaneProps) {
  const { mode, onRightsLost, onLibraryLost, onPublished, initialFolder, initialSort = 'default', markedUnsupported } = props;
  const start = props.mode === 'start' ? props : null;
  const append = props.mode === 'append' ? props : null;
  const fixedLibraryId = props.mode === 'preview' ? props.libraryId : undefined;
  const choice = start?.choice ?? null;
  const intl = useIntl();
  const { api } = useSession();
  const libs = useUsableLibraries();
  const isPreview = mode === 'preview';
  const listReady = libs.status === 'offered' || libs.status === 'not-offered';

  // `undefined`: the default place (decided by the list). `[]`: no library is open, so all of them are
  // offered (BL-4). Otherwise the levels from a library root to the open folder.
  const [nav, setNav] = useState<readonly FolderLevel[] | undefined>(undefined);
  const [attempt, setAttempt] = useState(0);
  const [pickedId, setPickedId] = useState<string | null>(null);
  /** The library just left for all of them: its tile takes the focus (BL-4). */
  const [leftLibrary, setLeftLibrary] = useState<string | null>(null);
  /** The folder just left by going up: it takes the focus when the list with it is there (BL-5). */
  const [leftFolder, setLeftFolder] = useState<string | null>(null);
  const [focusFolder, setFocusFolder] = useState<string | null>(null);
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [failed, setFailed] = useState<{ key: string; error: NormalizedApiError } | null>(null);
  const [unavailableId, setUnavailableId] = useState<string | null>(null);
  const [goneLibraryIds, setGoneLibraryIds] = useState<readonly string[]>([]);
  const [changeMessage, setChangeMessage] = useState('');
  const [notice, setNotice] = useState('');
  /** How many entries the filter leaves; null without one. */
  const [filtered, setFiltered] = useState<number | null>(null);
  // Per viewer: kept while the pane is open, and by the host when it is mounted anew (BL-6a).
  const [sort, setSort] = useState<LibrarySort>(initialSort);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const paneRef = useRef<HTMLDivElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const focusedView = useRef<string | null>(null);
  // The play sheet puts the first focus on its source; everywhere else the pane's heading takes it.
  const takesFocus = useRef(mode !== 'start');
  /** What had the focus when the user went to the view that loads: elsewhere now means they moved on (BUG-038). */
  const focusedAtMove = useRef<Element | null>(null);
  /** The folder the user opened: chosen as soon as its songs are known. */
  const openedFolder = useRef<string | null>(null);

  const visibleLibraries = isPreview ? libs.libraries : libs.listed;
  const fixedLibrary = isPreview ? libs.libraries.find((l) => l.id === fixedLibraryId) : undefined;
  // The default place is decided once, when the first list answers: the only library at its root, or the
  // choice between several. Later changes of the list never move the user (BL-4, BL-16).
  let levels: readonly FolderLevel[] = nav ?? [];
  if (nav === undefined && listReady) {
    let initial: readonly FolderLevel[] = [];
    if (isPreview) {
      initial = fixedLibraryId
        ? [{ libraryId: fixedLibraryId, folderId: null, name: fixedLibrary?.name ?? '' }]
        : [];
    } else if (
      initialFolder &&
      initialFolder.path.length > 0 &&
      libs.usable.some((library) => library.id === initialFolder.libraryId)
    ) {
      initial = initialFolder.path.map((part) => ({
        libraryId: initialFolder.libraryId,
        folderId: part.folderId,
        name: part.name,
      }));
    } else {
      const [first] = libs.listed;
      initial = first && libs.listed.length === 1 ? [{ libraryId: first.id, folderId: null, name: first.name }] : [];
    }
    levels = initial;
    setNav(initial);
  }
  const level = levels[levels.length - 1];
  const rootLevel = levels[0];

  // A reader's list drops an unavailable library, so the 409 (E2) wins over "gone" (E1).
  const unavailable = rootLevel !== undefined && unavailableId === rootLevel.libraryId;
  const libraryGone =
    !unavailable &&
    rootLevel !== undefined &&
    (goneLibraryIds.includes(rootLevel.libraryId) ||
      (listReady && !visibleLibraries.some((l) => l.id === rootLevel.libraryId)));
  // Nothing plays from it until it is published: that is offered in place of its songs (BL-4a).
  const openLibraryNow = libs.listed.find((library) => library.id === rootLevel?.libraryId);
  const unpublished = !isPreview && openLibraryNow && isPublishableLibrary(openLibraryNow) ? openLibraryNow : null;
  const key = level && !libraryGone && !unpublished ? levelKey(level, attempt, sort) : null;

  const markedKey = (markedUnsupported ?? []).map((m) => `${m.libraryId}|${m.itemId}`).join(',');
  const isMarked = useCallback<IsMarked>((libraryId, itemId) => markedKey.split(',').includes(`${libraryId}|${itemId}`), [markedKey]);
  // The choice of the host lies in this library: a changed or gone folder may take it away.
  const chosen = choice && choice.libraryId === rootLevel?.libraryId ? choice : null;
  const selectedId = start ? (chosen?.kind === 'file' ? chosen.itemId : null) : pickedId;
  const choose = start?.onChoose;
  const latest = useRef({ api, level, key, selectedId, levels, rootLevel, onRightsLost, sort, chosen, choose, isMarked });
  const loadedRef = useRef<Loaded | null>(null);
  // The first load, event reads and cover reads share this: only the newest one's answer counts.
  const reads = useRef({ newest: 0, running: 0 });
  useEffect(() => {
    latest.current = { api, level, key, selectedId, levels, rootLevel, onRightsLost, sort, chosen, choose, isMarked };
  });

  const fetchFolder = useCallback(
    async (target: FolderLevel, signal?: AbortSignal): Promise<ApiResult<LibraryFolder>> => {
      const client = latest.current.api;
      if (!client) {
        return noClient();
      }
      // `sort` is omitted for Default (the contract's default), so the listing is the saved order.
      const sortNow = latest.current.sort;
      reads.current.running += 1;
      try {
        return await callApi(() =>
          client.client.GET('/libraries/{libraryId}/items', {
            params: {
              path: { libraryId: target.libraryId },
              query: {
                ...(target.folderId === null ? {} : { folderId: target.folderId }),
                ...(sortNow === 'default' ? {} : { sort: sortNow }),
              },
            },
            signal,
          }),
        );
      } finally {
        reads.current.running -= 1;
      }
    },
    [],
  );

  const applyLoaded = useCallback((forKey: string, folder: LibraryFolder, silent: boolean) => {
    const previous = loadedRef.current;
    setUnavailableId(null);
    setFailed(null);
    // A silent re-read that answers the same listing keeps the loaded value, so the list is not
    // rebuilt: a new `entries` array makes the grid build its collection and layout again. Other
    // users' library events re-read the open folder, on a busy server about once a second.
    if (silent && previous?.key === forKey && JSON.stringify(previous.folder) === JSON.stringify(folder)) {
      return;
    }
    const next: Loaded = { key: forKey, folder };
    loadedRef.current = next;
    setLoaded(next);
    const now = latest.current;
    const detailed = previous?.folder.coversIncomplete !== true;
    const isChanged =
      silent && previous?.key === forKey && signature(previous.folder.entries, detailed) !== signature(folder.entries, detailed);
    const selectedGone =
      now.selectedId !== null &&
      (now.chosen === null || isSamePath(now.chosen.folderPath, now.levels)) &&
      !folder.entries.some((entry) => entry.itemId === now.selectedId && isSupported(entry));
    if (selectedGone) {
      setPickedId(null);
      now.choose?.(null);
    }
    if (selectedGone) {
      setChangeMessage(intl.formatMessage({ id: 'libraries.pane.selectionGone' }));
    } else if (isChanged) {
      setChangeMessage(intl.formatMessage({ id: 'libraries.pane.folderChanged' }));
    }
    if (!now.choose || !now.level) return;
    const opened = openedFolder.current;
    openedFolder.current = null;
    const open = now.level.folderId;
    if ((open !== null && open === opened) || (now.chosen?.kind === 'folder' && now.chosen.itemId === open)) {
      // Opened just now, or chosen and read anew: what is chosen says what is in the folder.
      now.choose(folderChoice(now.levels, folder, now.sort, now.isMarked));
    } else if (now.chosen?.kind === 'library' && open === null) {
      now.choose(folder.entries.length > 0 ? rootChoice(now.level, now.sort) : null);
    } else if (now.chosen?.kind === 'folder' && isSamePath(now.chosen.folderPath.slice(0, -1), now.levels)) {
      const { itemId, coverItemId } = now.chosen;
      const entry = folder.entries.find((candidate) => candidate.itemId === itemId);
      if (!entry) {
        now.choose(null);
        setNotice(intl.formatMessage({ id: 'libraries.pane.folderGone' }));
      } else if (entry.coverItemId && entry.coverItemId !== coverItemId) {
        // Remembered without its cover, or with an older one.
        now.choose({ ...now.chosen, coverItemId: entry.coverItemId });
      }
    }
  }, [intl]);

  /** Handles the answers that are not a listing. True when handled; false for a failure to show as an alert. */
  const handleError = useCallback(
    async (error: NormalizedApiError, forKey: string): Promise<boolean> => {
      if (error.code === 'forbidden') {
        latest.current.onRightsLost?.();
        return true;
      }
      if (error.code === 'library_unavailable') {
        setUnavailableId(latest.current.rootLevel?.libraryId ?? null);
        void libs.refresh();
        return true;
      }
      if (error.code === 'not_found') {
        // The contract does not say whether the library or the folder is gone (Q2): tell them
        // apart by re-reading the list (E1).
        const list = await libs.refresh();
        if (latest.current.key !== forKey) {
          return true;
        }
        const { levels: current, rootLevel: root } = latest.current;
        const listed =
          list !== null && root !== undefined && list.some((l) => l.id === root.libraryId);
        if (current.length > 1 && (list === null || listed)) {
          const left = current[current.length - 1];
          setNav(current.slice(0, -1));
          if (latest.current.chosen?.folderPath.some(({ folderId }) => folderId !== null && folderId === left?.folderId)) {
            latest.current.choose?.(null);
          }
          setNotice(intl.formatMessage({ id: 'libraries.pane.folderGone' }));
        } else if (root !== undefined) {
          setGoneLibraryIds((ids) => [...ids, root.libraryId]);
        }
        return true;
      }
      return false;
    },
    [libs, intl],
  );

  // First open of a folder: "Loading Music." with the previous list kept (BL-5).
  useEffect(() => {
    if (!level || key === null) {
      return;
    }
    const controller = new AbortController();
    const mine = (reads.current.newest += 1);
    void fetchFolder(level, controller.signal).then(async (result) => {
      if (controller.signal.aborted || reads.current.newest !== mine) {
        return;
      }
      if (result.ok) {
        applyLoaded(key, result.data, false);
      } else if (!(await handleError(result.error, key))) {
        setFailed({ key, error: result.error });
      }
    });
    return () => controller.abort();
    // The key stands for the level and the attempt.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);

  // Missing covers appear by themselves; a failed read says nothing.
  const restartCovers = useCoverReread(key, loaded?.key === key && loaded?.folder.coversIncomplete === true, async () => {
    const { level: target, key: forKey } = latest.current;
    if (!target || forKey === null) return 'done';
    if (reads.current.running > 0) return 'busy';
    const mine = (reads.current.newest += 1);
    const result = await fetchFolder(target);
    if (latest.current.key !== forKey) return 'done';
    if (reads.current.newest !== mine) return 'busy';
    if (!result.ok) return 'failed';
    const isNew = bringsCovers(loadedRef.current?.folder, result.data);
    applyLoaded(forKey, result.data, true);
    if (result.data.coversIncomplete !== true) return 'done';
    return isNew ? 'covers' : 'none';
  });

  // Events and resync: the open folder is read again silently (E11, N1).
  const silentRead = useCallback(async (): Promise<RefreshResult<unknown>> => {
    const { level: target, key: forKey } = latest.current;
    if (!target || forKey === null) {
      return OK;
    }
    const mine = (reads.current.newest += 1);
    const result = await fetchFolder(target);
    if (latest.current.key !== forKey) {
      return OK;
    }
    if (reads.current.newest !== mine) {
      return { ...result, superseded: true };
    }
    if (result.ok) {
      applyLoaded(forKey, result.data, true);
      if (result.data.coversIncomplete === true) restartCovers();
      return OK;
    }
    if (await handleError(result.error, forKey)) {
      return OK;
    }
    // This read took over from a first load that never showed anything: the failure is that one's.
    if (loadedRef.current?.key !== forKey) {
      setFailed({ key: forKey, error: result.error });
    }
    return result;
  }, [applyLoaded, fetchFolder, handleError, restartCovers]);
  const live = useLiveRead({ resourceTypes: ['library', 'rights'], read: silentRead });

  // Rights lost on the list (E3): the host closes the pane.
  useEffect(() => {
    if (libs.forbidden) {
      latest.current.onRightsLost?.();
    }
  }, [libs.forbidden]);

  // A library that is gone or unavailable: tell the host so it can clear a choice made in it (BL-15).
  const lostLibraryId = libraryGone || unavailable ? rootLevel?.libraryId : undefined;
  const lostLibraryName = rootLevel?.name ?? '';
  const onLibraryLostRef = useRef(onLibraryLost);
  useEffect(() => {
    onLibraryLostRef.current = onLibraryLost;
  });
  useEffect(() => {
    if (lostLibraryId !== undefined) {
      onLibraryLostRef.current?.(lostLibraryId, lostLibraryName);
    }
  }, [lostLibraryId, lostLibraryName]);

  const ready = key !== null ? loaded?.key === key : listReady;
  const viewKey = key ?? rootLevel?.libraryId ?? 'list';
  // The control that opened this view went with the old one and the focus fell to the page: take it in
  // the same step, or an Escape is lost until React Aria fetches the focus back (BUG-011). The heading
  // takes it, and is read out, when the view is ready.
  useLayoutEffect(() => {
    if (takesFocus.current && focusedView.current !== viewKey && document.activeElement === document.body) {
      paneRef.current?.focus({ preventScroll: true });
    }
  });
  useEffect(() => {
    if (!ready || focusedView.current === viewKey) {
      return;
    }
    const isFirst = focusedView.current === null;
    focusedView.current = viewKey;
    if (!takesFocus.current) return;
    const active = document.activeElement;
    const isOurs = active === document.body || active === paneRef.current || active === focusedAtMove.current;
    if (leftFolder !== null && loaded?.folder.entries.some((entry) => entry.itemId === leftFolder)) {
      if (isOurs) setFocusFolder(leftFolder);
      return;
    }
    const tile = leftLibrary === null ? null : paneRef.current?.querySelector<HTMLElement>(`[data-library="${leftLibrary}"]`);
    if (tile) {
      if (isOurs) tile.focus();
      return;
    }
    // The first view takes the focus; later only from what went with the old view or was pressed for it.
    if (isFirst || isOurs) headingRef.current?.focus();
  }, [ready, viewKey, leftFolder, leftLibrary, loaded]);

  // A choice that was made before is in sight when the pane opens (D-219); the focus stays where it is.
  const isRevealed = useRef(!start);
  useEffect(() => {
    if (isRevealed.current || !ready || key === null) return undefined;
    isRevealed.current = true;
    const itemId = latest.current.selectedId ?? folderTowards(latest.current.chosen, latest.current.levels);
    return keepRevealed(() => revealChosen(scrollRef.current, loadedRef.current?.folder.entries ?? [], itemId));
  }, [ready, key, loaded]);

  // So is the folder that was left: focus alone does not scroll to it after a press with a pointer.
  useEffect(() => {
    if (focusFolder === null) return undefined;
    return keepRevealed(() => revealChosen(scrollRef.current, loadedRef.current?.folder.entries ?? [], focusFolder));
  }, [focusFolder]);

  // One stable array per read: the browser's list rebuilds when `entries` changes identity.
  const levelLibraryId = level?.libraryId;
  const entries = useMemo(
    () =>
      loaded?.folder.entries.map((entry) =>
        isMarked(levelLibraryId ?? '', entry.itemId) ? { ...toItem(entry), supported: false } : toItem(entry),
      ),
    [loaded, isMarked, levelLibraryId],
  );

  const go = (next: readonly FolderLevel[], left: string | null) => {
    focusedAtMove.current = document.activeElement;
    takesFocus.current = true;
    openedFolder.current = null;
    setNav(next);
    setUnavailableId(null);
    setPickedId(null);
    append?.onSelectionChange?.(null);
    setChangeMessage('');
    setNotice('');
    setLeftFolder(left);
    setLeftLibrary(next.length === 0 ? (rootLevel?.libraryId ?? null) : null);
    setFocusFolder(null);
    if (scrollRef.current) scrollRef.current.scrollTop = 0;
    start?.onPlaceChange?.(next[0] ? { libraryId: next[0].libraryId, path: levelPath(next) } : null, sort);
  };
  const openFolder = (entry: LibraryEntryItem) => {
    if (!level) return;
    const next = [...levels, { libraryId: level.libraryId, folderId: entry.itemId, name: entry.name, coverItemId: entry.coverItemId }];
    go(next, null);
    openedFolder.current = entry.itemId;
    // Chosen at once, so Play never starts what was chosen before; the listing then fills in the rest.
    start?.onChoose({
      libraryId: level.libraryId,
      itemId: entry.itemId,
      kind: 'folder',
      name: entry.name,
      trail: next.map(({ name }) => name),
      supportedFileCount: 0,
      firstFileName: null,
      unsupportedFileCount: 0,
      folderPath: levelPath(next),
      sort,
      ...(entry.coverItemId ? { coverItemId: entry.coverItemId } : {}),
    });
  };
  const openLibrary = (library: Library) => go([{ libraryId: library.id, folderId: null, name: library.name }], null);
  const navigate = (index: number) => go(levels.slice(0, index + 1), levels[index + 1]?.folderId ?? null);
  const retry = () => {
    focusedAtMove.current = document.activeElement;
    takesFocus.current = true;
    setAttempt((n) => n + 1);
  };
  /** The host first: a song chosen as soon as the songs are there is one of a library it knows as usable. */
  const publishAnswered = async () => {
    takesFocus.current = true;
    await onPublished?.();
    await libs.refresh();
  };

  const folder = ready && !libraryGone && !unpublished && !unavailable && !(failed !== null && failed.key === key) ? loaded?.folder : undefined;
  /** The open folder as one choice; null at a root, while it loads and without a playable file or a subfolder (BL-10). */
  const openChoice = folder ? folderChoice(levels, folder, sort, isMarked) : null;
  const fileChoice = (itemId: string): LibraryChoice | null => {
    const entry = folder?.entries.find((e) => e.itemId === itemId);
    if (!entry || !level) return null;
    const name = shownTitle(entry.title, entry.name);
    return {
      libraryId: level.libraryId,
      itemId,
      kind: 'file',
      name,
      trail: levels.map((l) => l.name),
      supportedFileCount: 1,
      firstFileName: name,
      unsupportedFileCount: 0,
      folderPath: levelPath(levels),
      sort,
      ...(entry.coverItemId ? { coverItemId: entry.coverItemId } : {}),
    };
  };
  const select = (itemId: string | null) => {
    if (start) {
      // Pressed again, the song is let go: the folder it lies in is chosen, as when it was opened.
      start.onChoose(itemId === null ? openChoice : fileChoice(itemId));
      return;
    }
    setPickedId(itemId);
    append?.onSelectionChange?.(itemId);
  };
  const whole = (() => {
    if (!start || !level || !folder) return undefined;
    const all = level.folderId === null ? (folder.entries.length > 0 ? rootChoice(level, sort) : null) : openChoice;
    if (!all) return undefined;
    const isChosen = chosen?.kind === all.kind && chosen.itemId === all.itemId;
    return { isChosen, onToggle: () => start.onChoose(isChosen ? null : all) };
  })();

  const changeSort = (next: LibrarySort) => {
    if (next === sort) {
      return;
    }
    takesFocus.current = false;
    setSort(next);
    setNotice('');
    if (start) {
      if (level) start.onPlaceChange?.({ libraryId: level.libraryId, path: levelPath(levels) }, next);
      // The songs after a chosen song follow in the order on screen (FR-AUDIO-014).
      // A song chosen in another folder keeps the order it was chosen in.
      if (chosen?.kind === 'file' && isSamePath(chosen.folderPath, levels)) start.onChoose({ ...chosen, sort: next });
      setChangeMessage(next === 'default' ? '' : intl.formatMessage({ id: 'playback.files.sortedBy' }, { sort: next }));
      return;
    }
    setPickedId(null);
    append?.onSelectionChange?.(null);
    setChangeMessage(intl.formatMessage({ id: 'components.library.sortChanged' }, { sort: next }));
  };

  // ---- What to show -------------------------------------------------------------------------
  if (libs.forbidden) {
    return null;
  }
  const isRoot = level?.folderId === null || unpublished !== null;
  const isChoosing = !isPreview && listReady && !level && libs.listed.length > 0;
  const heading = (unpublished ?? level)?.name ?? intl.formatMessage({ id: isChoosing ? 'libraries.pane.listLabel' : 'libraries.pane.files' });
  const isLost = libraryGone || unavailable;
  // Two libraries, or one left after the open one went: the way back to all of them (BL-4).
  const hasOthers = !isPreview && libs.listed.some((library) => library.id !== rootLevel?.libraryId);
  const hasWayBack = level !== undefined && hasOthers && (isRoot || isLost);

  let body: ReactNode;
  if (libs.status === 'loading') {
    body = (
      <>
        <SkeletonList
          statusText={intl.formatMessage({ id: 'libraries.pane.loadingLibraries' })}
          rows={0}
          slowMessage={intl.formatMessage({ id: 'libraries.pane.slow' })}
          onRetry={libs.retry}
        />
        <CoverSkeleton />
      </>
    );
  } else if (libs.status === 'failed') {
    body = (
      <ErrorAlert
        error={libs.error ?? normalizeNetworkError()}
        missing={intl.formatMessage({ id: 'libraries.pane.loadFailed' })}
        onRetry={libs.retry}
        fills
      />
    );
  } else if (isChoosing) {
    body = <LibraryList libraries={libs.listed} chosenId={choice?.libraryId} onOpen={openLibrary} />;
  } else if (!level || !rootLevel) {
    body = <p className={styles.note}>{intl.formatMessage({ id: 'libraries.pane.noneAvailable' })}</p>;
  } else if (libraryGone) {
    body = (
      <Alert
        variant="danger"
        title={
          isPreview
            ? intl.formatMessage({ id: 'libraries.pane.gonePreview' })
            : intl.formatMessage({ id: 'libraries.pane.goneUser' }, { name: rootLevel.name })
        }
      />
    );
  } else if (unavailable) {
    body = (
      <Alert
        variant="danger"
        title={
          isPreview
            ? intl.formatMessage({ id: 'libraries.pane.unreadable' }, { name: rootLevel.name })
            : intl.formatMessage({ id: 'libraries.pane.unavailable' })
        }
        body={isPreview ? undefined : intl.formatMessage({ id: 'libraries.pane.unavailableBody' })}
      />
    );
  } else if (unpublished) {
    body = <UnpublishedLibrary key={unpublished.id} library={unpublished} onAnswer={publishAnswered} />;
  } else if (failed !== null && failed.key === key) {
    body = <ErrorAlert error={failed.error} onRetry={retry} fills />;
  } else {
    body = (
      <>
        {fixedLibrary && !fixedLibrary.published ? (
          <Alert
            variant="info"
            title={intl.formatMessage({ id: 'libraries.pane.unpublished' }, { name: fixedLibrary.name })}
          />
        ) : null}
        {notice ? <p role="status" className={styles.note}>{notice}</p> : null}
        {live.failure ? <ErrorAlert error={live.failure} onRetry={live.retry} /> : null}
        <LibraryBrowser
          mode={mode}
          libraryId={level.libraryId}
          name={level.name}
          place={level}
          isRoot={isRoot}
          entries={entries}
          isLoading={!ready}
          isBusy={append?.isChoosePending === true}
          selectedId={selectedId}
          chosenFolderId={start ? folderTowards(chosen, levels) : null}
          onSelect={select}
          onOpenFolder={openFolder}
          whole={whole}
          onFilter={setFiltered}
          onRetryLoad={retry}
          focusFolderId={focusFolder}
          sort={sort}
          onSortChange={changeSort}
        />
        {loaded !== null && loaded.key !== key ? <SlowLoadNotice key={key} onRetry={retry} /> : null}
        <p role="status" className={changeMessage ? styles.note : styles.visuallyHidden}>
          {changeMessage ||
            (folder
              ? intl.formatMessage(
                  { id: 'libraries.pane.summary' },
                  {
                    name: level.name,
                    files: folder.entries.filter((e) => e.type === 'file').length,
                    folders: folder.entries.filter((e) => e.type === 'folder').length,
                  },
                )
              : '')}
        </p>
      </>
    );
  }

  return (
    <div ref={paneRef} tabIndex={-1} className={joinClasses(styles.pane, !isPreview && styles.fill)}>
      <div ref={scrollRef} className={isPreview ? styles.flow : styles.scroll} data-pane-scroll="">
        <div className={styles.top} data-root={(isRoot && !hasWayBack) || !level || undefined} data-back={hasWayBack || undefined}>
          {hasWayBack ? (
            <Button variant="quiet" onPress={() => go([], null)}>
              <span aria-hidden="true">‹</span> {intl.formatMessage({ id: 'libraries.pane.all' })}
            </Button>
          ) : null}
          <h3 ref={headingRef} tabIndex={-1} className={styles.heading}>
            {heading}
          </h3>
          {level && !isRoot && !isLost ? <LibraryBreadcrumbs trail={levels.map(({ name }) => ({ name }))} onNavigate={navigate} /> : null}
        </div>
        {body}
      </div>
      {append ? (
        <AppendFoot
          statusMessage={append.statusMessage}
          option={openChoice && pickedId === null ? append.folderOption : null}
          isPending={append.isChoosePending === true}
          file={pickedId === null ? null : fileChoice(pickedId)}
          folder={openChoice}
          filtered={filtered}
          onAdd={append.onChoose}
          onDone={append.onDone}
        />
      ) : null}
    </div>
  );
}

/** Scrolls a chosen cover or song into sight. One outside the window is not in the page: its place is worked out. */
function revealChosen(scroller: HTMLElement | null, entries: LibraryFolder['entries'], itemId: string | null) {
  const entry = entries.find((candidate) => candidate.itemId === itemId);
  if (!scroller || !entry) return;
  const rows = [...scroller.querySelectorAll<HTMLElement>('[role="row"]')];
  const same = entries.filter(({ type }) => type === entry.type);
  const row = rows.find(({ dataset }) => dataset.key === itemId);
  const list = rows.find(({ dataset }) => dataset.key === same[0]?.itemId)?.closest('[role="grid"]');
  const frame = scroller.getBoundingClientRect();
  const box = (row ?? list)?.getBoundingClientRect();
  if (!box) return;
  const top = row ? box.top : box.top + (box.height * same.indexOf(entry)) / same.length;
  if (top >= frame.top && (row ? box.bottom : top) <= frame.bottom) return;
  // Only the covers scroll (scrollIntoView could move the page too).
  scroller.scrollTop += top - frame.top - scroller.clientHeight / 3;
}

/** Keeps it in sight for a few frames: tiles outside the window stand at estimated heights until they are measured. */
function keepRevealed(reveal: () => void): () => void {
  let left = 12;
  let frame = 0;
  const step = () => {
    reveal();
    left -= 1;
    if (left > 0) frame = window.requestAnimationFrame(step);
  };
  frame = window.requestAnimationFrame(step);
  return () => window.cancelAnimationFrame(frame);
}

interface AppendFootProps {
  readonly statusMessage: string | undefined;
  readonly option: ReactNode;
  readonly isPending: boolean;
  /** The picked file. */
  readonly file: LibraryChoice | null;
  /** The open folder, when it can be added whole. */
  readonly folder: LibraryChoice | null;
  readonly filtered: number | null;
  readonly onAdd: (choice: LibraryChoice) => void;
  readonly onDone: () => void;
}

/** The foot of the append dialog: add the picked file or the open folder, and Done (QU-11, BL-8, BL-9a). */
function AppendFoot({ statusMessage, option, isPending, file, folder, filtered, onAdd, onDone }: AppendFootProps) {
  const intl = useIntl();
  const reasonId = useId();
  const [pressed, setPressed] = useState<LibraryChoice['kind'] | null>(null);
  const add = (choice: LibraryChoice | null) => {
    if (!choice) return;
    setPressed(choice.kind);
    onAdd(choice);
  };
  const hasReason = !file && !folder && !isPending;
  return (
    <div className={styles.foot}>
      {statusMessage ? (
        <p role="status" className={styles.note}>
          {statusMessage}
        </p>
      ) : null}
      {hasReason && !statusMessage ? (
        <p id={reasonId} className={styles.note}>
          {intl.formatMessage({ id: 'playback.append.reason' })}
        </p>
      ) : null}
      {option}
      <div className={styles.actions}>
        <Button variant="quiet" onPress={onDone}>
          {intl.formatMessage({ id: 'common.action.done' })}
        </Button>
        {folder ? (
          <Button
            variant="secondary"
            isPending={isPending && pressed === 'folder'}
            isDisabled={isPending && pressed !== 'folder'}
            onPress={() => add(folder)}
          >
            {filtered
              ? intl.formatMessage({ id: 'components.library.addAllNotOnly' }, { name: folder.name, count: filtered })
              : intl.formatMessage({ id: 'components.library.addAll' }, { name: folder.name })}
          </Button>
        ) : null}
        <Button
          variant="primary"
          aria-describedby={hasReason ? reasonId : undefined}
          isPending={isPending && pressed === 'file'}
          isDisabled={!file || (isPending && pressed !== 'file')}
          onPress={() => add(file)}
        >
          {intl.formatMessage({ id: 'components.library.addFile' })}
        </Button>
      </div>
    </div>
  );
}
