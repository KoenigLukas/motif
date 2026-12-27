import type { Page } from '@playwright/test';
import { api } from '../appApi';
import { gotoSignedIn } from '../appNav';
import { expect, test } from '../driver/fixtures';
import type { Driver, TestPlayback, TestRoom, TestUser } from '../driver/types';
import {
  captureNode,
  h1,
  masterSlider,
  nowPlaying,
  rowEntry,
  cleanups,
  runCleanups,
  sessionBar,
  showInBar,
  startConnected,
} from '../playbackHelpers';
import { actor, speakerOf, type SpeakerRef } from '../roomHelpers';

// Real-system tests of playback (I5.3): they record how the real server answers the CD5 gaps
// (start-playback Q5, Q10, Q11; stop-playback Q3; permissions Q5; live-updates Q6; speakers Q5) and
// the real cases the mock cannot reach. They need the stack and skip on the mock. Where a test calls
// the App API directly it does so as the signed-in page (same cookies, same origin), through `api()`
// (../appApi).
// The integration configuration shortens the source wait to 30 s and the reconnect grace to 10 s.

const STACK_ONLY = 'Needs the real stack: the mock has no server and no nodes.';

// A test makes its own nodes and sessions, and several share one stack.
test.describe.configure({ timeout: 120_000 });

interface World {
  readonly room: TestRoom;
  readonly capture: SpeakerRef;
  /** A member that is not the capture node (the session survives it going away). */
  readonly member: SpeakerRef;
  readonly session: TestPlayback;
}

/** A room of two Bluetooth-capable speakers with a connected session started by the worker administrator. */
async function connectedRoom(driver: Driver, name: string): Promise<World> {
  const room = await driver.createRoom({ name });
  const first = await speakerOf(driver, 'unused', `${name} first`, { room });
  const second = await speakerOf(driver, 'unused', `${name} second`, { room });
  const session = await startConnected(driver, { kind: 'room', room }, [first, second]);
  if (!session) {
    throw new Error('A stack session is expected.');
  }
  const capture = captureNode([first, second]) === first.node ? first : second;
  return { room, capture, member: capture === first ? second : first, session };
}

/** A file playback on `room`, opened as `viewer`; repeated, so that no test can see it end. */
async function repeatedFile(page: Page, driver: Driver, viewer: TestUser, room: TestRoom, libraryName: string): Promise<TestPlayback> {
  const library = await driver.createLibrary({ name: libraryName, published: true, source: 'scratch' });
  const session = await driver.startFilePlayback({ kind: 'room', room }, { library, path: ['01-first.wav'] });
  cleanups.push(() => driver.stopPlayback(session));
  await gotoSignedIn(page, driver, viewer, `/playback/${session.id}`);
  await expect(h1(page)).toHaveText(`Playback on ${room.name}`);
  const { incarnation } = await driver.getPlaybackSession(session);
  expect((await api(page, 'PUT', `/playback/sessions/${session.id}/repeat`, { incarnation, mode: 'all' })).status).toBe(200);
  return session;
}

// Sessions, faults and offline nodes a test leaves are undone when it ends (the stack is shared).
test.afterEach(runCleanups);

