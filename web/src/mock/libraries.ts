import type { EntitySymbol, Library, LibraryEntry, LibraryFolder, LibrarySort, PlaybackSession } from '../api';
import type { EventAudience } from './events';
import { newId, toIso } from './ids';
import { folderImageRank, MockLibraryFiles } from './libraryFiles';
import { mockCoverPng, type MockLibraryAvailability, type MockLibraryKind, type MockLibrarySeed, type MockNodeSeed } from './libraryFixtures';
import type { MockStore } from './store';
import type { MockAccount } from './world';

/** One file or folder of a library. Its ID is opaque and never reveals a path (FR-AUDIO-013). */
export interface MockNode {
  readonly id: string;
  name: string;
  readonly type: 'file' | 'folder';
  /** Files only: true, false, or null for "the server gives no opinion" (the member is then absent). */
  readonly supported: boolean | null;
  /** The folder it is in; null at the library root. */
  readonly parentId: string | null;
  /** Last change in ms since the epoch; for an uploaded file the time of the upload (drives `sort=newest`). */
  modifiedAt: number;
  /** A folder image (`cover`, `folder` or `front`, JPEG or PNG): never listed, named by the folder's `coverItemId` (FR-AUDIO-021). */
  readonly folderImage: boolean;
  /** An audio file with a picture inside; the folder's `embedded` cover when it has no folder image. */
  readonly embeddedCover: boolean;
  /** The bytes of an uploaded image (what getLibraryCover serves, FEAT-021.20). */
  image?: { readonly mime: string; readonly bytes: Uint8Array };
  /** Which mock picture stands for this file's image (seeds only; `mockCoverPng`). */
  readonly art?: number;
  /** Files only: the title and artist tags the server reads (D-228); absent when untagged. */
  readonly title?: string;
  readonly artist?: string;
}

export interface MockLibrary {
  readonly id: string;
  name: string;
  /** The chosen symbol; null while none is chosen (D-269). */
  symbol?: EntitySymbol | null;
  readonly kind: MockLibraryKind;
  rootPath: string;
  expectedMountSource: string | null;
  enabled: boolean;
  published: boolean;
  availability: MockLibraryAvailability;
  availabilityCheckedAt: string | null;
  /** The server created the folder on its own storage; deleting the library deletes its files (FR-AUDIO-019). */
  readonly serverCreated: boolean;
  /** Whether the root was writable at the last check; never true for a share. */
  writable: boolean;
  /** The last change of the root folder in ms since the epoch; the root has no node. */
  rootModifiedAt: number;
  /** Every file and folder of the library, in no particular order. */
  readonly nodes: Map<string, MockNode>;
  /** The saved manual order per folder (key: the folder's item ID, '' for the root); absent means filename order (DR-AUDIO-004). */
  readonly orders: Map<string, string[]>;
}

/** A file a start or an append can play (FR-AUDIO-014): its library, item ID and display name. */
export interface PlayableFile {
  readonly libraryId: string;
  readonly itemId: string;
  readonly fileName: string;
  /** The file's title and artist tags at the time it is queued (D-228); absent when untagged. */
  readonly title?: string;
  readonly artist?: string;
  /** The file's cover at the time it is queued (folder image, else its own embedded picture; FR-AUDIO-021). */
  readonly coverItemId?: string;
  /** The names of the folders that hold the file, outermost first; empty in the root (`QueueItem.folderNames`, D-207). */
  readonly folderNames: readonly string[];
}

/** The most files one start or addition takes from a folder or library (D-224, D-251). */
export const QUEUE_ITEM_LIMIT = 5000;

/** How a folder's files are put in order for a queue (FR-AUDIO-014, FR-AUDIO-020): a sort, or `shuffle` (the caller shuffles). */
export interface ResolveOptions {
  readonly sort?: LibrarySort;
  /** A file only: the files after it in its folder follow. */
  readonly continueFolder?: boolean | undefined;
}

/** What a file or folder item resolves to: the files to queue, in the order they play. */
export interface ResolvedItem {
  readonly kind: 'file' | 'folder';
  readonly name: string;
  /** A file: itself, with `continueFolder` also the files after it. A folder: the supported files of it and its subfolders, folder by folder. */
  readonly files: readonly PlayableFile[];
  /** A folder: the entries that were left out because they are marked unsupported. */
  readonly skippedCount: number;
  /** A folder: it holds more files than the limit, so the rest is left out (D-251). */
  readonly limited: boolean;
}

/** Answers "which sessions' queues reference this library?" (C6.2 registers the file-session store here). */
export type LibraryUseCheck = (libraryId: string) => readonly string[];

/** What the mock's availability check answers for a root (FR-AUDIO-015): roots under /mnt/offline are not mounted. */
export const OFFLINE_ROOT_PREFIX = '/mnt/offline';

/** What the mock's root check answers (E1 "not a readable directory"): roots under /nonexistent are missing. */
export const MISSING_ROOT_PREFIX = '/nonexistent';

