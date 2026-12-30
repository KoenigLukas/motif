import type { Page } from '@playwright/test';
import { expect, test } from './driver/fixtures';
import type { Driver, TestRoom } from './driver/types';
import { runCleanups, startConnected } from './playbackHelpers';
import { speakerOf } from './roomHelpers';
import {
  expectToast,
  openAs,
  provisionSpeaker,
  SPEAKER_IDS,
  speakerHeading,
  speakerRow,
  type SpeakerRef,
  userWith,
} from './speakerHelpers';

// Browser tests of the speaker screens on the contract mock (CD3, speakers.md); the integrated
// speaker checks are in integrated/speakers.spec.ts and adopt-speaker.spec.ts.
// Not run in a browser, by design:
// - FR-SPKR-005 "Explicit cleanup refusal": E10, server side (Q5, milestone A).
// - FR-APP-015 "The retrieval bound is enforced by the server": server side (Q9).
// - FR-SPKR-005 "Missing original-target Use" (E7): no mock scenario holds a session whose
//   origin target the user lacks Use on; covered by SpeakerRemove unit tests.
// - FR-APP-003 "rights change while the page is open" (E17): no mock control changes rights.

const main = (page: Page) => page.locator('main');

/** A seeded room of the mock scenario. */
async function roomFor(mockName: string): Promise<TestRoom> {
  return { id: '', name: mockName };
}

/** A speaker with a running (connected) Bluetooth session and a user who manages it. Mock: the seeded Deck. */
async function playingDeck(driver: Driver): Promise<{ deck: SpeakerRef; user: Awaited<ReturnType<typeof userWith>> }> {
  const deck = await speakerOf(driver, SPEAKER_IDS.deck, 'Deck');
  const user = await userWith(driver, { manageSpeakers: [deck] });
  await startConnected(driver, { kind: 'speaker', speakerId: deck.id }, [deck]);
  return { deck, user };
}

// Sessions the tests start (startConnected), armed faults and the like are undone when a test ends.
test.afterEach(runCleanups);

