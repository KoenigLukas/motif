import type { Page } from '@playwright/test';
import { gotoSignedIn } from '../appNav';
import { wavBytes } from '../audioFixtures';
import { expect, test as driverTest } from '../driver/fixtures';
import type { Driver, TestPlayback, TestRoom } from '../driver/types';
import { callMock } from '../live';
import { GROUP_IDS } from '../roomHelpers';

export const rooms = ['Living room', 'Kitchen', 'Studio'] as const;
export const groups = ['Downstairs', 'Studio pair'] as const;
export const studioSpeakers = ['Desk monitor', 'Studio rear', 'Mixing desk', 'Drum corner', 'Vocal booth'];
export const tracks = { 'Living room': 'After the Tide.wav', Kitchen: 'Soft Canopy.wav' } as const;
/** The other songs of the two albums; each album plays from its first song on, in the order of the names. */
const moreSongs = {
  'Living room': ['Blue Hour.wav', 'Harbour Lights.wav', 'Long Shore.wav'],
  Kitchen: ['Third Window.wav', 'Under Leaves.wav', 'Warm Stones.wav'],
} as const;
/** The folders of the library: an album each for the rooms that play, and some without a cover. */
export const albums = { 'Living room': 'After the Tide', Kitchen: 'Soft Canopy' } as const;
const plainFolders = ['Garden Room', 'Night Ferry', 'Paper Lanterns', 'Small Hours'];

const speakers = [
  ['Window speaker', 'Living room', 42, 'usb'],
  ['Sofa speaker', 'Living room', 40, 'usb'],
  ['Counter speaker', 'Kitchen', 35, 'line'],
  ['Kitchen shelf', 'Kitchen', 30, 'line'],
  ['Desk monitor', 'Studio', 45, 'usb'],
  ['Studio rear', 'Studio', 38, 'line'],
  ['Mixing desk', 'Studio', 35, 'usb'],
  ['Drum corner', 'Studio', 43, 'line'],
  ['Vocal booth', 'Studio', 30, 'usb'],
] as const;

const outputs = [
  { id: 'line', name: 'Line out' },
  { id: 'usb', name: 'USB DAC' },
  { id: 'hdmi', name: 'HDMI' },
] as const;

const members = {
  Downstairs: ['Window speaker', 'Sofa speaker', 'Counter speaker', 'Kitchen shelf'],
  'Studio pair': ['Desk monitor', 'Studio rear'],
};

interface Scene {
  readonly living: string;
  readonly kitchen: string;
}

interface Identified {
  readonly id: string;
}

type Cleanup = (action: () => Promise<unknown>) => void;

/**
 * Mock only: fetch in the signed-in document so the mock service worker sees the request. On the
 * stack every write goes through the driver, which renews its own one-minute access credential.
 */
async function write<T>(page: Page, method: string, path: string, status: number, data?: object): Promise<T> {
  const answer = await page.evaluate(async ({ method, path, data }) => {
    const response = await fetch(`/api/v1${path}`, {
      method,
      ...(data === undefined ? {} : {
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data),
      }),
    });
    return { status: response.status, body: await response.json() };
  }, { method, path, data });
  expect(answer.status, `${method} ${path}: ${JSON.stringify(answer.body)}`).toBe(status);
  return answer.body as T;
}