/** What the mock's root check answers for a root the server may not read (libraries Q3 `not_readable`). */
export const UNREADABLE_ROOT_PREFIX = '/unreadable';

/** `user:secret@host`, `//user@nas/...` and `password=` style options: a path or mount source must carry no credentials (libraries Q3). */
export function carriesCredentials(value: string): boolean {
  return /\/\/[^/\s]*@/.test(value) || /[^\s/@:]+:[^\s/@]+@/.test(value) || /(^|[,;\s])(password|passwd|pass|pwd|credentials)=/i.test(value);
}

/** Where the mock's server keeps the folders of server-created libraries (ADR 0063); a typed root inside it is refused. */
export const SERVER_STORAGE_ROOT = '/var/lib/motif/library-data';

/** What the mock's write check answers: roots under /mnt/readonly are not writable, so no upload is possible there. */
export const READONLY_ROOT_PREFIX = '/mnt/readonly';

/** The answer of the `use:library` and `manage:library` gates (FR-PERM-004, FR-PERM-006). */
export type LibraryGate =
  | { readonly library: MockLibrary }
  | { readonly error: 'not_found' | 'forbidden' };

/** The mtime of seeded entries starts here. */
const SEED_EPOCH_MS = Date.parse('2026-11-01T00:00:00Z');

/** The extensions that make a folder an album (the server's `isAudioName`, ADR 0141). */
const AUDIO_NAME = /\.(mp3|flac|m4a|m4b|mp4|wav|ogg|opus|aac)$/i;

/** The most covers `Library.newestCovers` names (FR-AUDIO-021). */
const NEWEST_COVERS_LIMIT = 4;

const names = new Intl.Collator('en', { numeric: true, sensitivity: 'accent' });

/** Displayed filename order (`LibrarySort`, ADR 0179): ä beside a, 2 before 10, the original name as tie-break. */
export function compareNames(a: string, b: string): number {
  const folded = names.compare(a, b);
  if (folded !== 0) {
    return folded;
  }
  return a < b ? -1 : a > b ? 1 : 0;
}

/**
 * The libraries of the mock and their rules (C6.1): the one source of "which libraries exist, who
 * sees them, what is in them", for the library administration (listLibraries .. publishLibrary) and
 * the folder browser (browseLibrary). The C6.2 file-session and queue store builds on it: it asks
 * `isInUse` before a path change, unpublish, disable or delete (register with `addUseCheck`), and
 * resolves queue items with `resolveItem` / `usableByReaders`.
 *
 * Events: `library` (`resource_changed`, `resource_deleted`) to administrators and, while the
 * library is or was published, to every user who may browse libraries (FR-AUDIO-013).
 */
export class MockLibraries {
  readonly libraries: MockLibrary[] = [];
  private nextItem = 1;
  private lastStamp = 0;
  /** The most files a folder or library gives a queue; a test lowers it instead of adding thousands of files. */
  queueLimit = QUEUE_ITEM_LIMIT;
  /** Set by the control `cutLibraryCovers`: how many covers a folder's first answer still carries. */
  private coverCut: { readonly keep: number; readonly folders: Set<string> } | null = null;
  /** Upload, new folder, removal and order (FEAT-021.11). */
  readonly files = new MockLibraryFiles(this);
  private readonly useChecks: LibraryUseCheck[] = [];
  /** Libraries a test marks as used (the file-session store does not exist until C6.2). */
  private readonly forcedInUse = new Set<string>();

  constructor(
    private readonly store: MockStore,
    seeds: readonly MockLibrarySeed[],
  ) {
    for (const seed of seeds) {
      const library: MockLibrary = {
        id: seed.id,
        name: seed.name,
        kind: seed.kind,
        rootPath: seed.rootPath,
        expectedMountSource: seed.expectedMountSource,
        enabled: seed.enabled,
        published: seed.published,
        availability: seed.availability,
        availabilityCheckedAt: seed.availabilityCheckedAt,
        serverCreated: seed.serverCreated === true,
        writable: seed.kind === 'server_folder' && seed.writable === true,
        rootModifiedAt: SEED_EPOCH_MS,
        nodes: new Map(),
        orders: new Map(),
      };
      this.addTree(library, null, seed.tree);
      this.libraries.push(library);
    }
  }

  /* ------------------------------- reads ------------------------------- */

  find(libraryId: string): MockLibrary | undefined {
    return this.libraries.find((library) => library.id === libraryId);
  }

  /** The libraries ordered by name (listLibraries). */
  ordered(): MockLibrary[] {
    return [...this.libraries].sort((a, b) => compareNames(a.name, b.name));
  }

  /** The case-insensitive name clash of createLibrary and updateLibrary. */
  nameTaken(name: string, exceptId?: string): boolean {
    return this.libraries.some(
      (other) => other.id !== exceptId && other.name.toLowerCase() === name.toLowerCase(),
    );
  }