test.describe('Playback against the real server (I5)', () => {
  // Verifies: FR-PLAY-002, FR-PLAY-007
  test('plays two rooms concurrently and stops one without changing the other', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const first = await connectedRoom(driver, 'Concurrent downstairs');
    const second = await connectedRoom(driver, 'Concurrent upstairs');
    // Start on a page beside Playing: Playing is the player itself and has no bar (FEAT-162).
    const viewer = await actor(driver, { useRooms: [first.room, second.room] });
    await gotoSignedIn(page, driver, viewer, '/rooms');
    await expect.poll(async () => (await driver.getPlaybackSession(first.session)).sourceStatus).toBe('connected');
    await expect.poll(async () => (await driver.getPlaybackSession(second.session)).sourceStatus).toBe('connected');
    for (const [world, title] of [[first, 'Glass Harbour'], [second, 'Paper Moons']] as const) {
      await driver.setTrack(page, { sessionId: world.session.id, node: world.capture.node }, { title });
      await expect(rowEntry(page, world.room.name)).toHaveAccessibleName(new RegExp(`: ${title}, `));
    }
    const otherBefore = await driver.getPlaybackSession(second.session);
    const firstBefore = await driver.getPlaybackSession(first.session);

    // Choosing the other entry moves the shown song and the buttons to it, and back.
    for (const [shown, hidden, title] of [[first, second, 'Glass Harbour'], [second, first, 'Paper Moons'], [first, second, 'Glass Harbour']] as const) {
      await rowEntry(page, shown.room.name).click();
      await expect(rowEntry(page, shown.room.name)).toHaveAttribute('aria-current', 'true');
      await expect(sessionBar(page, shown.room.name)).toContainText(title);
      await expect(sessionBar(page, hidden.room.name)).toHaveCount(0);
      await expect(nowPlaying(page).getByRole('button', { name: /^Stop/ })).toHaveAccessibleName(`Stop playback on ${shown.room.name}`);
    }

    const details = nowPlaying(page).getByRole('link', { name: new RegExp(first.room.name) });
    await expect(details).toHaveAttribute('href', `/playback/${first.session.id}`);
    await details.click();
    await expect(page).toHaveURL(new RegExp(`/playback/${first.session.id}$`));
    await expect(h1(page)).toHaveText(`Playback on ${first.room.name}`);

    const master = masterSlider(page.locator('main'));
    await master.focus();
    await page.keyboard.press((firstBefore.masterVolume ?? 0) > 0 ? 'PageDown' : 'PageUp');
    await expect.poll(async () => (await driver.getPlaybackSession(first.session)).masterVolume)
      .not.toBe(firstBefore.masterVolume);
    expect(await driver.getPlaybackSession(second.session)).toEqual(otherBefore);

    // Away from Playing the bar is there again and offers both; stop the first one there.
    await page.goto('/rooms');
    await showInBar(page, first.room.name);
    await nowPlaying(page).getByRole('button', { name: `Stop playback on ${first.room.name}` }).click();
    // The controlled session is gone: the bar asks for another choice and keeps no controls,
    // even with one session left.
    // It says so as the name of the row, which has the focus when the pressed Stop still had it.
    await expect(nowPlaying(page).getByRole('group', { name: 'Choose another playback' })).toBeVisible();
    await expect(nowPlaying(page).getByRole('button', { name: /^Stop/ })).toHaveCount(0);
    await expect(rowEntry(page, second.room.name)).toBeVisible();
    await expect.poll(async () => (await api(page, 'GET', `/playback/sessions/${first.session.id}`)).status).toBe(404);
    expect(await driver.getPlaybackSession(second.session)).toEqual(otherBefore);

    // Choosing the remaining session brings its controls back; it is unchanged.
    await showInBar(page, second.room.name);
    const secondDetails = nowPlaying(page).getByRole('link', { name: new RegExp(second.room.name) });
    await expect(secondDetails).toHaveAttribute('href', `/playback/${second.session.id}`);
    await expect(nowPlaying(page).getByRole('button', { name: `Stop playback on ${second.room.name}` })).toBeVisible();
    expect(await driver.getPlaybackSession(second.session)).toEqual(otherBefore);
  });

  // Verifies: FR-PLAY-013
  test('an open playback page follows a room that joins and the first room that leaves', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const first = await driver.createRoom({ name: 'Song starts here' });
    const second = await driver.createRoom({ name: 'Song moves here' });
    await speakerOf(driver, 'unused', 'Left behind', { room: first });
    const joining = await speakerOf(driver, 'unused', 'Joining in', { room: second });
    const viewer = await actor(driver, { useRooms: [first, second] });
    // A file, not a phone: the speaker that receives a phone cannot be taken out.
    const library = await driver.createLibrary({ name: 'Moving music', published: true, source: 'scratch' });
    const session = await driver.startFilePlayback({ kind: 'room', room: first }, { library, path: ['01-first.wav'] });
    cleanups.push(() => driver.stopPlayback(session));
    const path = `/playback/sessions/${session.id}`;
    await gotoSignedIn(page, driver, viewer, `/playback/${session.id}`);
    await expect(h1(page)).toHaveText(`Playback on ${first.name}`);
    // Repeated, so that no test can see the file end (the scratch file lasts 600 s).
    const { incarnation } = await driver.getPlaybackSession(session);
    expect((await api(page, 'PUT', `${path}/repeat`, { incarnation, mode: 'all' })).status).toBe(200);
    // Both rooms have one speaker and so one row; its button says whether the room is in.
    const speakers = page.locator('main').getByRole('list', { name: 'Speakers' });
    const button = (name: string) => speakers.getByRole('button', { name, exact: true });
    await expect(button(`Take ${first.name} out`)).toBeVisible();
    await expect(button(`Add ${second.name}`)).toBeVisible();
    // Gone after a reload: the page has to follow by its live updates.
    await page.evaluate(() => Object.assign(window, { notReloaded: true }));

    const added = await api(page, 'POST', `${path}/targets`, { target: { kind: 'room', id: second.id } });
    expect(added.status, added.text).toBe(200);
    await expect(button(`Take ${second.name} out`)).toBeVisible();
    await expect
      .poll(async () => (await driver.getPlaybackSession(session)).members.map((member) => member.status))
      .toEqual(['playing', 'playing']);

    const removed = await api(page, 'POST', `${path}/targets/remove`, { target: { kind: 'room', id: first.id } });
    expect(removed.status, removed.text).toBe(200);
    await expect(h1(page)).toHaveText(`Playback on ${second.name}`);
    await expect(button(`Add ${first.name}`)).toBeVisible();
    await expect(button(`Take ${second.name} out`)).toBeVisible();
    expect(await page.evaluate(() => 'notReloaded' in window)).toBe(true);
    const after = await driver.getPlaybackSession(session);
    expect(after).toMatchObject({ lifecycle: 'active', sourceStatus: 'connected' });
    expect(after.members).toMatchObject([{ speakerId: joining.id, status: 'playing' }]);
  });

  // Verifies: FR-PLAY-013
  test('a second room is added with its button and the first one taken out, and the playback is the second room', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const first = await driver.createRoom({ name: 'Button starts here' });
    const second = await driver.createRoom({ name: 'Button adds this' });
    await speakerOf(driver, 'unused', 'Button left', { room: first });
    await speakerOf(driver, 'unused', 'Button right', { room: second });
    const viewer = await actor(driver, { useRooms: [first, second] });
    const session = await repeatedFile(page, driver, viewer, first, 'Button music');
    const statuses = async () => (await driver.getPlaybackSession(session)).members.map((member) => member.status);
    const button = (name: string) => page.locator('main').getByRole('button', { name, exact: true });

    await button(`Add ${second.name}`).click();
    await expect.poll(statuses).toEqual(['playing', 'playing']);
    await expect(button(`Take ${second.name} out`)).toBeVisible();
    await button(`Take ${first.name} out`).click();
    await expect(h1(page)).toHaveText(`Playback on ${second.name}`);
    await expect(button(`Add ${first.name}`)).toBeVisible();
    await expect.poll(statuses).toEqual(['playing']);
  });

  // Verifies: FR-PLAY-013, FR-PLAY-005
  test('adding a room that plays asks first: Cancel changes nothing, confirm moves it and ends its playback', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const first = await driver.createRoom({ name: 'Takes over' });
    const second = await driver.createRoom({ name: 'Gets taken' });
    await speakerOf(driver, 'unused', 'Takeover left', { room: first });
    const taken = await speakerOf(driver, 'unused', 'Takeover right', { room: second });
    const viewer = await actor(driver, { useRooms: [first, second] });
    const library = await driver.createLibrary({ name: 'Taken music', published: true, source: 'scratch' });
    const other = await driver.startFilePlayback({ kind: 'room', room: second }, { library, path: ['01-first.wav'] });
    cleanups.push(() => driver.stopPlayback(other));
    const session = await repeatedFile(page, driver, viewer, first, 'Taking music');
    const members = async () => (await driver.getPlaybackSession(session)).members.map((member) => member.speakerId);
    const add = page.locator('main').getByRole('button', { name: `Add ${second.name}`, exact: true });
    const question = page.getByRole('alertdialog', { name: `Add ${second.name}?` });

    await add.click();
    await expect(question).toContainText(`Playback on ${second.name} ends.`);
    await question.getByRole('button', { name: 'Cancel' }).click();
    await expect(question).toHaveCount(0);
    expect(await members()).toHaveLength(1);
    expect((await api(page, 'GET', `/playback/sessions/${other.id}`)).status).toBe(200);

    await add.click();
    await question.getByRole('button', { name: `Add ${second.name}` }).click();
    await expect.poll(members).toContain(taken.id);
    await expect.poll(async () => (await api(page, 'GET', `/playback/sessions/${other.id}`)).status).toBe(404);
    await expect(page.locator('main').getByRole('button', { name: `Take ${second.name} out`, exact: true })).toBeVisible();
  });

  // Verifies: FR-PLAY-013, FR-PLAY-007
  test('a speaker held by a playback on a room without Use reads "In use" and names no playback', { tag: '@integrated' }, async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const own = await driver.createRoom({ name: 'Own music' });
    const foreign = await driver.createRoom({ name: 'Foreign music' });
    await speakerOf(driver, 'unused', 'Own speaker', { room: own });
    const held = await speakerOf(driver, 'unused', 'Held speaker', { room: foreign });
    // Use on the speaker, none on the room its playback was started on.
    const viewer = await actor(driver, { useRooms: [own], useSpeakers: [held] });
    const library = await driver.createLibrary({ name: 'Foreign songs', published: true, source: 'scratch' });
    const other = await driver.startFilePlayback({ kind: 'room', room: foreign }, { library, path: ['01-first.wav'] });
    cleanups.push(() => driver.stopPlayback(other));
    await repeatedFile(page, driver, viewer, own, 'Own songs');

    const row = page.locator(`main li[data-place="speaker:${held.id}"]`);
    await expect(row).toContainText('In use');
    await expect(row.getByRole('button')).toHaveCount(0);
    const list = page.locator('main').getByRole('list', { name: 'Speakers' });
    await expect(list).not.toContainText(foreign.name);
    await expect(list).not.toContainText('01-first');
  });
});
