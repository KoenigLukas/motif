import { randomUUID } from 'node:crypto';
import type { Page } from '@playwright/test';
import type { components } from '../../src/api/generated/app-api';
import { api, type Answer } from '../appApi';
import { gotoSignedIn } from '../appNav';
import { expect, test } from '../driver/fixtures';
import { SimControl } from '../driver/sim';
import type { Driver, PlaybackTarget, TestNode, TestPlayback, TestUser } from '../driver/types';
import { openOtherContext } from '../live';
import { captureNode, runCleanups, speakerTarget, startConnected, startWaiting } from '../playbackHelpers';
import { actor, placeCard, roomOf, speakerOf, type SpeakerRef } from '../roomHelpers';

// The cover and controls of a Bluetooth phone on the real stack (FEAT-164, FR-AUDIO-023), through
// the App API as the signed-in page; node-sim plays the capture node and its phone. The first two tests
// also look at Home, where the page of the viewer stays open. The integration configuration shortens the reconnect grace to 10 s.

const STACK_ONLY = 'Needs the real stack: the mock has no server and no nodes.';
const ALL_CONTROLS = ['pause', 'resume', 'next', 'previous'] as const;

type Session = components['schemas']['PlaybackSession'];

test.describe.configure({ timeout: 120_000 });
test.afterEach(runCleanups);

interface Phone {
  readonly page: Page;
  /** The speaker, which has no room and so its own card on Home. */
  readonly name: string;
  readonly sim: SimControl;
  readonly node: TestNode;
  readonly playback: TestPlayback;
}

async function sessionOf({ page, playback }: Phone): Promise<Session> {
  const answer = await api(page, 'GET', `/playback/sessions/${playback.id}`);
  expect(answer.status, answer.text).toBe(200);
  return answer.body as Session;
}

async function control(phone: Phone, action: (typeof ALL_CONTROLS)[number]): Promise<Answer> {
  const { incarnation } = await sessionOf(phone);
  return api(phone.page, 'POST', `/playback/sessions/${phone.playback.id}/${action}`, { incarnation });
}

/** The phone reports its state and the controls its player takes. */
async function phoneReports(phone: Phone, state: 'playing' | 'paused'): Promise<void> {
  await phone.sim.emitEvent(phone.node, 'bluetooth_playback_changed', {
    playback: { state, controls: ALL_CONTROLS },
  });
}

/** The phone plays another song; returns its track ID. */
async function phonePlays(phone: Phone, title: string): Promise<string> {
  const trackId = randomUUID();
  await phone.sim.emitEvent(phone.node, 'bluetooth_track_changed', { title, artist: 'Stack Duo', trackId });
  return trackId;
}

/** A playback on one speaker with a connected, playing phone, seen by a user with Use on it. */
async function connectedPhone(page: Page, driver: Driver, name: string): Promise<Phone> {
  const speaker = await speakerOf(driver, 'unused', name);
  if (!speaker.node) {
    throw new Error('A stack speaker has a node.');
  }
  const playback = await startConnected(driver, { kind: 'speaker', speakerId: speaker.id }, [speaker]);
  if (!playback) {
    throw new Error('A stack session is expected.');
  }
  const viewer = await actor(driver, { useSpeakers: [speaker] });
  await gotoSignedIn(page, driver, viewer, '/rooms');
  const phone: Phone = { page, name: speaker.name, sim: new SimControl(), node: speaker.node, playback };
  await phoneReports(phone, 'playing');
  return phone;
}

const coverPath = (phone: Phone, coverId: string): string => `/api/v1/playback/sessions/${phone.playback.id}/covers/${coverId}`;

/** The phone's current cover, which must be there. */
async function coverIdOf(phone: Phone): Promise<string> {
  const coverId = (await sessionOf(phone)).bluetoothTrack?.coverId;
  expect(coverId, 'the song has a cover').toBeDefined();
  return coverId!;
}

const coverStatus = async (phone: Phone, coverId: string): Promise<number> =>
  (await phone.page.request.get(coverPath(phone, coverId))).status();

