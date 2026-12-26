import type { Page } from '@playwright/test';
import { expectHitArea, expectNoAxeViolations, expectScreenPasses } from './axe';
import { expect, test } from './driver/fixtures';
import type { Driver, TestUser } from './driver/types';
import { expectNoHorizontalOverflow } from './helpers';
import {
  openAs,
  pendingNode,
  PENDING_NODE_IDS,
  provisionSpeaker,
  speakerRow,
  userWith,
} from './speakerHelpers';

const LOG_MARKUP = 'output <b>analog</b> underrun (3 frames)';

interface SpeakerScreen {
  readonly name: string;
  /** Sets up the data (mock: nothing, the scenario seeds it) and returns how to open the screen. */
  readonly prepare: (driver: Driver) => Promise<{
    user: TestUser;
    path: string;
    scenario: string;
    /** Opens the state under test after the page has loaded, then waits for it. */
    ready: (page: Page) => Promise<void>;
    /** Extra checks at 360 px, after the merged pass. */
    phone?: (page: Page) => Promise<void>;
  }>;
}

const SCREENS: readonly SpeakerScreen[] = [
  {
    name: '/speakers (administrator)',
    prepare: async (driver) => {
      const left = await provisionSpeaker(driver, {
        mock: { key: 'livingRoomLeft', name: 'Living room left' },
        online: false,
      });
      return {
        user: await userWith(driver, { role: 'admin' }),
        path: '/speakers',
        scenario: 'speakers-admin',
        ready: async (page) => {
          await expect(page.getByRole('list', { name: 'Speakers' })).toBeVisible();
          await expect(speakerRow(page, left.name)).toContainText('last seen');
        },
        // BUG-036: what a thumb presses here has the 44 px touch target.
        phone: async (page) => {
          // The pass had the first speaker beside the list (SK-32): the list alone is checked here.
          await page.getByRole('link', { name: 'Back to Speakers' }).click();
          await expect(page.getByRole('list', { name: 'Speakers' })).toBeVisible();
          await expectNoAxeViolations(page, '/speakers alone, light, 360px', 'light');
          await expectNoHorizontalOverflow(page, '/speakers alone, 360x800');
          const off = page.getByRole('radiogroup', { name: 'Connection status' }).getByText('Off', { exact: true });
          await off.scrollIntoViewIfNeeded();
          await expectHitArea(off, 'the Off filter');
        },
      };
    },
  },
  {
    name: '/speakers/:id (Manage)',
    prepare: async (driver) => {
      const kitchen = await provisionSpeaker(driver, { mock: { key: 'kitchen', name: 'Kitchen' } });
      return {
        user: await userWith(driver, { manageSpeakers: [kitchen] }),
        path: `/speakers/${kitchen.id}`,
        scenario: 'speakers-manage',
        ready: async (page) => {
          await expect(page.getByRole('heading', { level: 1, name: kitchen.name })).toBeVisible();
          await expect(page.getByRole('slider', { name: 'Volume at the start' })).toBeVisible();
          await expect(page.getByRole('radiogroup', { name: 'Output' })).toBeVisible();
        },
      };
    },
  },
  {
    name: '/speakers/:id (Manage, room dialog open)',
    prepare: async (driver) => {
      const deck = await provisionSpeaker(driver, { mock: { key: 'deck', name: 'Deck' } });
      return {
        user: await userWith(driver, { manageSpeakers: [deck] }),
        path: `/speakers/${deck.id}`,
        scenario: 'rooms-manage',
        ready: async (page) => {
          await page.getByRole('button', { name: /^Room/ }).click();
          await expect(page.getByRole('alertdialog', { name: `Room of ${deck.name}` })).toBeVisible();
          await expect(page.getByRole('radio', { name: 'Study' })).toBeVisible();
        },
      };
    },
  },
  {
    name: '/speakers/:id (administrator, media path result)',
    prepare: async (driver) => {
      const kitchen = await provisionSpeaker(driver, { mock: { key: 'kitchen', name: 'Kitchen' } });
      return {
        user: await userWith(driver, { role: 'admin' }),
        path: `/speakers/${kitchen.id}`,
        scenario: 'speakers-admin',
        ready: async (page) => {
          await page.getByRole('button', { name: 'Check' }).click();
          await expect(page.getByText(/^Checked /)).toBeVisible();
        },
      };
    },
  },
  {
    name: '/speakers/:id/logs (administrator)',
    prepare: async (driver) => {
      const kitchen = await provisionSpeaker(driver, {
        mock: { key: 'kitchen', name: 'Kitchen' },
        logs: [LOG_MARKUP],
      });
      return {
        user: await userWith(driver, { role: 'admin' }),
        path: `/speakers/${kitchen.id}/logs`,
        scenario: 'speakers-admin',
        ready: async (page) => {
          await expect(page.getByRole('heading', { level: 1, name: `Logs of ${kitchen.name}` })).toBeVisible();

          await expect(page.getByText(LOG_MARKUP)).toBeVisible();
        },
      };
    },
  },
  {
    name: '/admin/pending-speakers with the add sheet open',
    prepare: async (driver) => {
      const admin = await userWith(driver, { role: 'admin' });
      const pending = await pendingNode(driver, admin, {
        placeholder: 'pi-kitchen',
        code: '7KQ2-M9XD',
        id: PENDING_NODE_IDS.kitchen,
      });
      return {
        user: admin,
        path: '/admin/pending-speakers',
        scenario: 'pending-several',
        ready: async (page) => {
          await expect(page.getByRole('heading', { level: 1, name: 'Administration' })).toBeVisible();
          await page.getByRole('button', { name: `Add ${pending.placeholder}` }).click();
          await expect(page.getByRole('dialog', { name: `Add ${pending.placeholder}` })).toBeVisible();
        },
      };
    },
  },
];

// One merged pass over the speaker screens; one page load per screen (ADR 0094).
// Verifies: NFR-APP-002 (Keyboard and screen reader use; no colour-only status; 360 px)
// Verifies: NFR-APP-002 (Keyboard use and 360 px: fingerprint wraps at group boundaries, sheet keeps its fields visible; the pending-speakers screen with the add sheet)
test('the speaker screens pass axe, overflow and targets', async ({ page, driver }) => {
  test.setTimeout(300_000);
  for (const screen of SCREENS) {
    const prepared = await screen.prepare(driver);
    await page.setViewportSize({ width: 1280, height: 800 });
    await openAs(page, driver, prepared.user, prepared.path, prepared.scenario);
    await prepared.ready(page);
    await expectScreenPasses(page, screen.name);
    await prepared.phone?.(page);
  }
});
