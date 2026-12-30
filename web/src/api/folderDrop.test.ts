import { describe, expect, it, vi } from 'vitest';
import { normalizeHttpError, normalizeNetworkError } from '../errors/catalogue';
import { MAX_DROP_FILES, captureDrop, uploadDroppedFolders, walkChosenFiles, walkDroppedEntries, type DroppedFolder, type FolderCreator } from './folderDrop';
import { UploadQueue } from './uploadQueue';
import { errorBody, makeFile } from './uploadTestSupport';

/** Mock entries of the File and Directory Entries API. `batch` makes `readEntries` return a few at a time, as Chromium does. */
function fileEntry(name: string): FileSystemFileEntry {
  return { isFile: true, isDirectory: false, name, file: (ok: (file: File) => void) => ok(makeFile(name) as File) } as unknown as FileSystemFileEntry;
}
function dirEntry(name: string, children: FileSystemEntry[], batch = 100): FileSystemDirectoryEntry {
  return {
    isFile: false,
    isDirectory: true,
    name,
    createReader: () => {
      let at = 0;
      return {
        readEntries: (ok: (entries: FileSystemEntry[]) => void) => {
          const part = children.slice(at, at + batch);
          at += batch;
          ok(part);
        },
      };
    },
  } as unknown as FileSystemDirectoryEntry;
}

const target = { libraryId: 'lib', folderId: 'root1', folderName: 'Music' };

describe('captureDrop', () => {
  // Verifies: FR-AUDIO-018
  it('separates files, walkable folders and folders the browser cannot walk', () => {
    const file = makeFile('a.flac') as File;
    const transfer = {
      items: [
        { kind: 'file', webkitGetAsEntry: () => fileEntry('a.flac'), getAsFile: () => file },
        { kind: 'file', webkitGetAsEntry: () => dirEntry('Album', []), getAsFile: () => null },
        { kind: 'file', webkitGetAsEntry: () => ({ isFile: false, isDirectory: true, name: 'Old' }), getAsFile: () => null },
        { kind: 'string', webkitGetAsEntry: () => null, getAsFile: () => null },
      ],
      files: [],
    } as unknown as DataTransfer;
    const drop = captureDrop(transfer);
    expect(drop.files).toEqual([file]);
    expect(drop.directories.map((d) => d.name)).toEqual(['Album']);
    expect(drop.unwalkable).toEqual(['Old']);
  });
});