  /** Whether the user holds Use on at least one playback target (speaker, room or speaker group). */
  hasPlaybackUse(account: MockAccount): boolean {
    if (account.isAdmin) {
      return true;
    }
    const { effective } = this.store.permissions.userRights(account);
    return effective.speakers.length + effective.rooms.length + effective.speakerGroups.length > 0;
  }

  /** `library_browse` (D-075, D-176): an administrator, Use on any playback target, or a grant on any library. */
  canBrowse(account: MockAccount): boolean {
    if (account.isAdmin) {
      return true;
    }
    const { effective } = this.store.permissions.userRights(account);
    return (
      effective.speakers.length + effective.rooms.length + effective.speakerGroups.length + effective.libraries.length >
      0
    );
  }

  /** What a reader may use: published, enabled and available (listLibraries, startPlayback, append). */
  usableByReaders(library: MockLibrary): boolean {
    return library.published && library.enabled && library.availability === 'available';
  }

  /**
   * The caller's effective rights on one library (FR-PERM-003, D-176). Use: administrator, a grant
   * (direct or through a user group), or the D-075 publication path (published and enabled, for a
   * caller with Use on a playback target; an unavailable library is then still "seen" and browsing
   * answers `409`, while the list leaves it out). Manage: administrator or a grant with Manage.
   */
  rightsOf(account: MockAccount, library: MockLibrary): { use: boolean; manage: boolean } {
    if (!account.isAdmin && !library.enabled) {
      // A disabled library is invisible and unusable for anyone but an administrator (FR-AUDIO-013).
      return { use: false, manage: false };
    }
    const granted = this.store.permissions.rightsOn(account, 'libraries', library.id);
    const published = library.published && library.enabled && this.hasPlaybackUse(account);
    return { use: granted.use || published, manage: granted.manage };
  }

  /** Whether the library comes into the caller's list: administrators all, grant holders every granted one, others the usable published ones. */
  private listedFor(account: MockAccount, library: MockLibrary): boolean {
    if (account.isAdmin) {
      return true;
    }
    if (!library.enabled) {
      return false;
    }
    if (this.store.permissions.rightsOn(account, 'libraries', library.id).use) {
      return true;
    }
    return this.usableByReaders(library) && this.hasPlaybackUse(account);
  }

  /**
   * The `use:library` gate: the library with effective Use, `not_found` when it does not exist or
   * the caller has no Use (FR-PERM-004, FR-PERM-005; also for a caller who may not browse at all).
   */
  requireLibraryUse(account: MockAccount, libraryId: string): LibraryGate {
    const library = this.find(libraryId);
    if (library === undefined || !this.rightsOf(account, library).use) {
      return { error: 'not_found' };
    }
    return { library };
  }

  /**
   * The `manage:library` gate (FEAT-021.11 calls it): `not_found` without Use, `forbidden` with Use
   * but without Manage (FR-PERM-006), the library otherwise.
   */
  requireLibraryManage(account: MockAccount, libraryId: string): LibraryGate {
    const gate = this.requireLibraryUse(account, libraryId);
    if ('error' in gate) {
      return gate;
    }
    return this.rightsOf(account, gate.library).manage ? gate : { error: 'forbidden' };
  }

  /** Whether the caller can upload, make folders and remove items now: Manage on a writable server folder (FR-AUDIO-018). */
  canUpload(account: MockAccount, library: MockLibrary): boolean {
    return library.kind === 'server_folder' && library.writable && this.rightsOf(account, library).manage;
  }

  /** The projection per caller: administrators see every field, others only id, name, published, availability, rights, canUpload and the newest covers. */
  viewFor(account: MockAccount, library: MockLibrary): Library {
    const newestCovers = this.newestCovers(library);
    const base = {
      id: library.id,
      name: library.name,
      symbol: library.symbol ?? null,
      published: library.published,
      rights: this.rightsOf(account, library),
      canUpload: this.canUpload(account, library),
      availability: library.availability,
      ...(newestCovers.length === 0 ? {} : { newestCovers }),
    };
    if (account.isAdmin) {
      return {
        ...base,
        kind: library.kind,
        rootPath: library.rootPath,
        serverCreated: library.serverCreated,
        writable: library.writable,
        expectedMountSource: library.expectedMountSource,
        enabled: library.enabled,
        availabilityCheckedAt: library.availabilityCheckedAt,
      };
    }
    return base;
  }

