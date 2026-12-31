import { type ApiResult, callApi, type Library, type LibraryFolder, type LibrarySort, type MotifApiClient, type MusicSelection, type MusicSongRef, shownTitle } from '../../../api';
import type { PlayChoice } from '../../playback/playMemory';
import type { PanePathLevel } from '../LibraryBrowserPane';
import { isUsableLibrary } from '../useUsableLibraries';

/** What the Library starts or adds: a file, a folder, or a whole library (no `itemId`). */
export interface LibraryItem {
  readonly kind: 'file' | 'folder' | 'library';
  readonly libraryId: string;
  readonly itemId?: string | undefined;
  /** The name shown: a file's title, else its file name. */
  readonly name: string;
  /** The artist of a song, shown below its title. */
  readonly artist?: string | undefined;
  /** The levels from the library to the open folder, which lists the item (or is it). */
  readonly path: readonly PanePathLevel[];
  /** The sort on screen. */
  readonly sort: LibrarySort;
}

/** What a music view starts or adds: every song it shows, named by its selection (ADR 0182). */
export interface MusicItem {
  readonly kind: 'music';
  readonly name: string;
  readonly artist?: string | undefined;
  readonly selection: MusicSelection;
  /** The song to begin with; the others of the selection follow. */
  readonly startAt?: MusicSongRef | undefined;
  readonly shuffle?: boolean | undefined;
  /** Songs like it follow. */
}

export type PlayItem = LibraryItem | MusicItem;

/** What reading the item again before a start says. */
export type ItemCheck =
  | { readonly kind: 'ready'; readonly choice: PlayChoice | null }
  /** A folder or library with neither a playable file nor a folder in it. */
  | { readonly kind: 'no_songs' }
  | { readonly kind: 'unsupported' }
  | { readonly kind: 'gone' };

/** Whether music can start from a library now: used by this user, enabled and there. */
export function canPlayFrom(library: Library): boolean {
  return isUsableLibrary(library) && library.availability !== 'unavailable';
}

export function playKey(item: PlayItem): string {
  return item.kind === 'music'
    ? JSON.stringify([item.selection, item.startAt, item.shuffle])
    : `${item.libraryId}|${item.itemId ?? ''}`;
}

/** The levels down to the item itself, for a folder that is listed in the open one. */
function pathOf(item: LibraryItem): readonly PanePathLevel[] {
  const last = item.path[item.path.length - 1];
  return item.kind !== 'folder' || item.itemId === undefined || last?.folderId === item.itemId
    ? item.path
    : [...item.path, { folderId: item.itemId, name: item.name }];
}

function checkOf(item: LibraryItem, folder: LibraryFolder): ItemCheck {
  const files = folder.entries.filter(({ type }) => type === 'file');
  const playable = files.filter(({ supported }) => supported !== false);
  const hasFolders = folder.entries.length > files.length;
  const path = pathOf(item);
  const common = {
    libraryId: item.libraryId,
    name: item.name,
    trail: path.map(({ name }) => name),
    folderPath: path,
    sort: item.sort,
  };
  if (item.kind === 'file' && item.itemId !== undefined) {
    const file = files.find(({ itemId }) => itemId === item.itemId);
    if (!file) return { kind: 'gone' };
    if (file.supported === false) return { kind: 'unsupported' };
    return {
      kind: 'ready',
      choice: {
        ...common,
        kind: 'file',
        itemId: item.itemId,
        supportedFileCount: 1,
        firstFileName: shownTitle(file.title, file.name),
        unsupportedFileCount: 0,
      },
    };
  }
  // The songs of every folder below play too, so only an empty one is refused here (D-224, D-251).
  if (playable.length === 0 && !hasFolders) return { kind: 'no_songs' };
  const [first] = playable;
  const counts = {
    supportedFileCount: playable.length,
    firstFileName: first ? shownTitle(first.title, first.name) : null,
    unsupportedFileCount: files.length - playable.length,
  };
  return {
    kind: 'ready',
    choice:
      item.itemId === undefined
        ? { ...common, ...counts, kind: 'library' }
        : { ...common, ...counts, kind: 'folder', itemId: item.itemId, hasFolders },
  };
}

/**
 * Reads the folder that will play, or the one that lists the file, before anything is stopped. A music view was
 * just read from the index, which holds songs that play: there is nothing to look at again.
 */
export async function readItem(api: MotifApiClient, item: PlayItem): Promise<ApiResult<ItemCheck>> {
  if (item.kind === 'music') return { ok: true, status: 200, data: { kind: 'ready', choice: null } };
  const folderId = item.kind === 'file' ? item.path[item.path.length - 1]?.folderId : item.itemId;
  const read = await callApi(() =>
    api.client.GET('/libraries/{libraryId}/items', {
      params: {
        path: { libraryId: item.libraryId },
        query: { ...(folderId ? { folderId } : {}), ...(item.sort === 'default' ? {} : { sort: item.sort }) },
      },
    }),
  );
  return read.ok ? { ...read, data: checkOf(item, read.data) } : read;
}