test.describe('Speaker list', () => {
  // The list alone: from 1280 px a speaker opens beside it (SK-32).
  test.use({ viewport: { width: 1279, height: 800 } });

  // Verifies: FR-DISC-007 (User sees offline state)
  // Verifies: FR-DISC-007 (The offline label respects inherited Use: Deck, Use through the Patio room, goes Offline)
  // Verifies: FR-SPKR-001 (Room hidden from the user is not disclosed)
  // Verifies: NFR-APP-002 (Keyboard and screen reader use; no colour-only status; 360 px)
  test('lists speakers with Offline, room and hidden-room states (SK-1 to SK-5)', async ({
    page,
    driver,
  }) => {
    const kitchenRoom = await roomFor('Kitchen');
    const hiddenRoom = await roomFor('Living room');
    const kitchen = await provisionSpeaker(driver, { mock: { key: 'kitchen', name: 'Kitchen' }, room: kitchenRoom });
    const left = await provisionSpeaker(driver, {
      mock: { key: 'livingRoomLeft', name: 'Living room left' },
      online: false,
    });
    const right = await provisionSpeaker(driver, {
      mock: { key: 'livingRoomRight', name: 'Living room right' },
      room: hiddenRoom,
    });
    const user = await userWith(driver, { useSpeakers: [kitchen, left, right], useRooms: [kitchenRoom] });
    await openAs(page, driver, user, '/speakers', 'speakers');
    await expect(speakerHeading(page)).toHaveText('Speakers');
    // The mock's fourth speaker is Deck (playing); the stack user has three.
    await expect(main(page)).toContainText('4 speakers');

    const paneOf = (speaker: string) => speakerRow(page, speaker).locator('xpath=ancestor::section[1]');
    const kitchenRow = speakerRow(page, kitchen.name);
    await expect(kitchenRow).toContainText('Online');
    // The pane's head names the room and opens it; the description is on the speaker page only.
    await expect(paneOf(kitchen.name).getByRole('heading').getByRole('link')).toHaveAttribute('href', /^\/rooms\//);
    await expect(paneOf(kitchen.name)).toContainText(kitchenRoom.name);
    await expect(kitchenRow).not.toContainText('Above the stove');

    const leftRow = speakerRow(page, left.name);
    await expect(leftRow).toContainText('Offline');
    // A standard user gets no last heartbeat.
    await expect(leftRow).not.toContainText('last seen');
    await expect(leftRow.getByRole('button')).toHaveCount(0);

    // The Living room is hidden from the user: neither named nor reported as "Without a room".
    const rightRow = speakerRow(page, right.name);
    await expect(rightRow).toContainText('Online');
    await expect(paneOf(right.name).getByRole('heading')).toHaveText('Other speakers');
    await expect(main(page)).not.toContainText('Without a room');
    await expect(main(page).locator(`a[href="/rooms/${hiddenRoom.id}"]`)).toHaveCount(0);

    const deck = speakerRow(page, 'Deck');
    await expect(deck).toContainText('Playing');
    await expect(paneOf('Deck').getByRole('heading')).toHaveText('Patio');
  });
});

test.describe('Speaker details and rights', () => {
  // Verifies: FR-SPKR-001 (User with Use sees details without administrator-only data)
  // Verifies: FR-SPKR-002 (Use alone does not allow renaming)
  // Verifies: FR-SPKR-004 (Use alone does not allow removal)
  // Verifies: FR-SPKR-006 (Controls follow Manage)
  // Verifies: FR-AUDIO-005 (Use alone cannot change saved volume)
  // Verifies: FR-APP-003 (Controls follow rights)
  test('gives Use alone the details as text and no controls (SK-9, SK-14)', async ({
    page,
    driver,
  }) => {
    const kitchen = await provisionSpeaker(driver, { mock: { key: 'kitchen', name: 'Kitchen' } });
    const user = await userWith(driver, { useSpeakers: [kitchen] });
    await openAs(page, driver, user, `/speakers/${kitchen.id}`, 'speakers');
    await expect(speakerHeading(page)).toHaveText(kitchen.name);
    await expect(main(page)).toContainText('Quiet');
    await expect(main(page)).not.toContainText('Last heartbeat');
    // The mock seeds a description and a saved volume of 40; a new node starts at 100.
    await expect(main(page)).toContainText(/Volume at the start\s*40/);
    await expect(main(page)).toContainText('Above the stove');
    await expect(main(page)).toContainText(/Output\s*Analog \(headphone jack\)/);
    await expect(page.getByRole('button', { name: 'Edit details' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Remove speaker' })).toHaveCount(0);
    await expect(main(page).getByRole('slider')).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'All entries' })).toHaveCount(0);
    await expect(main(page)).not.toContainText('Check the connection');
  });
});

test.describe('Move a speaker', () => {
  // Verifies: FR-SPKR-003 (Move a speaker between rooms and clear the room)
  // Verifies: FR-ROOM-008 (Both views enforce the same Manage rule)
  test('moves a speaker to another room by its tile (RA-1 to RA-4)', async ({ page, driver }) => {
    const deck = await speakerOf(driver, SPEAKER_IDS.deck, 'Deck');
    const user = await userWith(driver, { manageSpeakers: [deck] });
    await openAs(page, driver, user, `/speakers/${deck.id}`, 'rooms-manage');
    const row = main(page).getByRole('listitem').filter({ hasText: /^Room/ });
    await expect(row).toContainText('Patio');
    await row.getByRole('button').click();
    const dialog = page.getByRole('alertdialog');
    // Every room is a tile with its symbol; the sentence says what the move does.
    await dialog.locator('label').filter({ hasText: 'Study' }).click();
    await expect(dialog).toContainText('Deck will leave Patio and join Study.');
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expectToast(page, `${deck.name} moved to Study.`);
    await expect(row).toContainText('Study');
  });
});

test.describe('Remove speaker', () => {
  test.use({ viewport: { width: 1280, height: 800 } });

  // Verifies: FR-SPKR-007 (Confirmation warns about playback that will stop)
  // Verifies: FR-SPKR-005 (Authorized removal ends the session first)
  // Verifies: FR-APP-007 (Destructive action confirms and names the playback)
  test('warns about the playback that will stop and then removes the speaker (SK-21, SK-22)', async ({
    page,
    driver,
  }) => {
    test.setTimeout(120_000);
    const { deck, user } = await playingDeck(driver);
    await openAs(page, driver, user, `/speakers/${deck.id}`, 'speakers');
    // Remove speaker is at the foot of the edit dialog.
    await page.getByRole('button', { name: 'Edit details' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Remove speaker' }).click();
    const dialog = page.getByRole('alertdialog', { name: /^Remove speaker/ });
    await expect(dialog).toContainText(
      `${deck.name} is playing. Its playback will be stopped, then ${deck.name} will be removed.`,
    );
    await dialog.getByRole('button', { name: 'Remove speaker' }).click();
    // First of all: a toast is gone after six seconds, which a slow host needs for the rest.
    await expectToast(page, `Speaker ${deck.name} removed. Its playback was stopped.`);
    // Beside the list the first speaker that is left opens (SK-32).
    await expect(speakerHeading(page)).toHaveText('Kitchen');
    // The dialog left with its page: the next page's heading has the focus, not a button that is gone.
    await expect(speakerHeading(page)).toBeFocused();
    await expect(speakerRow(page, deck.name)).toHaveCount(0);
  });
});

test.describe('Speaker log', () => {
  test.use({ viewport: { width: 390, height: 844 } });

  // Verifies: FR-APP-015 (SK-24 to SK-26: the newest line is what an administrator sees first)
  test('opens at the newest of many lines, on the speaker page and on the log page', async ({ page, driver }) => {
    const kitchen = await provisionSpeaker(driver, { mock: { key: 'kitchen', name: 'Kitchen' } });
    const admin = await driver.createUser({ role: 'admin' });
    // The mock holds a few lines only: the page is given as many as it asks for.
    await page.addInitScript(() => {
      const real = window.fetch;
      window.fetch = async (input, init) => {
        const url = new URL(input instanceof Request ? input.url : String(input), window.location.href);
        const answer = await real(input, init);
        if (!url.pathname.endsWith('/logs')) return answer;
        const count = Number(url.searchParams.get('limit'));
        const lines = Array.from({ length: count }, (_, index) => ({
          receivedAt: new Date(Date.UTC(2026, 10, 21, 9, 0, index)).toISOString(),
          level: (['info', 'debug', 'info', 'warning', 'info', 'error'] as const)[index % 6],
          text: `line ${index + 1} of ${count}: output analog, 48000 Hz, buffer 80 ms`,
        }));
        return Response.json({ lines });
      };
    });
    await openAs(page, driver, admin, `/speakers/${kitchen.id}`, 'speakers-admin');
    const viewer = page.getByRole('region', { name: `Log lines of ${kitchen.name}` });
    const isInViewer = (text: string) =>
      viewer.evaluate((box, words) => {
        const line = [...box.querySelectorAll('li')].find((item) => item.textContent?.includes(words))?.getBoundingClientRect();
        const view = box.getBoundingClientRect();
        return line !== undefined && line.bottom <= view.bottom + 1 && line.top >= view.top - 1;
      }, text);
    await expect.poll(() => isInViewer('line 20 of 20:')).toBe(true);
    // Only the viewer moved, not the page.
    expect(await main(page).evaluate((element) => element.scrollTop)).toBe(0);

    await page.getByRole('link', { name: 'All entries' }).click();
    await expect.poll(() => isInViewer('line 200 of 200:')).toBe(true);
    await expect(viewer.getByText('line 200 of 200:')).toBeInViewport({ ratio: 1 });
    // The keys scroll it, and Refresh comes back to the newest line.
    await viewer.focus();
    await page.keyboard.press('Home');
    await expect.poll(() => isInViewer('line 1 of 200:')).toBe(true);
    await page.getByRole('button', { name: 'Refresh' }).click();
    await expect.poll(() => isInViewer('line 200 of 200:')).toBe(true);
  });
});

test.describe('Speaker media path', () => {
  // Verifies: NFR-AUDIO-002 (an administrator tests a speaker's media path and reads each stage)
  test("an administrator tests a speaker's media path", { tag: '@integrated' }, async ({ page, driver }) => {
    const kitchen = await provisionSpeaker(driver, { mock: { key: 'kitchen', name: 'Kitchen' } });
    const admin = await userWith(driver, { role: 'admin' });
    await openAs(page, driver, admin, `/speakers/${kitchen.id}`, 'speakers-admin');

    const row = main(page).getByRole('listitem').filter({ hasText: 'Check the connection' });
    await row.getByRole('button', { name: 'Check' }).click();

    // The test takes up to two node calls (NFR-PLAY-002).
    await expect(row).toContainText(/Checked .*Every stage works/, { timeout: 20_000 });
    const stages = [
      ['Control channel', 'Reachable'],
      ['Media port', 'Reachable'],
      ['Media client', 'Connected'],
      ['Engine versions', 'Same version'],
    ] as const;
    for (const [stage, outcome] of stages) {
      await expect(row.getByRole('listitem').filter({ hasText: stage })).toContainText(outcome);
    }
  });
});

test.describe('The list beside the speaker (from 1280 px)', () => {
  // Verifies: FR-APP-002 (SK-32: the first speaker opens, a switch keeps the focus in the list, Back leaves in one step)
  test('opens the first speaker, switches in place and folds into two pages when narrow', async ({ page, driver }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const admin = await driver.createUser({ role: 'admin' });
    await openAs(page, driver, admin, '/rooms', 'speakers-admin');
    await page.getByRole('navigation').getByRole('link', { name: 'Speakers' }).click();
    await expect(speakerHeading(page)).toHaveText('Kitchen');
    await expect(speakerHeading(page)).toBeFocused();
    await expect(page).toHaveURL(new RegExp(`/speakers/${SPEAKER_IDS.kitchen}$`));
    const link = (name: string) => speakerRow(page, name).getByRole('link', { name, exact: true });
    await expect(link('Kitchen')).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('link', { name: 'Back to Speakers' })).toHaveCount(0);

    await page.getByRole('searchbox').fill('living');
    await link('Living room right').focus();
    await page.keyboard.press('Enter');
    await expect(speakerHeading(page)).toHaveText('Living room right');
    await expect(link('Living room right')).toBeFocused();
    await expect(link('Living room right')).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('searchbox')).toHaveValue('living');

    // The sheet of another speaker opens over its page, and closing it returns to the button in the list.
    await page.getByRole('searchbox').fill('');
    const play = speakerRow(page, 'Kitchen').getByRole('button', { name: 'Play on Kitchen' });
    await play.click();
    await expect(page.getByRole('dialog')).toHaveCount(1);
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(speakerHeading(page)).toHaveText('Kitchen');
    await expect(play).toBeFocused();

    // A narrower window shows the speaker alone, with an open dialog and its text kept.
    await page.getByRole('button', { name: 'Edit details' }).click();
    const name = page.getByRole('alertdialog').getByRole('textbox', { name: 'Name' });
    await name.fill('Stove');
    await page.setViewportSize({ width: 1279, height: 800 });
    await expect(page.locator('main').getByRole('list', { name: 'Speakers', includeHidden: true })).toHaveCount(0);
    await expect(name).toHaveValue('Stove');
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel' }).click();

    await page.goBack();
    await expect(page).toHaveURL(/\/rooms(\?|$)/);
  });
});