  /**
   * The cover items of the newest albums, newest first (FR-AUDIO-021, D-252, D-256, ADR 0141). An album is
   * a folder, the root included, that directly holds an audio file; the newest is the one whose
   * folder changed last, then by name. Albums without a cover are passed over, hidden folders are not
   * entered. Computed at once: the mock has no background look. None while the library is not
   * available.
   */
  private newestCovers(library: MockLibrary): string[] {
    if (library.availability !== 'available') {
      return [];
    }
    const albums: { name: string; modifiedAt: number; itemId: string }[] = [];
    const visit = (folderId: string | null, name: string, modifiedAt: number): void => {
      const children = this.childrenOf(library, folderId);
      if (children.some((child) => child.type === 'file' && AUDIO_NAME.test(child.name))) {
        const cover = this.coverOf(library, folderId);
        if (cover !== undefined) {
          albums.push({ name, modifiedAt, itemId: cover.itemId });
        }
      }
      for (const child of children) {
        if (child.type === 'folder' && !child.name.startsWith('.')) {
          visit(child.id, child.name, child.modifiedAt);
        }
      }
    };
    visit(null, '', library.rootModifiedAt);
    return albums
      .sort((a, b) => b.modifiedAt - a.modifiedAt || compareNames(a.name, b.name))
      .slice(0, NEWEST_COVERS_LIMIT)
      .map((album) => album.itemId);
  }

  /** The libraries listLibraries shows the caller, ordered by name. */
  visibleTo(account: MockAccount): Library[] {
    return this.ordered()
      .filter((library) => this.listedFor(account, library))
      .map((library) => this.viewFor(account, library));
  }

  /**
   * The entries of one folder in the requested sort (default: the saved order, else filename order);
   * undefined when the folder is not a folder of the library. The folder image is not an entry; it
   * is named by `coverItemId` (FR-AUDIO-021). `modifiedAt` is on every entry (FR-AUDIO-020).
   */
  folderView(library: MockLibrary, folderId: string | null, sort: LibrarySort = 'default'): LibraryFolder | undefined {
    let parentFolderId: string | null = null;
    if (folderId !== null) {
      const folder = library.nodes.get(folderId);
      if (folder === undefined || folder.type !== 'folder') {
        return undefined;
      }
      // Q4 of browse-library: a folder directly under the root has a null parent, like the root itself.
      parentFolderId = folder.parentId;
    }
    const entries = this.childrenOf(library, folderId, sort).map((node): LibraryEntry => {
      const entry: LibraryEntry = {
        itemId: node.id,
        name: node.name,
        type: node.type,
        modifiedAt: toIso(node.modifiedAt),
      };
      if (node.type === 'file' && node.supported !== null) {
        entry.supported = node.supported;
      }
      if (node.title !== undefined) {
        entry.title = node.title;
      }
      if (node.artist !== undefined) {
        entry.artist = node.artist;
      }
      const cover = node.type === 'folder' ? this.coverOf(library, node.id) : this.fileCoverOf(library, node);
      if (cover !== undefined) {
        entry.coverItemId = cover.itemId;
      }
      return entry;
    });
    const view: LibraryFolder = {
      libraryId: library.id,
      folderId,
      parentFolderId,
      order: this.hasSavedOrder(library, folderId) ? 'custom' : 'name',
      sort,
      entries,
    };
    const cover = this.coverOf(library, folderId);
    if (cover !== undefined) {
      view.coverItemId = cover.itemId;
      view.coverKind = cover.kind;
    }
    this.cutCovers(view);
    return view;
  }

  /**
   * Control: the time for covers runs out on the first answer of each folder (ADR 0158): it keeps
   * the first `keep` and says `coversIncomplete`; the next read has them all.
   */
  cutFirstCovers(keep: number): void {
    this.coverCut = { keep, folders: new Set() };
  }

  private cutCovers(view: LibraryFolder): void {
    const key = `${view.libraryId}|${view.folderId ?? ''}`;
    if (this.coverCut === null || this.coverCut.folders.has(key)) {
      return;
    }
    this.coverCut.folders.add(key);
    for (const entry of view.entries.filter(({ coverItemId }) => coverItemId !== undefined).slice(this.coverCut.keep)) {
      delete entry.coverItemId;
      view.coversIncomplete = true;
    }
  }

  /** Whether the folder (null: the root) has a saved manual order. */
  hasSavedOrder(library: MockLibrary, folderId: string | null): boolean {
    return library.orders.has(folderId ?? '');
  }

  /** The folder's cover: its folder image, else the first audio file with a picture inside (FR-AUDIO-021). */
  coverOf(library: MockLibrary, folderId: string | null): { itemId: string; kind: 'image' | 'embedded' } | undefined {
    const children = [...library.nodes.values()].filter((node) => node.parentId === folderId);
    const image = children.filter((node) => node.folderImage).sort((a, b) => folderImageRank(a.name) - folderImageRank(b.name))[0];
    if (image !== undefined) {
      return { itemId: image.id, kind: 'image' };
    }
    // As the server (ADR 0064 point 1): the first three supported audio files in name order are tried.
    const embedded = children
      .filter((node) => node.type === 'file' && !node.folderImage && node.supported !== false)
      .sort((a, b) => compareNames(a.name, b.name))
      .slice(0, 3)
      .find((node) => node.embeddedCover);
    return embedded === undefined ? undefined : { itemId: embedded.id, kind: 'embedded' };
  }