test.describe('Cover and controls of a Bluetooth phone against the real server (FEAT-164)', () => {
  // Verifies: FR-AUDIO-023, FR-PLAY-007 (title at once, cover later, gone with the song)
  test('shows the title of a phone song at once and its cover later, until the next song', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const phone = await connectedPhone(page, driver, 'Cover smoke');
    await phonePlays(phone, 'Paper Moons');
    const titled = await sessionOf(phone);
    expect(titled.bluetoothTrack).toEqual({ title: 'Paper Moons', artist: 'Stack Duo' });
    const card = placeCard(page, phone.name);
    await expect(card.getByText('Paper Moons', { exact: true })).toBeVisible();
    await expect(card.locator('img')).toHaveCount(0);

    expect((await phone.sim.uploadCover(phone.node, { picture: 'png' })).status).toBe(204);
    const coverId = await coverIdOf(phone);
    expect((await sessionOf(phone)).incarnation).toBe(titled.incarnation);
    const image = await page.request.get(coverPath(phone, coverId));
    expect(image.status()).toBe(200);
    expect(image.headers()['content-type']).toBe('image/png');
    expect(image.headers()['x-content-type-options']).toBe('nosniff');
    // node-sim's picture: a PNG of 8 x 8 pixels.
    const bytes = await image.body();
    expect([...bytes.subarray(0, 4)]).toEqual([0x89, 0x50, 0x4e, 0x47]);
    expect([bytes.readUInt32BE(16), bytes.readUInt32BE(20)]).toEqual([8, 8]);
    await expect(card.locator('img')).toHaveAttribute('src', new RegExp(`${coverPath(phone, coverId)}$`));
    const again = await page.request.get(coverPath(phone, coverId), {
      headers: { 'If-None-Match': image.headers()['etag'] ?? '' },
    });
    expect(again.status()).toBe(304);

    await phonePlays(phone, 'Glass Harbour');
    expect((await sessionOf(phone)).bluetoothTrack).toEqual({ title: 'Glass Harbour', artist: 'Stack Duo' });
    expect(await coverStatus(phone, coverId)).toBe(404);
    await expect(card.getByText('Glass Harbour', { exact: true })).toBeVisible();
    await expect(card.locator('img')).toHaveCount(0);
  });

  // Verifies: FR-AUDIO-023, IR-AUDIO-003 (pause, resume and next reach the phone)
  test('pauses, resumes and skips through the phone', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const phone = await connectedPhone(page, driver, 'Control smoke');
    await phonePlays(phone, 'Paper Moons');
    expect((await sessionOf(phone)).controls).toEqual([...ALL_CONTROLS]);

    // Pause from the card of the speaker, the others through the App API.
    const card = placeCard(page, phone.name);
    await card.getByRole('button', { name: `Pause playback on ${phone.name}` }).click();
    await expect.poll(async () => (await sessionOf(phone)).sourceStatus).toBe('paused');
    await expect(card.getByRole('button', { name: `Resume playback on ${phone.name}` })).toBeVisible();
    const resumed = await control(phone, 'resume');
    expect(resumed.status, resumed.text).toBe(200);
    await expect.poll(async () => (await sessionOf(phone)).sourceStatus).toBe('connected');
    const next = await control(phone, 'next');
    expect(next.status, next.text).toBe(200);
    await expect.poll(async () => (await sessionOf(phone)).bluetoothTrack?.title).toMatch(/^Simulated song /);
    const received = (await driver.nodeSession(phone.node)).received.filter(
      (call) => call.operation === 'controlBluetoothPlayback',
    );
    expect(received.map((call) => call.status)).toEqual([200, 200, 200]);
  });

  // Verifies: FR-AUDIO-023 (the state follows the phone, also when it does not react)
  test('follows a pause on the phone and leaves the state when the phone is silent', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const phone = await connectedPhone(page, driver, 'Silent phone');
    await phonePlays(phone, 'Paper Moons');
    await phoneReports(phone, 'paused');
    await expect.poll(async () => (await sessionOf(phone)).sourceStatus).toBe('paused');

    await phone.sim.setPhone(phone.node, 'silent');
    const before = await sessionOf(phone);
    const resumed = await control(phone, 'resume');
    expect([resumed.status, resumed.code]).toEqual([504, 'phone_no_response']);
    const previous = await control(phone, 'previous');
    expect(previous.status, previous.text).toBe(200);
    const after = await sessionOf(phone);
    expect([after.sourceStatus, after.incarnation, after.bluetoothTrack]).toEqual([
      before.sourceStatus,
      before.incarnation,
      before.bluetoothTrack,
    ]);
  });

  // Verifies: FR-AUDIO-023 (only a JPEG or PNG of the current song is taken)
  test('refuses a late cover, another picture type and a picture that is too large', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const phone = await connectedPhone(page, driver, 'Refused covers');
    const before = await phonePlays(phone, 'Paper Moons');
    await phonePlays(phone, 'Glass Harbour');
    const late = await phone.sim.uploadCover(phone.node, { picture: 'png', trackId: before });
    expect([late.status, late.code]).toEqual([409, 'stale_track']);
    const gif = await phone.sim.uploadCover(phone.node, { picture: 'gif' });
    expect([gif.status, gif.code]).toEqual([400, 'validation_failed']);
    const large = await phone.sim.uploadCover(phone.node, { picture: 'too_large' });
    expect([large.status, large.code]).toEqual([413, 'body_too_large']);
    expect((await sessionOf(phone)).bluetoothTrack).toEqual({ title: 'Glass Harbour', artist: 'Stack Duo' });
  });

  // Verifies: FR-PLAY-007, FR-APP-016 (cover and controls need Use on the origin)
  test('hides the cover and the controls from a user without Use', { tag: '@integrated' }, async ({ browser, page, driver }, testInfo) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const phone = await connectedPhone(page, driver, 'Hidden phone');
    await phonePlays(phone, 'Paper Moons');
    expect((await phone.sim.uploadCover(phone.node, { picture: 'jpeg' })).status).toBe(204);
    const coverId = await coverIdOf(phone);
    const { incarnation } = await sessionOf(phone);

    const other = await openOtherContext(browser, testInfo);
    try {
      const strangerPage = await other.newPage();
      await gotoSignedIn(strangerPage, driver, await actor(driver), '/rooms');
      const cover = await api(strangerPage, 'GET', `/playback/sessions/${phone.playback.id}/covers/${coverId}`);
      expect([cover.status, cover.code]).toEqual([404, 'not_found']);
      const pause = await api(strangerPage, 'POST', `/playback/sessions/${phone.playback.id}/pause`, { incarnation });
      expect([pause.status, pause.code]).toEqual([404, 'not_found']);
    } finally {
      await other.close();
    }
    expect(await coverStatus(phone, coverId)).toBe(200);
  });

  // Verifies: FR-AUDIO-016, FR-AUDIO-023 (grace for a paused phone; cover ends with the source and the playback)
  test('gives a paused phone the reconnect grace and drops the cover with source and playback', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const phone = await connectedPhone(page, driver, 'Paused disconnect');
    await phonePlays(phone, 'Paper Moons');
    expect((await phone.sim.uploadCover(phone.node, { picture: 'png' })).status).toBe(204);
    const coverId = await coverIdOf(phone);
    await phoneReports(phone, 'paused');
    await expect.poll(async () => (await sessionOf(phone)).sourceStatus).toBe('paused');
    expect(await coverStatus(phone, coverId)).toBe(200);

    await phone.sim.emitEvent(phone.node, 'source_disconnected');
    const lost = await sessionOf(phone);
    expect([lost.sourceStatus, lost.controls, lost.bluetoothTrack]).toEqual(['reconnect_wait', [], undefined]);
    expect(lost.sourceDeadlineAt).toBeTruthy();
    expect(await coverStatus(phone, coverId)).toBe(404);

    await driver.connectSource(phone.node);
    await phoneReports(phone, 'playing');
    const back = await sessionOf(phone);
    expect([back.sourceStatus, back.sourceDeadlineAt ?? null, back.controls]).toEqual(['connected', null, [...ALL_CONTROLS]]);

    await phonePlays(phone, 'Glass Harbour');
    expect((await phone.sim.uploadCover(phone.node, { picture: 'png' })).status).toBe(204);
    const last = await coverIdOf(phone);
    expect(await driver.stopPlayback(phone.playback)).toBe(200);
    await expect.poll(async () => coverStatus(phone, last)).toBe(404);
  });
});

