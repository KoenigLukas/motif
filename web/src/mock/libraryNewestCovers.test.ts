import { describe, expect, it } from 'vitest';
import type { Library } from '../api';
import { assertContractFetchResponse, prepareContractValidator } from './contractValidator';
import { LIBRARY_IDS, type MockNodeSeed } from './libraryFixtures';
import { sampleBytes } from './libraryFiles';
import { mockServerLifecycle } from '../test/mockApp';

const { store, controls } = mockServerLifecycle('libraries-rights', { beforeAll: prepareContractValidator });

const API = 'http://localhost:3000/api/v1';

/** listLibraries, checked against the contract. */
async function listed(): Promise<readonly Library[]> {
  const response = await globalThis.fetch(`${API}/libraries`);
  return ((await assertContractFetchResponse('listLibraries', response)) as { items: Library[] }).items;
}

async function covers(libraryId: string): Promise<readonly string[] | undefined> {
  return (await listed()).find((library) => library.id === libraryId)?.newestCovers;
}

/** The folder of each named cover (`/` for the root), in the answer's order. */
async function albums(libraryId: string): Promise<string[]> {
  const { nodes } = store.libraries.find(libraryId)!;
  return ((await covers(libraryId)) ?? []).map((itemId) => {
    const parentId = nodes.get(itemId)!.parentId;
    return parentId === null ? '/' : nodes.get(parentId)!.name;
  });
}

const album = (name: string, ...more: MockNodeSeed[]): MockNodeSeed => ({
  type: 'folder',
  name,
  children: [{ type: 'file', name: 'Song.mp3', embeddedCover: true }, ...more],
});

/** The ID of the folder `name` of a library. */
const folderId = (libraryId: string, name: string): string =>
  [...store.libraries.find(libraryId)!.nodes.values()].find((node) => node.type === 'folder' && node.name === name)!.id;

describe('Library.newestCovers of the mock', () => {
  // Verifies: FR-AUDIO-021
  it('names the covers of the newest albums, each answered by getLibraryCover, and omits the member without one', async () => {
    expect(await albums(LIBRARY_IDS.familyLibrary)).toEqual(['Birthday party', 'Italy 2024', 'Holidays']);
    expect(await albums(LIBRARY_IDS.uploadsLibrary)).toEqual(['Podcast', 'Album']);
    expect(await albums(LIBRARY_IDS.sharedDriveLibrary)).toEqual(['/']);
    const radio = (await listed()).find((library) => library.id === LIBRARY_IDS.radioLibrary);
    expect(radio).not.toHaveProperty('newestCovers');
    for (const itemId of (await covers(LIBRARY_IDS.familyLibrary))!) {
      const response = await globalThis.fetch(`${API}/libraries/${LIBRARY_IDS.familyLibrary}/covers/${itemId}`);
      expect(response.status).toBe(200);
      await assertContractFetchResponse('getLibraryCover', response);
    }
  });

  // Verifies: FR-AUDIO-021
  it('orders by folder time then name, passes over folders without a cover or audio and stops at four', async () => {
    const id = LIBRARY_IDS.radioLibrary;
    controls.addLibraryEntries(id, null, [
      album('E'),
      album('B'),
      album('A'),
      { type: 'folder', name: 'Silent', children: [{ type: 'file', name: 'Song.mp3' }] },
      { type: 'folder', name: 'Scans', children: [{ type: 'file', name: 'cover.jpg', folderImage: true }] },
      album('.hidden'),
      album('C'),
      album('D'),
    ]);
    const { nodes } = store.libraries.find(id)!;
    const times: Record<string, number> = { E: 1, B: 5, A: 5, Silent: 9, Scans: 9, '.hidden': 9, C: 3, D: 2 };
    for (const node of nodes.values()) {
      node.modifiedAt = times[node.name] ?? node.modifiedAt;
    }
    expect(await albums(id)).toEqual(['A', 'B', 'C', 'D']);
  });

  // Verifies: FR-AUDIO-021
  it('moves an album to the front after an upload, a new folder, a removal or an outside change in it', async () => {
    const id = LIBRARY_IDS.uploadsLibrary;
    const write = async (path: string, init: RequestInit) => {
      expect((await globalThis.fetch(`${API}/libraries/${id}/${path}`, init)).ok).toBe(true);
    };
    const first = async () => (await albums(id))[0];

    await write(`files?folderId=${folderId(id, 'Album')}&name=New.wav`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/octet-stream' },
      body: sampleBytes('wav'),
    });
    expect(await first()).toBe('Album');
    await write('folders', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ parentFolderId: folderId(id, 'Podcast'), name: 'Extras' }),
    });
    expect(await first()).toBe('Podcast');
    const track = [...store.libraries.find(id)!.nodes.values()].find((node) => node.name === 'Track 2.flac')!;
    await write(`items/${track.id}`, { method: 'DELETE' });
    expect(await first()).toBe('Album');
    const [added] = controls.addLibraryEntries(id, folderId(id, 'Podcast'), [{ type: 'file', name: 'Episode 3.mp3' }]);
    expect(await first()).toBe('Podcast');
    controls.addLibraryEntries(id, folderId(id, 'Album'), [{ type: 'file', name: 'Extra.mp3' }]);
    controls.removeLibraryEntry(id, added!);
    expect(await first()).toBe('Podcast');
    // The root is an album too once it has a covered audio file.
    controls.addLibraryEntries(id, null, [{ type: 'file', name: 'Loose.mp3', embeddedCover: true }]);
    expect(await first()).toBe('/');
  });

  // Verifies: FR-AUDIO-021
  it('names them for a reader too, and leaves them out while a library is not available', async () => {
    store.reset('libraries-user');
    const forReader = await covers(LIBRARY_IDS.familyLibrary);
    expect(forReader).toBeDefined();

    store.reset('libraries');
    expect(await covers(LIBRARY_IDS.familyLibrary)).toEqual(forReader);
    store.libraries.find(LIBRARY_IDS.familyLibrary)!.availability = 'unavailable';
    expect(await covers(LIBRARY_IDS.familyLibrary)).toBeUndefined();
  });
});