  /** A file's cover: its folder's cover when that is a folder image (the same item), otherwise its own embedded picture. */
  fileCoverOf(library: MockLibrary, file: MockNode): { itemId: string } | undefined {
    const folderCover = this.coverOf(library, file.parentId);
    if (folderCover?.kind === 'image') {
      return { itemId: folderCover.itemId };
    }
    return file.embeddedCover ? { itemId: file.id } : undefined;
  }

  /**
   * getLibraryCover: the picture an item ID stands for (FR-AUDIO-021): a folder image (its uploaded
   * bytes, else a drawn mock picture) or the picture embedded in an audio file.
   * Undefined for anything else. The media type follows the bytes; the ETag changes with the item's
   * last change.
   */
  coverImage(library: MockLibrary, itemId: string): { mime: string; bytes: Uint8Array; etag: string } | undefined {
    const node = library.nodes.get(itemId);
    if (node === undefined || node.type !== 'file') {
      return undefined;
    }
    let bytes: Uint8Array;
    // A picture without its own bytes is a drawn one: the seed's, else one per folder.
    const art = node.art ?? Number((node.parentId ?? node.id).slice(3));
    if (node.folderImage) {
      bytes = node.image?.bytes ?? mockCoverPng(art);
    } else if (node.embeddedCover) {
      bytes = mockCoverPng(art);
    } else {
      return undefined;
    }
    const mime = bytes[0] === 0x89 ? 'image/png' : 'image/jpeg';
    return { mime, bytes, etag: `"${node.id}-${node.modifiedAt}-${bytes.length}"` };
  }

  /** The next opaque item ID (new files and folders made by a write). */
  newItemId(): string {
    return `it-${this.nextItem++}`;
  }

  /** The time stamp of a write: the mock clock, and always later than the one before (so `newest` is stable). */
  stamp(): number {
    this.lastStamp = Math.max(this.store.getWorld().now(), this.lastStamp + 1000);
    return this.lastStamp;
  }

  /** A write inside a folder (null: the root) changes the folder's time, as on the server's disk. */
  touchFolder(library: MockLibrary, folderId: string | null, at: number): void {
    if (folderId === null) {
      library.rootModifiedAt = at;
      return;
    }
    const folder = library.nodes.get(folderId);
    if (folder !== undefined) {
      folder.modifiedAt = at;
    }
  }

  /**
   * C6.2 seam: a file or a folder item to the files a queue gets. A folder yields the files of it and
   * of its subfolders that are not marked unsupported (an absent flag counts as supported,
   * browse-library Q5; FR-AUDIO-014). Undefined when the item is missing.
   */
  resolveItem(libraryId: string, itemId: string, options: ResolveOptions = {}): ResolvedItem | undefined {
    const library = this.find(libraryId);
    const node = library?.nodes.get(itemId);
    if (library === undefined || node === undefined) {
      return undefined;
    }
    if (node.type === 'file') {
      // With `continueFolder` the supported files after it directly in its folder follow (D-264).
      const siblings = options.continueFolder === true ? this.childrenOf(library, node.parentId, options.sort ?? 'default') : [node];
      const at = siblings.findIndex((sibling) => sibling.id === node.id);
      const following = node.supported === false || at < 0 ? [] : siblings.slice(at).filter((sibling) => sibling.type === 'file');
      // As on the server the files are cut to the limit first, so unsupported ones count.
      const queued = following.slice(0, this.queueLimit).filter((sibling) => sibling.supported !== false);
      return {
        kind: 'file',
        name: node.name,
        files: queued.map((file) => this.playable(library, file)),
        skippedCount: 0,
        limited: following.length > this.queueLimit,
      };
    }
    return { kind: 'folder', name: node.name, ...this.walk(library, node.id, options.sort ?? 'default') };
  }

  /** A file start without `itemId` (D-207, D-224): the whole library. Undefined for an unknown library. */
  resolveRoot(libraryId: string, options: ResolveOptions = {}): ResolvedItem | undefined {
    const library = this.find(libraryId);
    return library === undefined ? undefined : { kind: 'folder', name: library.name, ...this.walk(library, null, options.sort ?? 'default') };
  }

  /**
   * The files of a folder (null: the root), folder by folder: its own first, then each subfolder
   * depth first, both in `sort` (D-251). As on the server, the limit counts every file the walk
   * meets, unsupported ones too, and the walk ends there (BUG-041).
   */
  private walk(library: MockLibrary, start: string | null, sort: LibrarySort): Pick<ResolvedItem, 'files' | 'skippedCount' | 'limited'> {
    const files: PlayableFile[] = [];
    let skippedCount = 0;
    let seen = 0;
    let limited = false;
    const visit = (folderId: string | null): void => {
      const children = this.childrenOf(library, folderId, sort);
      for (const file of children.filter((child) => child.type === 'file')) {
        if (seen >= this.queueLimit) {
          limited = true;
          return;
        }
        seen += 1;
        if (file.supported === false) {
          skippedCount += 1;
        } else {
          files.push(this.playable(library, file));
        }
      }
      for (const folder of children.filter((child) => child.type === 'folder')) {
        if (limited) {
          return;
        }
        visit(folder.id);
      }
    };
    visit(start);
    return { files, skippedCount, limited };
  }