async function seed(page: Page, driver: Driver, cleanup: Cleanup): Promise<Scene> {
  const admin = driver.firstAdmin();
  await gotoSignedIn(page, driver, admin, '/rooms', 'rooms-admin-empty');
  // The mock's empty house still has a speaker group of its own.
  if (driver.kind === 'mock') await write(page, 'DELETE', `/speaker-groups/${GROUP_IDS.evening}`, 200);
  const roomByName = new Map<string, TestRoom>();
  const speakerByName = new Map<string, Identified>();

  for (const name of rooms) {
    if (driver.kind === 'stack') {
      const room = await driver.createRoom({ name });
      cleanup(() => driver.deleteRoom(room));
      roomByName.set(name, await driver.renameRoom(room, name));
    } else {
      roomByName.set(name, await write(page, 'POST', '/rooms', 201, { name }));
    }
  }

  for (const [name, roomName, savedVolume, outputId] of speakers) {
    const room = roomByName.get(roomName)!;
    const offline = name === 'Studio rear';
    if (driver.kind === 'stack') {
      const node = await driver.createNode({ outputs });
      const speaker = await driver.adoptNode(admin, node, { name, room });
      cleanup(() => driver.removeSpeaker(speaker.id));
      await driver.waitOnline(speaker);
      await driver.configureSpeaker(speaker.id, { savedVolume, outputId });
      if (offline) {
        await driver.goOffline(node);
        await driver.waitOffline(speaker);
      }
      speakerByName.set(name, speaker);
    } else {
      const pending = await callMock<Identified & { pairingCode: string }>(page, 'addPendingNode');
      const speaker = await write<Identified>(page, 'POST', `/pending-speakers/${pending.id}/adopt`, 200, {
        name, roomId: room.id, pairingCode: pending.pairingCode,
      });
      await callMock(page, 'setSpeakerOnline', speaker.id, true);
      await write(page, 'PATCH', `/speakers/${speaker.id}`, 200, { savedVolume });
      await callMock(page, 'setSpeakerOutputs', speaker.id, outputs.map(({ id, name }) => ({ id, label: name })), outputId);
      if (offline) await callMock(page, 'setSpeakerOnline', speaker.id, false);
      speakerByName.set(name, speaker);
    }
  }

  for (const name of groups) {
    const speakerIds = members[name].map((speaker) => speakerByName.get(speaker)!.id);
    if (driver.kind === 'stack') {
      const group = await driver.createSpeakerGroup({ name, speakerIds });
      cleanup(() => driver.deleteSpeakerGroup(group));
      await driver.updateSpeakerGroup(group, { name });
    } else {
      await write(page, 'POST', '/speaker-groups', 201, { name, speakerIds });
    }
  }

  return driver.kind === 'stack'
    ? seedStackPlayback(page, driver, roomByName, cleanup)
    : seedMockPlayback(page, roomByName);
}

// Start Kitchen first so Living room is the featured/default session.
const playingOrder = ['Kitchen', 'Living room'] as const;
/** The mock's drawn pictures (`mockCoverPng`): coral bars on plum, an amber sun over teal water. */
const mockArt = { Kitchen: 1, 'Living room': 0 } as const;

/** Two covers of our own, drawn in the browser: a low sun over the sea, and autumn leaves. */
async function drawCover(page: Page, room: (typeof playingOrder)[number]): Promise<Uint8Array> {
  const data = await page.evaluate((sea) => {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 480;
    const pen = canvas.getContext('2d')!;
    const disc = (x: number, y: number, radius: number, colour: string) => {
      pen.fillStyle = colour;
      pen.beginPath();
      pen.arc(x, y, radius, 0, 2 * Math.PI);
      pen.fill();
    };
    pen.fillStyle = sea ? '#1c3f7c' : '#7a2f14';
    pen.fillRect(0, 0, 480, 480);
    if (sea) {
      disc(300, 210, 104, '#f2b34a');
      for (const [y, colour] of [[290, '#2f6fb0'], [350, '#1b4c8a'], [410, '#12305f']] as const) {
        pen.fillStyle = colour;
        pen.beginPath();
        pen.moveTo(0, 480);
        for (let x = 0; x <= 480; x += 8) pen.lineTo(x, y + 14 * Math.sin((x + y) / 46));
        pen.lineTo(480, 480);
        pen.fill();
      }
    } else {
      for (const [x, y, radius, colour] of [
        [90, 120, 130, '#a8431b'], [350, 90, 150, '#c9601f'], [230, 250, 130, '#e08a2e'], [70, 360, 120, '#c9601f'],
        [410, 330, 130, '#a8431b'], [250, 440, 110, '#f0b65a'],
      ] as const) disc(x, y, radius, colour);
    }
    return canvas.toDataURL('image/png').split(',')[1]!;
  }, room === 'Living room');
  return new Uint8Array(Buffer.from(data, 'base64'));
}

