import { describe, expect, it, vi } from 'vitest';
import type { ChangeEvent, components } from '../api';
import { assertContractFetchResponse, prepareContractValidator } from './contractValidator';
import { LIBRARY_IDS } from './libraryFixtures';
import { MOCK_IDS } from './scenarios';
import { allowInvalidRequests } from './uncheckedRequests';
import { mockServerLifecycle } from '../test/mockApp';

type PlaybackSession = components['schemas']['PlaybackSession'];
type Queue = components['schemas']['Queue'];

const { store, controls } = mockServerLifecycle('queue', {
  beforeAll: () => {
    prepareContractValidator();
  },
  afterEach: () => {
    vi.restoreAllMocks();
  },
});

interface Call {
  readonly status: number;
  readonly body: unknown;
  readonly headers: Headers;
}

/** Calls the mock like the web interface would and checks the answer against the OpenAPI contract. */
async function call(operationId: string, method: string, path: string, json?: unknown): Promise<Call> {
  const response = await globalThis.fetch(`http://localhost:3000/api/v1${path}`, {
    method,
    headers: json === undefined ? {} : { 'Content-Type': 'application/json' },
    body: json === undefined ? undefined : JSON.stringify(json),
  });
  const body = await assertContractFetchResponse(operationId, response);
  return { status: response.status, body, headers: response.headers };
}

interface ErrorBody {
  error: {
    code: string;
    details?: {
      fields?: { field: string; problem: string }[];
      currentIncarnation?: number;
      currentQueueRevision?: number;
      retryAfterSeconds?: number;
    };
  };
}
const errorOf = (result: Call) => (result.body as ErrorBody).error;
const queueOf = (result: Call) => result.body as Queue;

const PATIO = MOCK_IDS.patioFileSession;
const KITCHEN_SESSION = MOCK_IDS.kitchenSession;
const MUSIC = LIBRARY_IDS.musicLibrary;
const UNKNOWN_ID = '0193a5f2-7c1e-7000-8000-00000000ffff';

const item = (libraryId: string, ...path: string[]): string => {
  const id = store.libraries.itemIdAt(libraryId, path);
  if (id === undefined) {
    throw new Error(`No item ${path.join('/')}`);
  }
  return id;
};

const getQueue = (id: string) => call('getQueue', 'GET', `/playback/sessions/${id}/queue`);
const edit = (id: string, json: unknown) => call('editQueue', 'POST', `/playback/sessions/${id}/queue`, json);
const getSession = async (id: string) =>
  (await call('getPlaybackSession', 'GET', `/playback/sessions/${id}`)).body as PlaybackSession;
const names = (queue: Queue) => queue.items.map((entry) => entry.fileName);

/** The binding a client sends: the newest incarnation and revision it read. */
const binding = async (id = PATIO) => {
  const queue = queueOf(await getQueue(id));
  return { incarnation: queue.incarnation, queueRevision: queue.queueRevision };
};

function recordEvents(): ChangeEvent[] {
  const emitted: ChangeEvent[] = [];
  const hub = store.getEventHub();
  const original = hub.emit.bind(hub);
  vi.spyOn(hub, 'emit').mockImplementation((event, options) => {
    emitted.push(event);
    original(event, options);
  });
  return emitted;
}

const SEEDED = [
  'Highway Song.mp3',
  'Night Drive.ogg',
  'Stadium Lights.m4a',
  'A Night in Tunisia.flac',
  'Blue in Green (live).flac',
  'So What (live).flac',
];

describe('getQueue', () => {
  // Verifies: FR-AUDIO-014, DR-AUDIO-003; G2: the whole queue, absolute positions, played and skipped items kept
  it('returns the whole queue with the current position, revision and incarnation', async () => {
    const result = await getQueue(PATIO);
    expect(result.status).toBe(200);
    const queue = queueOf(result);
    const session = await getSession(PATIO);
    expect(queue).toMatchObject({ sessionId: PATIO, incarnation: session.incarnation, queueRevision: 3, currentPosition: 2 });
    expect(names(queue)).toEqual(SEEDED);
    expect(queue.items.map((entry) => entry.position)).toEqual([0, 1, 2, 3, 4, 5]);
    expect(queue.items.every((entry) => entry.libraryId === MUSIC)).toBe(true);
    expect(session.file).toMatchObject({ queueRevision: 3, currentPosition: 2, currentFileName: 'Stadium Lights.m4a' });
    // D-207: the library, the folder path (outermost first) and the error of the skipped item.
    expect(queue.items[0]).toMatchObject({ libraryName: 'Music', folderNames: ['Rock'] });
    expect(queue.items[1]).toMatchObject({ error: 'unreadable' });
    expect(queue.items[2]).not.toHaveProperty('error');
    expect(queue.items[3]).toMatchObject({ folderNames: ['Jazz', 'Live'] });
    expect(queue).not.toHaveProperty('added');
    expect(session).toMatchObject({ originName: 'Patio' });
    expect(session).not.toHaveProperty('endReason');
  });
});

