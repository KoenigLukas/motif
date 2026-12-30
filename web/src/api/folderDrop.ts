import type { NormalizedApiError } from '../errors/catalogue';
import { MAX_ENTRY_PATH_BYTES, pathBytes } from './entryName';
import { uploadNameProblem, type UploadQueue, type UploadTarget } from './uploadQueue';

/** The most files one drop or one chosen folder may carry: loose files and what is taken from the folders. */
export const MAX_DROP_FILES = 500;

const SONG = /\.(mp3|flac|m4a|m4b|mp4|wav|ogg|oga|opus|aac)$/i;
const FOLDER_COVER = /^(cover|folder|front)\.(jpe?g|png)$/i;

/**
 * Whether a file inside a folder is taken along: a song or the cover of its folder. An album folder also holds notes,
 * scans and hidden files of the system; the server would refuse them or list them as unsupported.
 */
const isTaken = (name: string): boolean => !name.startsWith('.') && (SONG.test(name) || FOLDER_COVER.test(name));

/** A dropped folder with what was found inside it. `problem` marks a name the server would refuse: the folder is not walked. */
export interface DroppedFolder {
  readonly name: string;
  readonly problem?: 'characters' | 'tooLong';
  readonly files: readonly File[];
  readonly folders: readonly DroppedFolder[];
}

export interface DropWalk {
  readonly folders: readonly DroppedFolder[];
  /** Files taken from the folders. */
  readonly fileCount: number;
  /** Files left out because they are neither songs nor covers. A folder with nothing else is left out with them. */
  readonly skipped: number;
  /** The limit was passed; the walk stopped and `folders` is empty. */
  readonly tooMany: boolean;
}

/** What a drop holds, read synchronously (the entries are only valid during the drop event). */
export interface CapturedDrop {
  readonly files: File[];
  /** Folders the browser lets us walk. */
  readonly directories: FileSystemDirectoryEntry[];
  /** Folders the browser can't walk (no entry reader): they get a row error. */
  readonly unwalkable: string[];
}

/** Reads a `DataTransfer` of a drop. Must run inside the drop handler. */
export function captureDrop(transfer: DataTransfer): CapturedDrop {
  const files: File[] = [];
  const directories: FileSystemDirectoryEntry[] = [];
  const unwalkable: string[] = [];
  const items = Array.from(transfer.items ?? []);
  if (items.length > 0) {
    for (const item of items) {
      if (item.kind !== 'file') {
        continue;
      }
      const entry = item.webkitGetAsEntry?.();
      if (entry?.isDirectory) {
        if (typeof (entry as FileSystemDirectoryEntry).createReader === 'function') {
          directories.push(entry as FileSystemDirectoryEntry);
        } else {
          unwalkable.push(entry.name);
        }
        continue;
      }
      const file = item.getAsFile();
      if (file) {
        files.push(file);
      }
    }
  } else {
    files.push(...Array.from(transfer.files));
  }
  return { files, directories, unwalkable };
}

function readBatch(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  return new Promise((resolve, reject) => {
    reader.readEntries(resolve, reject);
  });
}

async function readAll(directory: FileSystemDirectoryEntry): Promise<FileSystemEntry[]> {
  const reader = directory.createReader();
  const all: FileSystemEntry[] = [];
  // readEntries returns a batch (Chromium: 100) and an empty one at the end.
  for (;;) {
    const batch = await readBatch(reader);
    if (batch.length === 0) {
      return all;
    }
    all.push(...batch);
  }
}

function readFile(entry: FileSystemFileEntry): Promise<File> {
  return new Promise((resolve, reject) => {
    entry.file(resolve, reject);
  });
}

/**
 * Walks dropped folders and collects their songs and covers. Stops with `tooMany` as soon as more than
 * `limit` files were found. A folder whose own name breaks the name rule is returned unwalked, so
 * its row can say so; a hidden folder inside another is left out. Rejects when the browser fails to read an entry.
 */
export async function walkDroppedEntries(
  directories: readonly FileSystemDirectoryEntry[],
  limit: number = MAX_DROP_FILES,
): Promise<DropWalk> {
  let count = 0;
  let skipped = 0;
  let exceeded = false;

  /** Null: it holds only what is left out. */
  async function walk(directory: FileSystemDirectoryEntry): Promise<DroppedFolder | null> {
    const skippedBefore = skipped;
    const problem = uploadNameProblem(directory.name);
    if (problem !== null) {
      return { name: directory.name, problem, files: [], folders: [] };
    }
    const files: File[] = [];
    const folders: DroppedFolder[] = [];
    for (const entry of await readAll(directory)) {
      if (exceeded) {
        break;
      }
      if (entry.isDirectory) {
        const inside = entry.name.startsWith('.') ? null : await walk(entry as FileSystemDirectoryEntry);
        if (inside) folders.push(inside);
      } else if (entry.isFile) {
        if (!isTaken(entry.name)) {
          skipped += 1;
          continue;
        }
        count += 1;
        if (count > limit) {
          exceeded = true;
          break;
        }
        files.push(await readFile(entry as FileSystemFileEntry));
      }
    }
    const isLeftOut = files.length === 0 && folders.length === 0 && skipped > skippedBefore;
    return isLeftOut ? null : { name: directory.name, files, folders };
  }

  const folders: DroppedFolder[] = [];
  for (const directory of directories) {
    const walked = await walk(directory);
    if (exceeded) {
      return { folders: [], fileCount: count, skipped, tooMany: true };
    }
    if (walked) folders.push(walked);
  }
  return { folders, fileCount: count, skipped, tooMany: false };
}