type RememberedPhone = components['schemas']['RememberedPhone'];

async function rememberedPhones(page: Page): Promise<RememberedPhone[]> {
  const answer = await api(page, 'GET', '/me/bluetooth-phones');
  expect(answer.status, answer.text).toBe(200);
  return (answer.body as { items: RememberedPhone[] }).items;
}

/** `user` starts on the target and a phone connects at `node`; the playback is stopped again. Returns the phone's ID. */
async function pairPhone(driver: Driver, user: TestUser, target: PlaybackTarget, node: TestNode): Promise<string> {
  const playback = (await startWaiting(driver, target, user))!;
  const phoneId = randomUUID();
  const { attemptId } = await driver.requestPairing(node);
  await driver.reportPairingEnded(node, attemptId, 'paired');
  await new SimControl().emitEvent(node, 'source_connected', { phone: { phoneId, name: 'Stack phone' } });
  expect(await driver.stopPlayback(playback)).toBe(200);
  return phoneId;
}

/** What the server tells the node about remembered phones at `user`'s next start; the playback is stopped again. */
async function phonesAtStart(driver: Driver, user: TestUser, speaker: SpeakerRef) {
  const playback = (await startWaiting(driver, speakerTarget(speaker), user))!;
  const phones = await new SimControl().capturePhones(speaker.node!);
  expect(await driver.stopPlayback(playback)).toBe(200);
  return phones;
}