describe('whole library and end reason (D-207, D-224)', () => {
  // Verifies: FR-AUDIO-014 (whole library), FR-AUDIO-012; a root start walks every subfolder, and the
  // in-use refusal names every blocking session
  it('starts a library without an item folder by folder and names the blocking sessions on library_in_use', async () => {
    const family = LIBRARY_IDS.familyLibrary;
    const started = await call('startPlayback', 'POST', '/playback/sessions', {
      target: { kind: 'room', id: MOCK_IDS.atticRoom },
      source: { kind: 'file', libraryId: family },
    });
    expect(started.status).toBe(201);
    const session = started.body as PlaybackSession;
    expect(session).toMatchObject({ originName: 'Attic', source: { kind: 'file', displayName: 'Attic' } });
    const queue = queueOf(await getQueue(session.id));
    expect(queue.items.map((entry) => [entry.folderNames, entry.fileName])).toEqual([
      [[], 'Lullaby.flac'],
      [['Birthday party'], 'Happy birthday.wav'],
      [['Holidays'], 'Camping song.mp3'],
      [['Holidays', 'Italy 2024'], 'Beach evening.m4a'],
      [['Holidays', 'Italy 2024'], 'Market.m4a'],
    ]);
    // BUG-041: as on the server, the 5000-file limit counts unplayable files too; 5000 of them in the
    // root use it up before the walk reaches a subfolder.
    store.libraries.addEntries(
      family,
      null,
      Array.from({ length: 5000 }, (_, i) => ({ type: 'file' as const, name: `notes-${i}.txt`, supported: false })),
    );
    const capped = store.libraries.resolveRoot(family)!;
    expect(capped.files.length + capped.skippedCount).toBe(5000);
    expect(capped.files.every((file) => file.folderNames.length === 0)).toBe(true);

    store.startSession(MOCK_IDS.lenaUser, null); // the administrator signs in on this browser
    const update = await call('updateLibrary', 'PATCH', `/libraries/${family}`, { rootPath: '/mnt/nas/other' });
    expect(update.body).toMatchObject({ error: { code: 'library_in_use', details: { sessionIds: [session.id] } } });
    const remove = await call('deleteLibrary', 'DELETE', `/libraries/${MUSIC}`);
    expect(remove.body).toMatchObject({ error: { code: 'library_in_use', details: { sessionIds: [PATIO] } } });
  });

  // Verifies: FR-AUDIO-017 (Next at end); the reason is set when the session ends and a stop retry keeps it
  it('reports queue_finished while the ending session is stopping and keeps it on a stop retry', async () => {
    store.reset('queue-last-item');
    controls.setStopFailure(MOCK_IDS.deckSpeaker, 'refused');
    const { incarnation } = await binding();
    const next = await call('nextQueueItem', 'POST', `/playback/sessions/${PATIO}/next`, { incarnation });
    expect(next.body).toMatchObject({ lifecycle: 'stopping', endReason: 'queue_finished' });
    await call('stopPlayback', 'POST', `/playback/sessions/${PATIO}/stop`);
    expect(await getSession(PATIO)).toMatchObject({ lifecycle: 'stopping', endReason: 'queue_finished' });
  });
});