  /** A file as a queue takes it: its cover and folder path at the time it is queued. */
  private playable(library: MockLibrary, file: MockNode): PlayableFile {
    const cover = this.fileCoverOf(library, file);
    const folderNames: string[] = [];
    for (let parentId = file.parentId; parentId !== null; ) {
      const parent = library.nodes.get(parentId);
      if (parent === undefined) {
        break;
      }
      folderNames.unshift(parent.name);
      parentId = parent.parentId;
    }
    return {
      libraryId: library.id,
      itemId: file.id,
      fileName: file.name,
      ...(file.title === undefined ? {} : { title: file.title }),
      ...(file.artist === undefined ? {} : { artist: file.artist }),
      ...(cover === undefined ? {} : { coverItemId: cover.itemId }),
      folderNames,
    };
  }

  /**
   * C6.2 seam for seeded queues: the item ID at a path of names below the library root (item IDs
   * are assigned at load, so a scenario names its queue items by path). Undefined when absent.
   */
  itemIdAt(libraryId: string, path: readonly string[]): string | undefined {
    const library = this.find(libraryId);
    if (library === undefined) {
      return undefined;
    }
    let parentId: string | null = null;
    let found: MockNode | undefined;
    for (const name of path) {
      found = [...library.nodes.values()].find((node) => node.parentId === parentId && node.name === name);
      if (found === undefined) {
        return undefined;
      }
      parentId = found.id;
    }
    return found?.id;
  }

  /** The display name of an item (a queue row shows it); undefined when it is gone. */
  itemName(libraryId: string, itemId: string): string | undefined {
    return this.find(libraryId)?.nodes.get(itemId)?.name;
  }

  /* ------------------------------- in use ------------------------------- */

  /** C6.2 registers its "a queue references this library" check here. */
  addUseCheck(check: LibraryUseCheck): void {
    this.useChecks.push(check);
  }

  /** A queue (or a test control) references the library: path, mount, enabling, unpublishing and deleting are refused (FR-AUDIO-012). */
  isInUse(libraryId: string): boolean {
    return this.forcedInUse.has(libraryId) || this.blockingSessionIds(libraryId).length > 0;
  }

  /** The sessions whose queues reference the library (`details.sessionIds` of `library_in_use`, D-207), ordered by ID. */
  blockingSessionIds(libraryId: string): string[] {
    return [...new Set(this.useChecks.flatMap((check) => check(libraryId)))].sort();
  }

  /**
   * Whether a queue references this file (FR-AUDIO-012): a current or pending item of a file
   * session, or the library is marked used by the control `setLibraryInUse`. Deleting it is then refused.
   */
  isItemQueued(libraryId: string, itemId: string): boolean {
    return this.forcedInUse.has(libraryId) || this.queuedIn(libraryId, itemId) !== undefined;
  }

  /**
   * The first file session whose queue has a row of the item, every row counted, a played one too
   * (as the server's `LibraryItemQueueSession`); undefined when no queue references it.
   */
  queuedIn(libraryId: string, itemId: string): PlaybackSession | undefined {
    const { playback } = this.store;
    return playback.sessions.find((session) => {
      if (!playback.files.isFileSession(session)) {
        return false;
      }
      return playback.files.queueOf(session).items.some((item) => item.libraryId === libraryId && item.itemId === itemId);
    });
  }

  /** Control: marks a library as used (or not) without a file session. */
  setInUse(libraryId: string, inUse: boolean): void {
    this.require(libraryId);
    if (inUse) {
      this.forcedInUse.add(libraryId);
    } else {
      this.forcedInUse.delete(libraryId);
    }
  }

  /* ------------------------------- writes ------------------------------- */

  /** The availability the mock's check answers for a root; the check runs when a library is created or re-pointed (libraries Q4). */
  checkAvailability(rootPath: string): MockLibraryAvailability {
    return rootPath.startsWith(OFFLINE_ROOT_PREFIX) ? 'unavailable' : 'available';
  }

  /** What the mock's write check answers: a server folder outside /mnt/offline and /mnt/readonly is writable; a share never is. */
  checkWritable(kind: MockLibraryKind, rootPath: string): boolean {
    return (
      kind === 'server_folder' &&
      !rootPath.startsWith(OFFLINE_ROOT_PREFIX) &&
      !rootPath.startsWith(READONLY_ROOT_PREFIX)
    );
  }