test.describe('Remembered phones against the real server (FEAT-178)', () => {
  // Verifies: FR-AUDIO-024 (listed for the starter and named at their next start)
  test('remembers a phone for the starter and sends it under starter next time', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const speaker = await speakerOf(driver, 'unused', 'Remember smoke');
    const owner = await actor(driver, { useSpeakers: [speaker] });
    await gotoSignedIn(page, driver, owner, '/rooms');
    const phoneId = await pairPhone(driver, owner, speakerTarget(speaker), speaker.node!);

    expect((await rememberedPhones(page)).map((phone) => [phone.name, phone.speaker?.id])).toEqual([['Stack phone', speaker.id]]);
    await page.goto('/profile');
    await expect(page.getByRole('list', { name: 'Phones' })).toContainText('Stack phone');
    expect(await phonesAtStart(driver, owner, speaker)).toEqual({ known: [phoneId], starter: [phoneId] });
  });

  // Verifies: FR-AUDIO-024 (only the person who paired the phone)
  test('does not give a phone to another user who starts on the speaker', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const speaker = await speakerOf(driver, 'unused', 'Foreign smoke');
    const owner = await actor(driver, { useSpeakers: [speaker] });
    const other = await actor(driver, { useSpeakers: [speaker] });
    const phoneId = await pairPhone(driver, owner, speakerTarget(speaker), speaker.node!);

    await gotoSignedIn(page, driver, other, '/rooms');
    expect(await phonesAtStart(driver, other, speaker)).toEqual({ known: [phoneId], starter: [] });
    expect(await rememberedPhones(page)).toEqual([]);
  });

  // Verifies: FR-AUDIO-024 (a removed phone needs the code again)
  test('leaves a removed phone out of both lists at the next start', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const speaker = await speakerOf(driver, 'unused', 'Removed phone');
    const owner = await actor(driver, { useSpeakers: [speaker] });
    await gotoSignedIn(page, driver, owner, '/rooms');
    await pairPhone(driver, owner, speakerTarget(speaker), speaker.node!);

    const [phone] = await rememberedPhones(page);
    const removed = await api(page, 'DELETE', `/me/bluetooth-phones/${phone!.id}`);
    expect(removed.status, removed.text).toBe(204);
    expect(await phonesAtStart(driver, owner, speaker)).toEqual({ known: [], starter: [] });
  });

  // Verifies: FR-AUDIO-024 (a room receives on the speaker that knows the starter's phone)
  test('receives a room on the speaker that knows the phone of the starter', { tag: '@integrated' }, async ({ driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const room = await roomOf(driver, 'kitchen', 'Phone room');
    const speakers = [
      await speakerOf(driver, 'unused', 'Room first', { room }),
      await speakerOf(driver, 'unused', 'Room second', { room }),
    ];
    // Without a phone the room would receive on the first by ID.
    const knowing = speakers.find((speaker) => speaker.node !== captureNode(speakers))!;
    const owner = await actor(driver, { useSpeakers: speakers, useRooms: [room] });
    const phoneId = await pairPhone(driver, owner, speakerTarget(knowing), knowing.node!);

    const playback = (await startWaiting(driver, { kind: 'room', room }, owner))!;
    expect((await new SimControl().capturePhones(knowing.node!))?.starter).toEqual([phoneId]);
    expect(await driver.stopPlayback(playback)).toBe(200);
  });
});