describe('folders with subfolders (D-251)', () => {
  // Verifies: FR-AUDIO-014, FR-AUDIO-020
  it.each([
    ['name', ['A Night in Tunisia.flac', 'Blue in Green (live).flac', 'So What (live).flac', 'Take Five (Newport 1959, evening set, encore).flac', 'Kind of Blue - 01 So What.flac', 'Kind of Blue - 02 Freddie Freeloader.mp3']],
    ['newest', ['Kind of Blue - 02 Freddie Freeloader.mp3', 'Kind of Blue - 01 So What.flac', 'A Night in Tunisia.flac', 'Blue in Green (live).flac', 'So What (live).flac', 'Take Five (Newport 1959, evening set, encore).flac']],
  ] as const)('walks a folder depth first with files and subfolders in %s order', (sort, expected) => {
    const resolved = store.libraries.resolveItem(MUSIC, item(MUSIC, 'Jazz'), { sort })!;
    expect(resolved.files.map((file) => file.fileName)).toEqual(expected);
    expect(resolved.limited).toBe(false);
  });

  // Verifies: FR-AUDIO-020
  it('follows the saved order of the artist folder and of an album in the default sort', () => {
    const orders = store.libraries.ordered().find((library) => library.id === MUSIC)!.orders;
    orders.set(item(MUSIC, 'Jazz'), [item(MUSIC, 'Jazz', 'Studio'), item(MUSIC, 'Jazz', 'Live')]);
    orders.set(item(MUSIC, 'Jazz', 'Live'), [item(MUSIC, 'Jazz', 'Live', 'So What (live).flac'), item(MUSIC, 'Jazz', 'Live', 'A Night in Tunisia.flac')]);
    const resolved = store.libraries.resolveItem(MUSIC, item(MUSIC, 'Jazz'))!;
    expect(resolved.files.map((file) => file.fileName)).toEqual([
      'Kind of Blue - 01 So What.flac',
      'Kind of Blue - 02 Freddie Freeloader.mp3',
      'So What (live).flac',
      'A Night in Tunisia.flac',
      'Blue in Green (live).flac',
      'Take Five (Newport 1959, evening set, encore).flac',
    ]);
  });

  // Verifies: FR-AUDIO-014, FR-AUDIO-020, IR-AUDIO-003
  it.each([
    [7, undefined],
    [6, true],
  ])('takes at most %i files of a tree and says `limited` only in the answer that left some out', async (limit, limited) => {
    expect(store.libraries.queueLimit).toBe(5000);
    store.libraries.queueLimit = limit;
    const jazz = item(MUSIC, 'Jazz');
    // As on the server the limit counts unplayable files too: Jazz holds six songs and one other file.
    const appended = queueOf(await edit(PATIO, { ...(await binding()), edit: { op: 'append', libraryId: MUSIC, itemId: jazz } }));
    expect([appended.added, appended.skipped, appended.limited]).toEqual([6 - (limited ? 1 : 0), 1, limited]);
    const started = await call('startPlayback', 'POST', '/playback/sessions', {
      target: { kind: 'room', id: MOCK_IDS.atticRoom },
      source: { kind: 'file', libraryId: MUSIC, itemId: jazz },
    });
    const session = started.body as PlaybackSession;
    expect(session.file?.limited).toBe(limited);
    expect(await getSession(session.id)).not.toHaveProperty('file.limited');
    expect(queueOf(await getQueue(session.id))).not.toHaveProperty('limited');
  });
});

describe('startPlayback of a song with continueFolder', () => {
  const startSong = (source: object) =>
    call('startPlayback', 'POST', '/playback/sessions', {
      target: { kind: 'room', id: MOCK_IDS.atticRoom },
      source: { kind: 'file', libraryId: MUSIC, itemId: item(MUSIC, 'Rock', 'Night Drive.ogg'), ...source },
    });
  const queuedBy = async (source: object) => {
    const session = (await startSong(source)).body as PlaybackSession;
    return { names: queueOf(await getQueue(session.id)).items.map((entry) => entry.fileName), limited: session.file?.limited };
  };

  // Verifies: FR-AUDIO-014 (the songs after a pressed one, in the order named, D-264)
  it.each([
    ['nothing more without the field', {}, ['Night Drive.ogg'], undefined],
    ['the later files of its folder', { continueFolder: true }, ['Night Drive.ogg', 'Stadium Lights.m4a'], undefined],
    ['up to the limit', { continueFolder: true, limit: 1 }, ['Night Drive.ogg'], true],
    ['up to a limit that counts an unplayable file', { continueFolder: true, limit: 2, itemId: 'cut' }, ['a.mp3'], true],
  ])('queues %s', async (_, { limit, ...source }: { continueFolder?: boolean; limit?: number; itemId?: string }, names, limited) => {
    if (limit !== undefined) store.libraries.queueLimit = limit;
    if (source.itemId === 'cut') {
      store.libraries.addEntries(MUSIC, null, [
        { type: 'folder', name: 'Cut', children: [{ type: 'file', name: 'a.mp3' }, { type: 'file', name: 'bad.mp3', supported: false }, { type: 'file', name: 'c.mp3' }] },
      ]);
      source.itemId = item(MUSIC, 'Cut', 'a.mp3');
    }
    expect(await queuedBy(source)).toEqual({ names, limited });
  });

  // Verifies: FR-AUDIO-014 (the field is a boolean)
  it('refuses a continueFolder that is no boolean', async () => {
    allowInvalidRequests();
    expect((await startSong({ continueFolder: 'yes' })).status).toBe(400);
  });
});

