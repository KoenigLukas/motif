import { MAX_ENTRY_PATH_BYTES, entryNameProblem as sharedEntryNameProblem, pathBytes } from '../api/entryName';
import type { MockLibraries, MockLibrary, MockNode } from './libraries';
import type { LibraryEntry } from '../api';

/**
 * The write side of the library mock (FEAT-021.11, D-176): upload, new folder, removal and manual
 * order, with the refusals the server makes (ADR 0063, ADR 0064). Nothing here knows HTTP; the
 * routes (`routes/libraryFiles.ts`) map the outcomes to the contract's answers.
 */

/** The largest upload the mock accepts; the integration stack uses the same 2 MiB. */
export const MOCK_MAX_UPLOAD_BYTES = 2 * 1024 * 1024;

/** More uploads than this at once answer `429 rate_limited` (ADR 0063). */
export const MOCK_MAX_CONCURRENT_UPLOADS = 4;

/** The names a folder image has, in the order the server prefers them (FR-AUDIO-021). */
export const FOLDER_IMAGE_STEMS: readonly string[] = ['cover', 'folder', 'front'];

export type UploadContent = { readonly kind: 'audio' | 'image'; readonly mime: string };

const startsWith = (bytes: Uint8Array, offset: number, ascii: string): boolean =>
  bytes.length >= offset + ascii.length && [...ascii].every((char, i) => bytes[offset + i] === char.charCodeAt(0));

/**
 * Judges the content by its first bytes, never by the file name (FR-AUDIO-018): WAV, FLAC, MP3
 * (an ID3 tag or a frame sync), M4A, Ogg; JPEG and PNG as images. Anything else is null.
 */
export function sniffContent(bytes: Uint8Array): UploadContent | null {
  if (startsWith(bytes, 0, 'RIFF') && startsWith(bytes, 8, 'WAVE')) {
    return { kind: 'audio', mime: 'audio/wav' };
  }
  if (startsWith(bytes, 0, 'fLaC')) {
    return { kind: 'audio', mime: 'audio/flac' };
  }
  if (startsWith(bytes, 0, 'ID3') || (bytes.length >= 2 && bytes[0] === 0xff && ((bytes[1] ?? 0) & 0xe0) === 0xe0)) {
    return { kind: 'audio', mime: 'audio/mpeg' };
  }
  if (startsWith(bytes, 4, 'ftyp')) {
    return { kind: 'audio', mime: 'audio/mp4' };
  }
  if (startsWith(bytes, 0, 'OggS')) {
    return { kind: 'audio', mime: 'audio/ogg' };
  }
  if (bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) {
    return { kind: 'image', mime: 'image/jpeg' };
  }
  if (bytes.length >= 4 && bytes[0] === 0x89 && bytes[1] === 0x50 && bytes[2] === 0x4e && bytes[3] === 0x47) {
    return { kind: 'image', mime: 'image/png' };
  }
  return null;
}

/** A real 1x1 PNG and a real 1x1 JPEG, so a browser decodes the mock's pictures (`naturalWidth > 0`). */
const PNG_1X1 = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==';
const JPEG_1X1 =
  '/9j/4AAQSkZJRgABAQEASABIAAD/2wBDAP//////////////////////////////////////////////////////////////////////////////////////wgALCAABAAEBAREA/8QAFBABAAAAAAAAAAAAAAAAAAAAAP/aAAgBAQABPxA=';

function decodeBase64(text: string): Uint8Array {
  return Uint8Array.from(atob(text), (c) => c.charCodeAt(0));
}

