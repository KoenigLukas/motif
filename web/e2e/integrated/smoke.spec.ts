import { expect, test } from '../driver/fixtures';
import { callMock } from '../live';
import { playerOnPage } from '../playbackHelpers';

// Verifies: CON-APP-003
// Verifies: FR-AUTH-001
test.describe('Integrated smoke', () => {
  test('@integrated signed-out app loads and the first administrator signs in', async ({ page, driver }) => {
    await driver.waitUntilReady();
    await driver.openSignedOut(page);
    await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible();

    if (driver.kind === 'stack') {
      // Self-test of the mock-control guard (docs/integration.md, "Rules for integrated tests").
      await expect(callMock(page, 'setReady', true)).rejects.toThrow(/not allowed in the integrated project/);
      expect(() => page.clock.install()).toThrow(/not allowed in the integrated project/);
    }

    // The name alone on the door, then beside the icon in the navigation (ADR 0144).
    await expect(page.getByRole('main').getByRole('img', { name: 'motif', exact: true })).toBeVisible();
    await expect(page).toHaveTitle('Sign in - motif');

    await driver.signIn(page, await driver.createUser({ role: 'admin' }));
    await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible();
    const nav = page.getByRole('navigation', { name: 'Main' });
    await expect(nav).toBeVisible();
    await expect(nav.getByRole('img', { name: 'motif', exact: true })).toBeVisible();
    await expect(page).toHaveTitle('Home - motif');
  });
});

// Verifies: FR-AUDIO-001
// Verifies: FR-AUDIO-002
// Verifies: IR-PLAY-003
// Verifies: FR-AUDIO-016
// Verifies: FR-PLAY-007 (Song of a phone)
test.describe('Integrated Bluetooth smoke', () => {
  test('@integrated Bluetooth: start, confirm the code, phone connected, stop', async ({ page, driver }) => {
    test.skip(driver.kind === 'mock', 'The Bluetooth node is simulated by node-sim; the mock has no node.');
    await driver.waitUntilReady();
    const admin = await driver.createUser({ role: 'admin' });
    const node = await driver.createNode({ bluetooth: true });
    const speaker = await driver.adoptNode(admin, node, { name: `Bluetooth ${node.simId.slice(0, 8)}` });
    await driver.waitOnline(speaker);
    const playback = await driver.startPlaybackAs(admin, { kind: 'speaker', speakerId: speaker.id });

    await driver.signIn(page, admin);
    await page.goto(`/playback/${playback.id}`);
    const player = playerOnPage(page);
    await expect(player.getByText('Waiting for a phone', { exact: true })).toBeVisible();

    const { attemptId } = await driver.requestPairing(node, '482913');
    const card = page.getByRole('region', { name: 'Pair your phone' });
    await expect(card.getByText('482 913')).toBeVisible();
    await card.getByRole('button', { name: 'Yes, it matches' }).click();
    await expect(card.getByText('Confirm on your phone too.')).toBeVisible();
    await expect
      .poll(async () => (await driver.nodeSession(node)).session?.pairing?.result, {
        message: 'the node accepted the pairing',
      })
      .toBe('accepted');

    await driver.reportPairingEnded(node, attemptId, 'paired');
    await driver.connectSource(node);
    await expect(card).toHaveCount(0);
    await expect(player.getByText('Waiting for a phone', { exact: true })).toHaveCount(0);
    await expect(player.getByText('A phone is connected.')).toBeAttached();

    const phone = { sessionId: playback.id, node };
    await driver.setTrack(page, phone, { title: 'Glass Harbour', artist: 'Mock Duo' });
    await expect(player.getByText('Glass Harbour', { exact: true })).toBeVisible();
    await expect(player.getByText('Mock Duo', { exact: true })).toBeVisible();
    await driver.setTrack(page, phone, { title: 'Paper Moons' });
    await expect(player.getByText('Paper Moons', { exact: true })).toBeVisible();
    await expect(player.getByText('Mock Duo', { exact: true })).toHaveCount(0);
    await driver.setTrack(page, phone, {});
    await expect(player.getByText('Paper Moons', { exact: true })).toHaveCount(0);

    expect(await driver.stopPlaybackAs(admin, playback)).toBeLessThan(300);
  });
});