describe('editQueue', () => {
  // Verifies: FR-AUDIO-014, FR-AUDIO-013, IR-AUDIO-003; append a file and a folder
  it('appends a file and the supported files of a folder with a new revision and events', async () => {
    const bound = await binding();
    const emitted = recordEvents();
    const result = await edit(PATIO, { ...bound, edit: { op: 'append', libraryId: MUSIC, itemId: item(MUSIC, 'Welcome.mp3') } });
    expect(result.status).toBe(200);
    const queue = queueOf(result);
    expect(queue.queueRevision).toBe(4);
    expect(queue.incarnation).toBe(bound.incarnation);
    expect(queue.currentPosition).toBe(2);
    expect(queue.items.at(-1)).toMatchObject({ position: 6, fileName: 'Welcome.mp3', folderNames: [] });
    expect(queue).toMatchObject({ added: 1, skipped: 0 });
    expect(emitted).toEqual([
      { type: 'resource_changed', resourceType: 'queue', resourceId: PATIO },
      { type: 'resource_changed', resourceType: 'playbackSession', resourceId: PATIO },
    ]);
    const folder = await edit(PATIO, {
      incarnation: queue.incarnation,
      queueRevision: queue.queueRevision,
      edit: { op: 'append', libraryId: LIBRARY_IDS.familyLibrary, itemId: item(LIBRARY_IDS.familyLibrary, 'Birthday party') },
    });
    expect(names(queueOf(folder)).slice(7)).toEqual(['Happy birthday.wav']);
    // The folder's slideshow is not supported: counted as skipped, not appended (D-207).
    expect(queueOf(folder)).toMatchObject({ added: 1, skipped: 1 });
    expect(queueOf(folder).items[7]).toMatchObject({ libraryName: 'Family NAS', folderNames: ['Birthday party'] });
    expect((await getSession(PATIO)).file?.queueRevision).toBe(5);
  });

  // Verifies: FR-AUDIO-014 (Pending-item editing)
  it('moves a pending item to its final position without touching the current item', async () => {
    const result = await edit(PATIO, { ...(await binding()), edit: { op: 'move', fromPosition: 5, toPosition: 3 } });
    expect(result.status).toBe(200);
    const queue = queueOf(result);
    expect(names(queue).slice(2)).toEqual([
      'Stadium Lights.m4a',
      'So What (live).flac',
      'A Night in Tunisia.flac',
      'Blue in Green (live).flac',
    ]);
    expect(queue.currentPosition).toBe(2);
    expect((await getSession(PATIO)).file?.currentFileName).toBe('Stadium Lights.m4a');
  });

  // Verifies: DR-AUDIO-003 (Revision conflict), FR-AUDIO-014 (Old queue request), IR-AUDIO-003
  it('refuses an edit bound to an old revision or incarnation without overwriting the newer queue', async () => {
    const old = await binding();
    controls.editQueueElsewhere(PATIO, { op: 'remove', position: 5 });
    const after = await binding();
    expect(after).toEqual({ incarnation: old.incarnation, queueRevision: 4 });
    const staleRevision = await edit(PATIO, { incarnation: after.incarnation, queueRevision: old.queueRevision, edit: { op: 'remove', position: 3 } });
    expect(staleRevision.status).toBe(409);
    expect(errorOf(staleRevision)).toMatchObject({ code: 'stale_queue_revision', details: { currentQueueRevision: 4 } });
    const staleIncarnation = await edit(PATIO, { ...after, incarnation: old.incarnation - 1, edit: { op: 'remove', position: 3 } });
    expect(errorOf(staleIncarnation)).toMatchObject({ code: 'stale_incarnation', details: { currentIncarnation: after.incarnation } });
    expect(names(queueOf(await getQueue(PATIO)))).toEqual(SEEDED.slice(0, 5));
  });

  // Verifies: IR-AUDIO-003, FR-AUDIO-017 (Next bound to the queue revision)
  it('refuses a Next bound to an old queue revision and changes nothing', async () => {
    const old = await binding();
    controls.editQueueElsewhere(PATIO, { op: 'remove', position: 5 });
    const url = `/playback/sessions/${PATIO}/next`;
    const stale = await call('nextQueueItem', 'POST', url, old);
    expect(stale.status).toBe(409);
    expect(errorOf(stale)).toMatchObject({ code: 'stale_queue_revision', details: { currentQueueRevision: 4 } });
    expect(await binding()).toEqual({ incarnation: old.incarnation, queueRevision: 4 });
    const position = (await getSession(PATIO)).file?.currentPosition;
    const ok = await call('nextQueueItem', 'POST', url, await binding());
    expect(ok.status).toBe(200);
    expect((await getSession(PATIO)).file?.currentPosition).toBe((position ?? 0) + 1);
    const withoutRevision = await call('nextQueueItem', 'POST', url, { incarnation: (await binding()).incarnation });
    expect(withoutRevision.status).toBe(200);
  });

  // Verifies: FR-AUDIO-013, FR-AUDIO-014, FR-AUDIO-011; append refusals change nothing
  it('refuses an append of an unsupported item, from an unusable library or of a missing item', async () => {
    const bound = await binding();
    const append = (libraryId: string, itemId: string) => edit(PATIO, { ...bound, edit: { op: 'append', libraryId, itemId } });
    expect(errorOf(await append(MUSIC, item(MUSIC, 'README.txt'))).code).toBe('item_unsupported');
    expect(errorOf(await append(MUSIC, item(MUSIC, 'Liner notes'))).code).toBe('item_unsupported');
    const unavailable = await append(LIBRARY_IDS.archiveLibrary, 'it-1');
    expect(unavailable.status).toBe(409);
    expect(errorOf(unavailable).code).toBe('library_unavailable');
    // Unknown and disabled libraries answer 404 like the server (FR-AUDIO-013).
    for (const libraryId of [UNKNOWN_ID, LIBRARY_IDS.radioLibrary]) {
      const result = await append(libraryId, 'it-1');
      expect(result.status).toBe(404);
      expect(errorOf(result).code).toBe('not_found');
    }
    expect((await append(MUSIC, 'no-such-item')).status).toBe(404);
    expect(queueOf(await getQueue(PATIO)).queueRevision).toBe(3);
  });

  // Verifies: FR-PERM-004, FR-PERM-005; append needs effective Use on the library: a grant opens an unpublished one
  it('answers not_found for an append without Use on the library and appends from a granted unpublished one', async () => {
    const podcasts = LIBRARY_IDS.podcastsLibrary;
    const bound = await binding();
    const append = () =>
      edit(PATIO, { ...bound, edit: { op: 'append', libraryId: podcasts, itemId: item(podcasts, 'Episode 01.mp3') } });
    expect((await append()).status).toBe(404);
    expect((await edit(PATIO, { ...bound, edit: { op: 'append', libraryId: LIBRARY_IDS.radioLibrary, itemId: 'it-1' } })).status).toBe(404);
    expect(queueOf(await getQueue(PATIO)).queueRevision).toBe(3);
    const me = ((await call('getMe', 'GET', '/me')).body as { id: string }).id;
    store.permissions.replaceDirectGrants(me, 'libraries', [{ itemId: podcasts, manage: false }]);
    expect((await append()).status).toBe(200);
  });

  // Verifies: FR-AUDIO-014 (no unpublished item enters an administrator's queue)
  it('refuses an administrator a start and an append from an unpublished library', async () => {
    const podcasts = LIBRARY_IDS.podcastsLibrary;
    const bound = await binding();
    const me = ((await call('getMe', 'GET', '/me')).body as { id: string }).id;
    store.getWorld().accounts.find((account) => account.id === me)!.isAdmin = true;
    const append = await edit(PATIO, { ...bound, edit: { op: 'append', libraryId: podcasts, itemId: item(podcasts, 'Episode 01.mp3') } });
    const start = await call('startPlayback', 'POST', '/playback/sessions', {
      target: { kind: 'room', id: MOCK_IDS.patioRoom },
      source: { kind: 'file', libraryId: podcasts },
    });
    for (const answer of [append, start]) {
      expect(answer.status).toBe(409);
      expect(errorOf(answer).code).toBe('library_unavailable');
    }
  });

  // Verifies: FR-AUDIO-017 (Shared target control), FR-PERM-004; Use on the origin only is enough, a hidden session is 404
  it('lets a user with Use on the origin only edit, and hides other sessions', async () => {
    store.reset('queue-origin-only');
    const bound = await binding();
    const appended = await edit(PATIO, { ...bound, edit: { op: 'append', libraryId: MUSIC, itemId: item(MUSIC, 'Welcome.mp3') } });
    expect(appended.status).toBe(200);
    expect((await edit(KITCHEN_SESSION, { incarnation: 1, queueRevision: 1, edit: { op: 'remove', position: 1 } })).status).toBe(404);
  });
});