describe('walkDroppedEntries', () => {
  // Verifies: FR-AUDIO-018
  it('walks nested folders and reads every batch of a folder', async () => {
    const many = Array.from({ length: 5 }, (_, i) => fileEntry(`t${i}.flac`));
    const walk = await walkDroppedEntries([dirEntry('Album', [...many, dirEntry('Disc 2', [fileEntry('x.flac')])], 2)]);
    expect(walk.tooMany).toBe(false);
    expect(walk.fileCount).toBe(6);
    const album = walk.folders[0]!;
    expect(album.files.map((f) => f.name)).toEqual(['t0.flac', 't1.flac', 't2.flac', 't3.flac', 't4.flac']);
    expect(album.folders[0]!.name).toBe('Disc 2');
    expect(album.folders[0]!.files.map((f) => f.name)).toEqual(['x.flac']);
  });

  it('refuses a drop of more files than the limit and stops reading', async () => {
    expect(MAX_DROP_FILES).toBe(500);
    const files = Array.from({ length: 6 }, (_, i) => fileEntry(`t${i}.flac`));
    const walk = await walkDroppedEntries([dirEntry('Big', files)], 5);
    expect(walk).toEqual({ folders: [], fileCount: 6, skipped: 0, tooMany: true });
  });

  // Verifies: FR-AUDIO-018, FR-AUDIO-021
  it('takes the songs and the cover of a folder and leaves the rest out, a folder without any with it', async () => {
    const walk = await walkDroppedEntries([
      dirEntry('Album', [
        fileEntry('01.FLAC'),
        fileEntry('Cover.JPG'),
        fileEntry('back.jpg'),
        fileEntry('album.nfo'),
        fileEntry('._01.flac'),
        dirEntry('Scans', [fileEntry('page 1.png')]),
        dirEntry('.cache', [fileEntry('x.flac')]),
        dirEntry('Empty', []),
      ]),
      dirEntry('Papers', [fileEntry('notes.txt')]),
    ]);
    expect(walk).toMatchObject({ fileCount: 2, skipped: 5, tooMany: false });
    expect(walk.folders.map(({ name }) => name)).toEqual(['Album']);
    expect(walk.folders[0]!.files.map(({ name }) => name)).toEqual(['01.FLAC', 'Cover.JPG']);
    expect(walk.folders[0]!.folders.map(({ name }) => name)).toEqual(['Empty']);
  });

  it('returns a folder with a hidden name unwalked', async () => {
    const read = vi.fn();
    const hidden = { ...dirEntry('.cache', []), createReader: read } as unknown as FileSystemDirectoryEntry;
    const walk = await walkDroppedEntries([hidden]);
    expect(walk.folders).toEqual([{ name: '.cache', problem: 'characters', files: [], folders: [] }]);
    expect(read).not.toHaveBeenCalled();
  });

  it('rejects when the browser fails to read', async () => {
    const broken = {
      isFile: false,
      isDirectory: true,
      name: 'Bad',
      createReader: () => ({ readEntries: (_ok: unknown, fail: (e: unknown) => void) => fail(new Error('x')) }),
    } as unknown as FileSystemDirectoryEntry;
    await expect(walkDroppedEntries([broken])).rejects.toThrow();
  });
});

describe('walkChosenFiles', () => {
  /** A file as a folder chooser returns it. */
  const chosen = (path: string) => Object.assign(makeFile(path.split('/').at(-1)!) as File, { webkitRelativePath: path });

  // Verifies: FR-AUDIO-018, FR-AUDIO-021
  it('builds the chosen folder again from the paths, with the same choice of files as a drop', () => {
    const { walk, names, files } = walkChosenFiles(
      ['Album/1.mp3', 'Album/Disc 2/a.mp3', 'Album/Disc 2/b.mp3', 'Album/cover.png', 'Album/notes.txt', 'Album/.DS_Store', 'Album/.git/x.mp3', 'Album/Scans/1.png'].map(chosen),
    );
    const names1 = (folder: DroppedFolder): unknown => [folder.name, folder.files.map(({ name }) => name), folder.folders.map(names1)];
    expect(walk.folders.map(names1)).toEqual([['Album', ['1.mp3', 'cover.png'], [['Disc 2', ['a.mp3', 'b.mp3'], []]]]]);
    expect(walk).toMatchObject({ fileCount: 4, skipped: 3, tooMany: false });
    expect(names).toEqual(['Album']);
    expect(files).toEqual([]);
  });

  // Verifies: FR-AUDIO-018
  it('refuses too many files and a name of a folder the server refuses, and takes files without a folder as such', () => {
    const many = Array.from({ length: 4 }, (_, i) => chosen(`Big/${i}.mp3`));
    expect(walkChosenFiles(many, 3)).toMatchObject({ walk: { folders: [], fileCount: 4, tooMany: true }, names: ['Big'] });
    const long = 'x'.repeat(256);
    expect(walkChosenFiles([chosen(`${long}/a.mp3`), chosen(`${long}/b.mp3`)]).walk.folders).toEqual([
      { name: long, problem: 'tooLong', files: [], folders: [] },
    ]);
    // A browser that offers its file chooser instead.
    const loose = makeFile('a.mp3') as File;
    expect(walkChosenFiles([loose])).toMatchObject({ walk: { folders: [], skipped: 0 }, names: [], files: [loose] });
  });
});