/** The first bytes of a file the sniffer accepts, for tests and fixtures (padded to 16 bytes). */
export function sampleBytes(kind: 'wav' | 'flac' | 'mp3' | 'mp3-sync' | 'm4a' | 'ogg' | 'jpeg' | 'png' | 'text', size = 16): Uint8Array<ArrayBuffer> {
  const heads: Record<typeof kind, number[]> = {
    wav: [...'RIFF'].map((c) => c.charCodeAt(0)).concat([0, 0, 0, 0], [...'WAVE'].map((c) => c.charCodeAt(0))),
    flac: [...'fLaC'].map((c) => c.charCodeAt(0)),
    mp3: [...'ID3'].map((c) => c.charCodeAt(0)),
    'mp3-sync': [0xff, 0xfb],
    m4a: [0, 0, 0, 0x18, ...[...'ftyp'].map((c) => c.charCodeAt(0))],
    ogg: [...'OggS'].map((c) => c.charCodeAt(0)),
    jpeg: [...decodeBase64(JPEG_1X1), 0xff, 0xd9], // the end-of-image marker closes the scan
    png: [...decodeBase64(PNG_1X1)],
    text: [...'hello'].map((c) => c.charCodeAt(0)),
  };
  const bytes = new Uint8Array(Math.max(size, heads[kind].length));
  bytes.set(heads[kind]);
  return bytes;
}

/**
 * The name rules of an upload and a new folder (ADR 0063), the same as the client's
 * (`api/entryName.ts`) and the server's. Null when the name is fine.
 */
export function entryNameFieldProblem(name: string): 'required' | 'invalid_format' | null {
  const problem = sharedEntryNameProblem(name);
  return problem === null ? null : problem === 'empty' ? 'required' : 'invalid_format';
}

/** The extensions a folder image may have (as the server's `IsFolderImageName`). */
const FOLDER_IMAGE_EXTENSIONS: readonly string[] = ['.jpg', '.jpeg', '.png'];

/** The priority of a name as folder image (0 = cover, 1 = folder, 2 = front), or -1 when it is not one: cover, folder or front with the extension jpg, jpeg or png, in any case. */
export function folderImageRank(name: string): number {
  const lower = name.toLowerCase();
  return FOLDER_IMAGE_STEMS.findIndex((stem) => FOLDER_IMAGE_EXTENSIONS.some((extension) => lower === `${stem}${extension}`));
}

/** What a test or a browser run changes about uploads (`setLibraryUploadBehavior`). */
export interface MockUploadBehavior {
  /** Every upload takes this long before it is stored (an abort during it keeps nothing). */
  readonly delayMs?: number;
  /** While true, every upload answers `507 storage_full`. */
  readonly storageFull?: boolean;
  /** The Nth upload from now on (1-based, counted after the gates) answers `507 storage_full`; null clears it. */
  readonly failNth?: number | null;
  /** The size above which an upload answers `413 body_too_large`. */
  readonly maxBytes?: number;
  /** The number of uploads in progress above which a new one answers `429 rate_limited`. */
  readonly maxConcurrent?: number;
}

export class MockLibraryFiles {
  maxBytes = MOCK_MAX_UPLOAD_BYTES;
  maxConcurrent = MOCK_MAX_CONCURRENT_UPLOADS;
  delayMs = 0;
  storageFull = false;
  private failNth: number | null = null;
  private attempts = 0;
  private inFlight = 0;

  constructor(private readonly libraries: MockLibraries) {}

  /** Test hook: changes how uploads behave until the store is reset. */
  configure(behavior: MockUploadBehavior): void {
    if (behavior.delayMs !== undefined) {
      this.delayMs = behavior.delayMs;
    }
    if (behavior.storageFull !== undefined) {
      this.storageFull = behavior.storageFull;
    }
    if (behavior.failNth !== undefined) {
      this.failNth = behavior.failNth;
      this.attempts = 0;
    }
    if (behavior.maxBytes !== undefined) {
      this.maxBytes = behavior.maxBytes;
    }
    if (behavior.maxConcurrent !== undefined) {
      this.maxConcurrent = behavior.maxConcurrent;
    }
  }

  /**
   * Takes one place among the running uploads; null when `maxConcurrent` are running already. The
   * returned function gives the place back and must be called once, whatever the outcome.
   */
  begin(): (() => void) | null {
    if (this.inFlight >= this.maxConcurrent) {
      return null;
    }
    this.inFlight += 1;
    let done = false;
    return () => {
      if (!done) {
        done = true;
        this.inFlight -= 1;
      }
    };
  }