  /** A `server_folder` without `rootPath` is server-created: the folder is made on the server's own storage (ADR 0063). */
  create(input: {
    readonly name: string;
    readonly kind: MockLibraryKind;
    readonly rootPath?: string;
    readonly expectedMountSource: string | null;
    readonly enabled: boolean;
    readonly symbol?: EntitySymbol | null;
  }): MockLibrary {
    const id = newId(this.store.getWorld().now());
    const serverCreated = input.rootPath === undefined;
    const rootPath = input.rootPath ?? `${SERVER_STORAGE_ROOT}/${id}`;
    const library: MockLibrary = {
      id,
      name: input.name,
      symbol: input.symbol ?? null,
      kind: input.kind,
      rootPath,
      expectedMountSource: input.expectedMountSource,
      enabled: input.enabled,
      published: false, // New libraries are unpublished (D-075).
      availability: this.checkAvailability(rootPath),
      availabilityCheckedAt: toIso(this.store.getWorld().now()),
      serverCreated,
      writable: this.checkWritable(input.kind, rootPath),
      rootModifiedAt: this.store.getWorld().now(),
      nodes: new Map(),
      orders: new Map(),
    };
    this.libraries.push(library);
    this.emitChanged(library, false);
    return library;
  }

  /** Applies an update the route has validated; emits `library` only when something changed. */
  update(
    library: MockLibrary,
    change: {
      readonly name?: string;
      readonly rootPath?: string;
      readonly expectedMountSource?: string | null;
      readonly enabled?: boolean;
      readonly published?: false;
      readonly symbol?: EntitySymbol | null;
    },
  ): void {
    const wasPublished = library.published;
    const before = JSON.stringify([
      library.name,
      library.rootPath,
      library.expectedMountSource,
      library.enabled,
      library.published,
      library.symbol,
    ]);
    if (change.name !== undefined) {
      library.name = change.name;
    }
    if (change.symbol !== undefined) {
      library.symbol = change.symbol;
    }
    const repointed =
      (change.rootPath !== undefined && change.rootPath !== library.rootPath) ||
      (change.expectedMountSource !== undefined && change.expectedMountSource !== library.expectedMountSource);
    if (change.rootPath !== undefined) {
      library.rootPath = change.rootPath;
    }
    if (change.expectedMountSource !== undefined) {
      library.expectedMountSource = change.expectedMountSource;
    }
    if (change.enabled !== undefined) {
      library.enabled = change.enabled;
    }
    if (change.published === false) {
      library.published = false;
    }
    if (repointed) {
      this.recheck(library);
    }
    const after = JSON.stringify([
      library.name,
      library.rootPath,
      library.expectedMountSource,
      library.enabled,
      library.published,
      library.symbol,
    ]);
    if (before !== after) {
      this.emitChanged(library, wasPublished);
    }
  }

  publish(library: MockLibrary): void {
    if (library.published) {
      return;
    }
    library.published = true;
    this.emitChanged(library, false);
  }

  /**
   * Removes the library. A server-created library's files go with it, a typed root keeps its files
   * (FR-AUDIO-019, FR-AUDIO-015; the route has checked `deleteFiles`). Its grants disappear and the
   * holders hear a `rights` change (DR-PERM-002).
   */
  remove(library: MockLibrary): void {
    const audience = this.audience(library, library.published);
    const holders = this.store.permissions.useHolders('libraries', library.id);
    this.libraries.splice(this.libraries.indexOf(library), 1);
    this.forcedInUse.delete(library.id);
    if (library.serverCreated) {
      library.nodes.clear();
    }
    this.store.permissions.dropGrantsOn('libraries', library.id);
    this.store.getEventHub().emit(
      { type: 'resource_deleted', resourceType: 'library', resourceId: library.id },
      { audience },
    );
    for (const userId of holders) {
      this.store.emitRightsChanged(userId);
    }
  }

  /* ------------------------------- controls ------------------------------- */

  /** Control: another administrator deletes the library (even while used; it is a change from elsewhere). */
  deleteExternally(libraryId: string): void {
    this.remove(this.require(libraryId));
  }

  /** Control: another administrator publishes or unpublishes the library. */
  setPublishedExternally(libraryId: string, published: boolean): void {
    const library = this.require(libraryId);
    const was = library.published;
    library.published = published;
    this.emitChanged(library, was);
  }

  /** Control: another administrator enables or disables the library. */
  setEnabledExternally(libraryId: string, enabled: boolean): void {
    const library = this.require(libraryId);
    library.enabled = enabled;
    this.emitChanged(library, library.published);
  }

  /** Control: files and folders appear in a folder (null: the root); returns their item IDs in order. Emits `library`. */
  addEntries(libraryId: string, folderId: string | null, entries: readonly MockNodeSeed[]): string[] {
    const library = this.require(libraryId);
    if (folderId !== null && library.nodes.get(folderId)?.type !== 'folder') {
      throw new RangeError(`No folder ${folderId} in library ${libraryId}`);
    }
    const ids = entries.map((entry) => this.addNode(library, folderId, entry));
    this.touchFolder(library, folderId, this.stamp());
    this.emitChanged(library, library.published);
    return ids;
  }