describe('seekPlayback (D-231)', () => {
  const seek = (id: string, json: unknown) => call('seekPlayback', 'POST', `/playback/sessions/${id}/seek`, json);
  const fieldsOf = (result: Call) => errorOf(result).details?.fields ?? [];

  // Verifies: FR-AUDIO-017, IR-AUDIO-003; paused stays paused at the position, connected plays on from it
  it('moves the current file and keeps its state, item, queue and repeat mode, one incarnation later', async () => {
    store.reset('queue-paused');
    controls.setMediaClock(() => 1_000_000);
    const before = await getSession(PATIO);
    const paused = await seek(PATIO, { incarnation: before.incarnation, positionMs: 200_000 });
    expect(paused.status).toBe(200);
    expect(paused.body).toMatchObject({
      incarnation: before.incarnation + 1,
      sourceStatus: 'paused',
      file: { currentPosition: 2, queueRevision: 3, repeatMode: 'off', mediaPositionMs: 200_000, mediaDurationMs: 245_000 },
    });
    let clock = 2_000_000;
    controls.setMediaClock(() => clock);
    controls.setSessionState(PATIO, { sourceStatus: 'connected' });
    const playing = await getSession(PATIO);
    const moved = await seek(PATIO, { incarnation: playing.incarnation, positionMs: 10_000 });
    expect(moved.body).toMatchObject({ sourceStatus: 'connected', incarnation: playing.incarnation + 1, file: { mediaPositionMs: 10_000 } });
    clock += 5_000;
    expect((await getSession(PATIO)).file?.mediaPositionMs).toBe(15_000);
  });

  // Verifies: FR-AUDIO-017, IR-AUDIO-003, FR-PERM-004, D-050; each refusal changes nothing
  it('refuses a bad body, a hidden or Bluetooth session, an inactive or stale one, an unknown length and an end position', async () => {
    store.reset('queue-paused');
    allowInvalidRequests();
    const { incarnation } = await getSession(PATIO);
    const bad = await seek(PATIO, { incarnation, positionMs: -1, extra: true });
    expect(bad.status).toBe(400);
    expect(fieldsOf(bad)).toEqual(
      expect.arrayContaining([
        { field: '/extra', problem: 'unknown_field' },
        { field: '/positionMs', problem: 'out_of_range' },
      ]),
    );
    expect(fieldsOf(await seek(PATIO, { incarnation }))).toEqual([{ field: '/positionMs', problem: 'required' }]);
    expect((await seek(UNKNOWN_ID, { incarnation, positionMs: 1 })).status).toBe(404);
    expect(errorOf(await seek(KITCHEN_SESSION, { incarnation: 1, positionMs: 1 })).code).toBe('wrong_source');
    const stale = await seek(PATIO, { incarnation: incarnation - 1, positionMs: 1 });
    expect(errorOf(stale)).toMatchObject({ code: 'stale_incarnation', details: { currentIncarnation: incarnation } });
    const atEnd = await seek(PATIO, { incarnation, positionMs: 245_000 });
    expect(atEnd.status).toBe(400);
    expect(fieldsOf(atEnd)).toEqual([{ field: '/positionMs', problem: 'out_of_range' }]);
    controls.setMediaDuration(PATIO, 2, null);
    const unknown = await seek(PATIO, { incarnation: (await getSession(PATIO)).incarnation, positionMs: 1 });
    expect(unknown.status).toBe(409);
    expect(errorOf(unknown).code).toBe('seek_unavailable');
    controls.setSessionState(PATIO, { lifecycle: 'starting' });
    const starting = await seek(PATIO, { incarnation: (await getSession(PATIO)).incarnation, positionMs: 1 });
    expect(errorOf(starting).code).toBe('session_not_active');
    expect((await getSession(PATIO)).file?.mediaPositionMs).toBe(83_000);
  });
});