  /** Counts one upload that passed the gates; true when it is the one to fail with `507` (hook). */
  failsWithStorageFull(): boolean {
    this.attempts += 1;
    if (this.storageFull) {
      return true;
    }
    if (this.failNth !== null && this.attempts === this.failNth) {
      this.failNth = null;
      return true;
    }
    return false;
  }

  /** Whether the folder (null: the root) exists in the library. */
  folderExists(library: MockLibrary, folderId: string | null): boolean {
    return folderId === null || library.nodes.get(folderId)?.type === 'folder';
  }

  /** Whether the relative path of a new entry in the folder is over 192 bytes (the server's `ChildRel`). */
  pathTooLong(library: MockLibrary, folderId: string | null, name: string): boolean {
    const names: string[] = [name];
    let node = folderId === null ? undefined : library.nodes.get(folderId);
    while (node) {
      names.unshift(node.name);
      node = node.parentId === null ? undefined : library.nodes.get(node.parentId);
    }
    return pathBytes(names) > MAX_ENTRY_PATH_BYTES;
  }

  /** Whether the folder has an entry (the hidden folder image too) of that name; the comparison ignores case. */
  nameTaken(library: MockLibrary, folderId: string | null, name: string): boolean {
    const lower = name.toLowerCase();
    return [...library.nodes.values()].some((node) => node.parentId === folderId && node.name.toLowerCase() === lower);
  }

  /** Stores one file; the caller has checked the name, the content and the room. Emits `library`. */
  storeFile(
    library: MockLibrary,
    folderId: string | null,
    name: string,
    content: UploadContent,
    bytes: Uint8Array,
  ): MockNode {
    const node: MockNode = {
      id: this.libraries.newItemId(),
      name,
      type: 'file',
      supported: content.kind === 'audio',
      parentId: folderId,
      modifiedAt: this.libraries.stamp(),
      folderImage: content.kind === 'image',
      embeddedCover: false,
      ...(content.kind === 'image' ? { image: { mime: content.mime, bytes } } : {}),
    };
    library.nodes.set(node.id, node);
    this.libraries.touchFolder(library, folderId, node.modifiedAt);
    this.libraries.emitChanged(library, library.published);
    return node;
  }

  /** Creates one folder; returns its entry. Emits `library`. */
  createFolder(library: MockLibrary, parentId: string | null, name: string): LibraryEntry {
    const node: MockNode = {
      id: this.libraries.newItemId(),
      name,
      type: 'folder',
      supported: null,
      parentId,
      modifiedAt: this.libraries.stamp(),
      folderImage: false,
      embeddedCover: false,
    };
    library.nodes.set(node.id, node);
    this.libraries.touchFolder(library, parentId, node.modifiedAt);
    this.libraries.emitChanged(library, library.published);
    return { itemId: node.id, name: node.name, type: 'folder', modifiedAt: new Date(node.modifiedAt).toISOString().replace(/\.\d{3}Z$/, 'Z') };
  }

  /** Removes a file or an empty folder (the route has checked both). Emits `library`. */
  deleteItem(library: MockLibrary, node: MockNode): void {
    library.nodes.delete(node.id);
    library.orders.delete(node.id);
    this.libraries.touchFolder(library, node.parentId, this.libraries.stamp());
    this.libraries.emitChanged(library, library.published);
  }

  /** Whether a folder has any entry, the folder image included. */
  hasChildren(library: MockLibrary, folderId: string): boolean {
    return [...library.nodes.values()].some((node) => node.parentId === folderId);
  }

  /** Saves the order of a folder (null: the root), or resets it with an empty list. Emits `library`. */
  setOrder(library: MockLibrary, folderId: string | null, itemIds: readonly string[]): void {
    const key = folderId ?? '';
    if (itemIds.length === 0) {
      library.orders.delete(key);
    } else {
      library.orders.set(key, [...itemIds]);
    }
    this.libraries.emitChanged(library, library.published);
  }

  /** The IDs a saved order may name: the listed entries of the folder (not the folder image). */
  orderableIds(library: MockLibrary, folderId: string | null): Set<string> {
    return new Set(
      [...library.nodes.values()].filter((node) => node.parentId === folderId && !node.folderImage).map((node) => node.id),
    );
  }
}