/** What a folder chooser (`<input webkitdirectory>`) returned, in the form of a walked drop. */
export interface ChosenFolders {
  readonly walk: DropWalk;
  /** The names of the chosen folders. */
  readonly names: readonly string[];
  /** Files without a folder: the browser offered its file chooser instead. */
  readonly files: File[];
}

/** Builds the folders again from the path of each chosen file, with the rules of `walkDroppedEntries`. */
export function walkChosenFiles(chosen: readonly File[], limit: number = MAX_DROP_FILES): ChosenFolders {
  interface Folder {
    readonly name: string;
    readonly files: File[];
    readonly folders: Folder[];
    readonly problem?: 'characters' | 'tooLong';
  }
  const root: Folder = { name: '', files: [], folders: [] };
  const names = new Set<string>();
  let skipped = 0;
  let count = 0;
  for (const file of chosen) {
    const path = (file.webkitRelativePath || file.name).split('/').slice(0, -1);
    const [top] = path;
    if (top === undefined) {
      root.files.push(file);
      continue;
    }
    names.add(top);
    if (path.slice(1).some((name) => name.startsWith('.'))) continue;
    // A folder whose name the server refuses says so on its row, whatever is in it.
    const refused = path.findIndex((name) => uploadNameProblem(name) !== null);
    if (refused === -1 && !isTaken(file.name)) {
      skipped += 1;
      continue;
    }
    let folder = root;
    for (const name of refused === -1 ? path : path.slice(0, refused + 1)) {
      let next = folder.folders.find((each) => each.name === name);
      if (!next) {
        const problem = uploadNameProblem(name);
        next = { name, files: [], folders: [], ...(problem === null ? {} : { problem }) };
        folder.folders.push(next);
      }
      folder = next;
    }
    if (refused === -1) {
      count += 1;
      folder.files.push(file);
    }
  }
  const tooMany = count + root.files.length > limit;
  return {
    walk: { folders: tooMany ? [] : root.folders, fileCount: count, skipped, tooMany },
    names: [...names],
    files: root.files,
  };
}

export type FolderCreator = (
  parentFolderId: string | undefined,
  name: string,
) => Promise<{ readonly ok: true; readonly itemId: string } | { readonly ok: false; readonly error: NormalizedApiError }>;

/**
 * Creates the dropped or chosen folders one after the other (the same call as New folder) and queues their
 * files into them, keeping the folder shape. A folder that can't be created gets an error row and
 * its content is skipped; each file goes through the queue's own name check, so a hidden or
 * over-long file name gets its row message as for a plain drop. `parentPath` are the names above
 * the target folder: the whole path of a folder or file must stay within 960 bytes.
 */
export async function uploadDroppedFolders(options: {
  readonly folders: readonly DroppedFolder[];
  readonly target: UploadTarget;
  readonly parentPath: readonly string[];
  readonly queue: Pick<UploadQueue, 'add' | 'addFailed' | 'createFolder'>;
  readonly createFolder: FolderCreator;
}): Promise<void> {
  const { queue, createFolder } = options;

  async function place(
    folder: DroppedFolder,
    target: UploadTarget,
    path: readonly string[],
  ): Promise<void> {
    if (folder.problem !== undefined) {
      queue.addFailed([{ name: folder.name, failure: { kind: 'invalidName', reason: folder.problem } }], target);
      return;
    }
    const folderPath = [...path, folder.name];
    if (pathBytes(folderPath) > MAX_ENTRY_PATH_BYTES) {
      queue.addFailed([{ name: folder.name, failure: { kind: 'invalidName', reason: 'tooLong' } }], target);
      return;
    }
    const created = await queue.createFolder(() => createFolder(target.folderId, folder.name));
    if (!created.ok) {
      queue.addFailed([{ name: folder.name, failure: { kind: 'api', error: created.error, subject: 'folder' } }], target);
      return;
    }
    const inside: UploadTarget = { libraryId: target.libraryId, folderId: created.itemId, folderName: folder.name, path: folderPath };
    // A file whose full path is too long is refused with its own row, like a long name.
    const sendable: File[] = [];
    for (const file of folder.files) {
      if (uploadNameProblem(file.name) === null && pathBytes([...folderPath, file.name]) > MAX_ENTRY_PATH_BYTES) {
        queue.addFailed([{ name: file.name, failure: { kind: 'invalidName', reason: 'tooLong' } }], inside);
      } else {
        sendable.push(file);
      }
    }
    if (sendable.length > 0) {
      queue.add(sendable, inside);
    }
    for (const child of folder.folders) {
      await place(child, inside, folderPath);
    }
  }

  for (const folder of options.folders) {
    await place(folder, options.target, options.parentPath);
  }
}
