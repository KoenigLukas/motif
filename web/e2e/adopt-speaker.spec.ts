import type { Locator, Page } from '@playwright/test';
import { expect, test } from './driver/fixtures';
import { fieldByLabel } from './helpers';
import { callMock, openLive } from './live';
import {
  openAs,
  openNewSpeakerSheet,
  pendingNode,
  PENDING_NODE_IDS,
  requestCounter,
  uniqueName,
  userWith,
} from './speakerHelpers';

// Browser tests of the adoption flow, on the contract mock and (tests tagged @integrated) on the real
// stack with node-sim nodes made through the driver (CD3, adopt-speaker.md, docs/integration.md).
// Not run in a browser, by design: FR-DISC-002 "Rejected node stays out" beyond the row leaving
// the list (E11, a new registration of a rejected identity is a node-side and server-side rule).
// Mock-only (no tag): an expired pairing code (10-minute lifetime, no configuration key).

const INTEGRATED = { tag: '@integrated' };
const PENDING_URL = '/admin/pending-speakers';
const KITCHEN_CODE = '7KQ2-M9XD';
const OTHER_CODE = 'B4TN-5RHW';
const SHEET_NAME = (placeholder: string) => `Add ${placeholder}`;

const pendingRow = (page: Page, placeholder: string): Locator =>
  page.getByRole('listitem').filter({ hasText: placeholder });

async function fillAndAdopt(
  sheet: Locator,
  values: { code: string; name: string },
): Promise<void> {
  await fieldByLabel(sheet, 'Pairing code').fill(values.code);
  await fieldByLabel(sheet, 'Name').fill(values.name);
  await sheet.getByText('Both keys match', { exact: true }).click();
  await sheet.getByRole('button', { name: 'Add speaker' }).click();
}

const KITCHEN = { placeholder: 'pi-kitchen', code: KITCHEN_CODE, id: PENDING_NODE_IDS.kitchen };

test.describe('Adopt a pending speaker', () => {
  // Verifies: FR-APP-009 (Adopt a node)
  // Verifies: FR-DISC-002 (Adoption)
  // Verifies: FR-DISC-005 (Offline speaker remains manageable: listed after adoption)
  // Verifies: ADR 0015 (D-126) (Server control fingerprint and node identity shown for comparison; explicit match check)
  // Verifies: NFR-APP-001 (Terms: Pending speaker, Adopt, speaker, room)
  test('adopts a node after the match check, shows Connecting, then online (AD-3 to AD-6)', INTEGRATED, async ({
    page,
    driver,
  }) => {
    const admin = await userWith(driver, { role: 'admin' });
    const fixture = await pendingNode(driver, admin, KITCHEN);
    if (driver.kind === 'mock') {
      await openLive(page, PENDING_URL, 'pending-several');
    } else {
      await openAs(page, driver, admin, PENDING_URL, 'pending-several');
    }
    await expect(page.getByRole('heading', { level: 1, name: 'Administration' })).toBeVisible();
    await expect(pendingRow(page, fixture.placeholder)).toContainText('Reject');

    const sheet = await openNewSpeakerSheet(page, fixture.placeholder);
    await expect(sheet).toContainText("Key of this speaker");
    await expect(sheet).toContainText('Key of this server');
    if (fixture.node) {
      // The identity the sheet shows is the one node setup shows (read from node-sim).
      const alnum = (text: string) => text.replace(/[^A-Za-z0-9]/g, '');
      expect(alnum(await sheet.innerText())).toContain(alnum(await driver.fingerprint(fixture.node)));
    }
    // The match check gates Adopt (AD-3): nothing is sent without it.
    await expect(sheet.getByRole('button', { name: 'Add speaker' })).toBeDisabled();
    await expect(sheet).toContainText('Switch on "Both keys match" once you have compared them.');
    const name = driver.kind === 'mock' ? 'Kitchen left' : uniqueName('Kitchen left');
    await fieldByLabel(sheet, 'Pairing code').fill(` ${fixture.code} `);
    await fieldByLabel(sheet, 'Name').fill(name);
    await sheet.getByText('Both keys match', { exact: true }).click();
    await expect(sheet.getByRole('button', { name: 'Add speaker' })).toBeEnabled();
    const adoptions = requestCounter(page, driver, 'adoptSpeaker', 'POST', /\/adopt$/);
    expect(await adoptions()).toBe(0);
    await sheet.getByRole('button', { name: 'Add speaker' }).click();

    await expect(sheet).toHaveCount(0);
    await expect(page.getByText(`${name} is added. Connecting.`)).toBeVisible();
    await expect(pendingRow(page, fixture.placeholder)).toHaveCount(0);
    expect(await adoptions()).toBe(1);

    // The notice links to the speaker (AD-6), which shows online after its first heartbeat.
    const link = page.getByRole('link', { name: 'Open speaker' });
    await expect(link).toBeVisible();
    const href = await link.getAttribute('href');
    const speakerId = href?.split('/').pop() ?? '';
    if (driver.kind === 'mock') {
      await callMock(page, 'setSpeakerOnline', speakerId, true);
    }
    await expect(page.getByText(`${name} is online.`)).toBeVisible({
      timeout: driver.kind === 'mock' ? 3_000 : 20_000,
    });
    if (driver.kind === 'mock') {
      // The code cannot be reused, and the speaker is listed (AD-6).
      expect(await callMock<string | null>(page, 'getPairingCode', PENDING_NODE_IDS.kitchen)).toBeNull();
    }
    await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Speakers', exact: true }).click();
    await expect(page.getByRole('link', { name, exact: true })).toBeVisible();
  });

  // Verifies: FR-APP-009 (Wrong code)
  // Verifies: FR-DISC-002 (A code for another speaker is refused)
  // Verifies: FR-APP-006 (Failed save; No premature navigation)
  test('refuses a wrong code, stays on the sheet and keeps the typed code (AD-7, E1)', async ({
    page,
    driver,
  }) => {
    const admin = await userWith(driver, { role: 'admin' });
    const fixture = await pendingNode(driver, admin, KITCHEN);
    await openAs(page, driver, admin, PENDING_URL, 'pending-several');
    const sheet = await openNewSpeakerSheet(page, fixture.placeholder);
    // A code that is not this node's code (on the mock, the code of the other pending node).
    await fillAndAdopt(sheet, { code: OTHER_CODE, name: 'Galley' });
    await expect(sheet).toContainText("That pairing code doesn't match this speaker, or it has expired.");
    await expect(page.getByRole('dialog', { name: SHEET_NAME(fixture.placeholder) })).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`${PENDING_URL}(\\?|$)`));
    await expect(fieldByLabel(sheet, 'Name')).toHaveValue('Galley');
    await expect(fieldByLabel(sheet, 'Pairing code')).toHaveValue(OTHER_CODE);
    await sheet.getByRole('button', { name: 'Cancel' }).click();
    await expect(pendingRow(page, fixture.placeholder)).toBeVisible();
  });
});