  /** Control: a file or folder (with everything in it) disappears. Emits `library`. */
  removeEntry(libraryId: string, itemId: string): void {
    const library = this.require(libraryId);
    const removed = library.nodes.get(itemId);
    if (removed === undefined) {
      throw new RangeError(`No item ${itemId} in library ${libraryId}`);
    }
    const doomed = [itemId];
    for (let index = 0; index < doomed.length; index += 1) {
      for (const node of library.nodes.values()) {
        if (node.parentId === doomed[index]) {
          doomed.push(node.id);
        }
      }
    }
    for (const id of doomed) {
      library.nodes.delete(id);
      library.orders.delete(id);
    }
    this.touchFolder(library, removed.parentId, this.stamp());
    this.emitChanged(library, library.published);
  }

  /* ------------------------------- internals ------------------------------- */

  private require(libraryId: string): MockLibrary {
    const library = this.find(libraryId);
    if (library === undefined) {
      throw new RangeError(`No library ${libraryId}`);
    }
    return library;
  }

  private recheck(library: MockLibrary): void {
    library.availability = this.checkAvailability(library.rootPath);
    library.writable = this.checkWritable(library.kind, library.rootPath);
    library.availabilityCheckedAt = toIso(this.store.getWorld().now());
  }

  /**
   * The listed entries of a folder (the folder image is not one) in a sort; folders before files in
   * every sort (FR-AUDIO-020). `default`: the saved order, then the entries it does not name in
   * filename order; a saved ID that is gone is ignored (DR-AUDIO-004).
   */
  private childrenOf(library: MockLibrary, folderId: string | null, sort: LibrarySort = 'default'): MockNode[] {
    const children = [...library.nodes.values()].filter((node) => node.parentId === folderId && !node.folderImage);
    const byName = children.sort((a, b) => compareNames(a.name, b.name));
    let ordered: MockNode[];
    if (sort === 'newest') {
      ordered = [...byName].sort((a, b) => b.modifiedAt - a.modifiedAt);
    } else if (sort === 'default' && this.hasSavedOrder(library, folderId)) {
      const saved = (library.orders.get(folderId ?? '') ?? [])
        .map((id) => byName.find((node) => node.id === id))
        .filter((node): node is MockNode => node !== undefined);
      ordered = [...saved, ...byName.filter((node) => !saved.includes(node))];
    } else {
      ordered = byName;
    }
    return [...ordered.filter((node) => node.type === 'folder'), ...ordered.filter((node) => node.type === 'file')];
  }

  private addTree(library: MockLibrary, parentId: string | null, seeds: readonly MockNodeSeed[]): void {
    for (const seed of seeds) {
      this.addNode(library, parentId, seed);
    }
  }

  private addNode(library: MockLibrary, parentId: string | null, seed: MockNodeSeed): string {
    const id = this.newItemId();
    library.nodes.set(id, {
      id,
      name: seed.name,
      type: seed.type,
      supported: seed.type === 'file' ? (seed.supported === undefined ? true : seed.supported) : null,
      parentId,
      // Seeded entries get distinct, ascending times from 1 November 2026 (later ones are newer).
      modifiedAt: SEED_EPOCH_MS + Number(id.slice(3)) * 60_000,
      folderImage: seed.type === 'file' && seed.folderImage === true,
      embeddedCover: seed.type === 'file' && seed.embeddedCover === true,
      ...(seed.type === 'file' && seed.art !== undefined ? { art: seed.art } : {}),
      ...(seed.type === 'file' && seed.title !== undefined ? { title: seed.title } : {}),
      ...(seed.type === 'file' && seed.artist !== undefined ? { artist: seed.artist } : {}),
    });
    if (seed.type === 'folder') {
      this.addTree(library, id, seed.children);
    }
    return id;
  }

  /**
   * Who hears about a library: administrators always, and the users who may browse libraries while
   * the library is or was published (a reader's play sheet must drop a library that was unpublished).
   */
  private audience(library: MockLibrary, publishedNow: boolean, publishedBefore: boolean = publishedNow): EventAudience {
    // The holders of a library grant hear about it whatever its publication (FEAT-021.7).
    const holders = this.store.permissions.useHolders('libraries', library.id);
    if (!publishedNow && !publishedBefore) {
      return holders.length === 0 ? { admins: true } : { userIds: holders, admins: true };
    }
    const readers = this.store
      .getWorld()
      .accounts.filter((account) => !account.isAdmin && this.canBrowse(account))
      .map((account) => account.id);
    return { userIds: [...new Set([...readers, ...holders])].sort(), admins: true };
  }

  emitChanged(library: MockLibrary, wasPublished: boolean): void {
    this.store.getEventHub().emit(
      { type: 'resource_changed', resourceType: 'library', resourceId: library.id },
      { audience: this.audience(library, library.published, wasPublished) },
    );
  }
}
