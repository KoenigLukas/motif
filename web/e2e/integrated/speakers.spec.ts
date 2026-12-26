import type { Page } from '@playwright/test';
import { expect, test } from '../driver/fixtures';
import { liveTimeout, openLiveAs, provisionSpeaker, speakerHeading, speakerRow, userWith } from '../speakerHelpers';

// Real-system tests of the speaker screens (I3.3): behaviour only the real server and node-sim have,
// and tests that record the answers to the open I3 gaps. They need the stack and skip on the mock.

const STACK_ONLY = 'Needs the real stack: the mock has no server and no node-sim.';
const main = (page: Page) => page.locator('main');

test.describe('Speakers against the real server and node-sim (I3)', () => {
  // Verifies: FR-DISC-003 (a refused claim shows the warning and the list marker to administrators without a reload)
  // Verifies: FR-DISC-004 (A speaker that stops sending heartbeats shows Offline, and Online again when they resume)
  // Verifies: NFR-DISC-001 (The state change reaches open pages without a reload)
  // Verifies: FR-SPKR-001 (List and details show the connection state)
  test('@integrated shows Offline on the list and the details without a reload, then Online again', async ({
    driver,
    page,
  }) => {
    test.skip(driver.kind === 'mock', STACK_ONLY);
    const speaker = await provisionSpeaker(driver, { mock: { key: 'kitchen', name: 'Kitchen' } });
    if (!speaker.node) {
      throw new Error('The stack speaker has a node.');
    }
    const admin = await userWith(driver, { role: 'admin' });
    await openLiveAs(page, driver, admin, '/speakers', 'speakers');
    const detailsPage = await page.context().newPage();
    // Just below the width that puts the list, with its other speakers, beside the details (SK-32).
    await detailsPage.setViewportSize({ width: 1279, height: 720 });
    const opened = detailsPage.waitForResponse((response) => response.url().includes('/api/v1/events'));
    await detailsPage.goto(`/speakers/${speaker.id}`);
    await opened;

    const row = speakerRow(page, speaker.name);
    await expect(row).toContainText('Online');
    // The page of a speaker says only when it is offline.
    await expect(speakerHeading(detailsPage)).toHaveText(speaker.name);
    await expect(main(detailsPage)).not.toContainText('Offline');

    await driver.goOffline(speaker.node);
    await expect(row).toContainText('Offline', { timeout: liveTimeout(driver) });
    await expect(main(detailsPage).getByText(/^Offline, last seen /)).toBeVisible({ timeout: liveTimeout(driver) });

    await driver.comeOnline(speaker.node);
    await expect(row).toContainText('Online', { timeout: liveTimeout(driver) });
    await expect(main(detailsPage)).not.toContainText('Offline', { timeout: liveTimeout(driver) });

    // A conflicting claim on the speaker's identity (one `wrong_credential` heartbeat) shows the warning
    // on the open details page and the marker on the list, without a reload (FR-DISC-003).
    await driver.setFault(speaker.node, 'sendHeartbeat', { kind: 'wrong_credential' });
    await expect(row).toContainText('Identity conflict', { timeout: liveTimeout(driver) });
    await expect(main(detailsPage)).toContainText('Another device used this speaker', {
      timeout: liveTimeout(driver),
    });
    await detailsPage.close();
  });
});