async function seedStackPlayback(page: Page, driver: Driver, roomByName: Map<string, TestRoom>, cleanup: Cleanup) {
  const name = 'Listening library';
  const created = await driver.createLibrary({ name, source: 'server', published: true });
  cleanup(async () => expect(await driver.deleteLibrary(created)).toBe(204));
  const library = await driver.updateLibrary(created, { name });
  // The server accepts only 44.1 or 48 kHz, and the integration stack caps uploads at 2 MiB: 20 s of
  // mono 44.1 kHz PCM fits, and the queue repeats the album so each session outlasts a capture case.
  const sampleRate = 44_100;
  const audio = wavBytes(sampleRate * 20, 0, { channels: 1, sampleRate });
  for (const room of playingOrder) {
    const album = await driver.createLibraryFolder(library, undefined, albums[room]);
    expect(album.status, `folder ${albums[room]}`).toBe(201);
    const songs = [tracks[room], ...moreSongs[room]].map((song) => [song, audio] as const);
    for (const [file, bytes] of [['cover.png', await drawCover(page, room)] as const, ...songs]) {
      expect((await driver.uploadLibraryFile(library, album.itemId, file, bytes)).status, `${albums[room]}/${file}`).toBe(201);
    }
  }
  for (const name of plainFolders) {
    expect((await driver.createLibraryFolder(library, undefined, name)).status, `folder ${name}`).toBe(201);
  }
  const sessions = new Map<string, TestPlayback>();
  for (const name of playingOrder) {
    const playback = await driver.startFilePlayback(
      { kind: 'room', room: roomByName.get(name)! }, { library, path: [albums[name], tracks[name]] },
    );
    cleanup(() => driver.stopPlayback(playback));
    // The rest of the album, then two more rounds of it.
    const album = [tracks[name], ...moreSongs[name]];
    for (const song of [...album.slice(1), ...album, ...album]) {
      const appended = await driver.editQueue(playback, { op: 'append', item: { library, path: [albums[name], song] } });
      expect(appended.status, `append ${song}`).toBe(200);
    }
    await expect.poll(async () => (await driver.getPlaybackSession(playback)).sourceStatus).toBe('connected');
    sessions.set(name, playback);
  }
  return { kitchen: sessions.get('Kitchen')!.id, living: sessions.get('Living room')!.id };
}

async function seedMockPlayback(page: Page, roomByName: Map<string, TestRoom>) {
  const name = 'Listening library';
  const library = await write<Identified>(page, 'POST', '/libraries', 201, { name, kind: 'server_folder' });
  await write(page, 'POST', `/libraries/${library.id}/publish`, 200, { audienceAcknowledged: true });
  const ids = await callMock<string[]>(page, 'addLibraryEntries', library.id, null, [
    ...playingOrder.map((room) => ({
      type: 'folder',
      name: albums[room],
      children: [tracks[room], ...moreSongs[room]].map((name) => ({ name, type: 'file', supported: true, embeddedCover: true, art: mockArt[room] })),
    })),
    ...plainFolders.map((name) => ({ type: 'folder', name, children: [] })),
  ]);
  const sessions = new Map<string, string>();
  for (const [index, room] of playingOrder.entries()) {
    const session = await write<Identified & { startedAt: string }>(page, 'POST', '/playback/sessions', 201, {
      target: { kind: 'room', id: roomByName.get(room)!.id },
      source: { kind: 'file', libraryId: library.id, itemId: ids[index] },
    });
    sessions.set(room, session.id);
    // The start time has whole seconds; within one second the order of the rooms would be their random IDs'.
    await page.waitForFunction((second) => Math.floor(Date.now() / 1000) > second, Math.floor(Date.parse(session.startedAt) / 1000));
  }
  return { kitchen: sessions.get('Kitchen')!, living: sessions.get('Living room')! };
}

export const test = driverTest.extend<{ scene: Scene }>({
  scene: async ({ page, driver }, use) => {
    const actions: (() => Promise<unknown>)[] = [];
    const failures: unknown[] = [];
    try {
      const scene = await seed(page, driver, (action) => actions.push(action));
      if (driver.kind === 'stack') await page.goto('/rooms');
      await use(scene);
    } finally {
      for (const action of actions.reverse()) {
        try {
          await action();
        } catch (error) {
          failures.push(error);
        }
      }
    }
    if (failures.length > 0) throw new AggregateError(failures, 'Visual fixture cleanup failed');
  },
});