describe('uploadDroppedFolders', () => {
  function setup(createFolder: FolderCreator) {
    const upload = vi.fn(() => new Promise<never>(() => undefined));
    const queue = new UploadQueue({ upload });
    return { queue, createFolder: vi.fn(createFolder) };
  }
  const idCreator: FolderCreator = (parent, name) => Promise.resolve({ ok: true, itemId: `${parent ?? 'root'}/${name}` });
  const rows = (queue: UploadQueue) => queue.getSnapshot().map((i) => `${i.state.kind}:${i.name}@${i.target.folderId ?? ''}`);

  // Verifies: FR-AUDIO-018, FR-AUDIO-019
  it('creates the folders top down and queues each file into its own folder', async () => {
    const { queue, createFolder } = setup(idCreator);
    const folders: DroppedFolder[] = [
      {
        name: 'Album',
        files: [makeFile('a.flac') as File],
        folders: [{ name: 'Disc 2', files: [makeFile('b.flac') as File, makeFile('.hidden.flac') as File], folders: [] }],
      },
    ];
    await uploadDroppedFolders({ folders, target, parentPath: ['Music'], queue, createFolder });
    expect(createFolder.mock.calls).toEqual([
      ['root1', 'Album'],
      ['root1/Album', 'Disc 2'],
    ]);
    expect(rows(queue)).toEqual([
      'uploading:a.flac@root1/Album',
      'uploading:b.flac@root1/Album/Disc 2',
      'failed:.hidden.flac@root1/Album/Disc 2',
    ]);
    expect(queue.getSnapshot()[2]!.state).toMatchObject({ failure: { kind: 'invalidName', reason: 'characters' } });
  });

  it('gives a folder that cannot be created an error row and skips its content', async () => {
    const taken = normalizeHttpError({ status: 409, body: errorBody('name_taken') });
    const { queue, createFolder } = setup(() => Promise.resolve({ ok: false, error: taken }));
    await uploadDroppedFolders({
      folders: [{ name: 'Album', files: [makeFile('a.flac') as File], folders: [] }],
      target,
      parentPath: [],
      queue,
      createFolder,
    });
    expect(rows(queue)).toEqual(['failed:Album@root1']);
    expect(queue.getSnapshot()[0]!.state).toMatchObject({ failure: { kind: 'api', subject: 'folder' } });
  });

  // Verifies: FR-AUDIO-018, FR-AUDIO-019
  it('creates a folder again whose request found no server', async () => {
    const { queue, createFolder } = setup(idCreator);
    queue.setOptions({ upload: () => new Promise<never>(() => undefined), isServerReady: () => Promise.resolve(true) });
    createFolder.mockResolvedValueOnce({ ok: false, error: normalizeNetworkError() });
    await uploadDroppedFolders({ folders: [{ name: 'Album', files: [makeFile('a.flac') as File], folders: [] }], target, parentPath: [], queue, createFolder });
    expect(createFolder).toHaveBeenCalledTimes(2);
    expect(rows(queue)).toEqual(['uploading:a.flac@root1/Album']);
  });

  it('keeps the name rules on the folder name and on the whole path', async () => {
    const { queue, createFolder } = setup(idCreator);
    const longName = 'x'.repeat(100);
    await uploadDroppedFolders({
      folders: [
        { name: '.git', problem: 'characters', files: [], folders: [] },
        { name: longName, files: [makeFile('y'.repeat(102) + '.flac') as File], folders: [] },
      ],
      target,
      parentPath: ['a'.repeat(250), 'b'.repeat(250), 'c'.repeat(250)],
      queue,
      createFolder,
    });
    // 3 * 251 + 100 + '/' + 107 bytes is over 960: the folder is fine, the file's row is refused.
    expect(createFolder.mock.calls).toEqual([['root1', longName]]);
    const states = queue.getSnapshot().map((i) => i.state);
    expect(states[0]).toMatchObject({ failure: { kind: 'invalidName', reason: 'characters' } });
    expect(states[1]).toMatchObject({ failure: { kind: 'invalidName', reason: 'tooLong' } });
  });
});
