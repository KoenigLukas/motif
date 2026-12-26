import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { expectHitArea, expectScreenPasses, settle } from './axe';
import type { Driver, TestUser } from './driver/types';
import { expect, test } from './driver/fixtures';
import { ROOM_PLAN_SCREENS } from './roomPlanHelpers';
import {
  actor,
  ATTIC_SPEAKER_IDS,
  groupOf,
  openAs,
  openDialog,
  placeCard,
  roomOf,
  speakerOf,
  SPEAKER_IDS,
} from './roomHelpers';

// The merged accessibility pass of the rooms, speaker groups and room plan screens (CD4, NFR-APP-002).

interface Prepared {
  readonly user: TestUser;
  readonly path: string;
  /** Waits for the state under test (and opens a dialog when the screen is checked with one). */
  readonly ready: (page: Page) => Promise<void>;
  /** Extra checks at 360 px, after the merged pass. */
  readonly phone?: (page: Page) => Promise<void>;
  /** Axe also at the widths where Home changes its columns: one, two, and the side pane. */
  readonly everyLayout?: boolean;
}

/** Axe in both schemes at the widths `expectScreenPasses` leaves out. */
async function expectAxeInEveryLayout(page: Page, label: string): Promise<void> {
  for (const colorScheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme });
    for (const width of [390, 900, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await settle(page, colorScheme);
      const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze();
      expect(violations.map(({ id, nodes }) => ({ id, targets: nodes.map(({ target }) => target) })), `${label}, ${colorScheme}, ${width}px`).toEqual([]);
    }
  }
}

interface RoomScreen {
  readonly name: string;
  readonly scenario: string;
  readonly prepare: (driver: Driver) => Promise<Prepared>;
}

const SCREENS: readonly RoomScreen[] = [
  {
    name: '/rooms (administrator)',
    scenario: 'rooms-admin',
    prepare: async (driver) => {
      // A fresh stack has no room yet, and the list is drawn only with one.
      await roomOf(driver, 'kitchen', 'Kitchen');
      return {
        user: await actor(driver, { role: 'admin' }),
        path: '/rooms',
        ready: async (page) => {
          await expect(placeCard(page, 'Kitchen')).toBeVisible();
          await expect(page.getByRole('button', { name: 'Create', exact: true })).toBeVisible();
        },
        everyLayout: true,
        phone: async (page) => {
          const stop = page.getByRole('main').getByRole('button', { name: /^Stop playback on/ }).first();
          await stop.scrollIntoViewIfNeeded();
          await expectHitArea(stop, 'Stop on a card');
        },
      };
    },
  },
  {
    // Playing, quiet, offline and empty places side by side, as a standard user sees them.
    name: '/rooms (with a session)',
    scenario: 'queue-covers',
    prepare: async (driver) => {
      const kitchen = await roomOf(driver, 'kitchen', 'Kitchen');
      const patio = await roomOf(driver, 'patio', 'Patio');
      await speakerOf(driver, SPEAKER_IDS.kitchen, 'Kitchen', { room: kitchen });
      const user = await actor(driver, { useRooms: [kitchen], manageRooms: [patio] });

      return {
        user,
        path: '/rooms',
        ready: async (page) => {
          await expect(placeCard(page, kitchen.name)).toBeVisible();
          // Paused, so the time in the bar stands still for the scan.
          await placeCard(page, patio.name).getByRole('button', { name: `Pause playback on ${patio.name}` }).click();
          await expect(placeCard(page, patio.name).getByRole('button', { name: `Resume playback on ${patio.name}` })).toBeVisible();
        },
        everyLayout: true,
      };
    },
  },
  {
    name: '/rooms/:id (Manage, with members)',
    scenario: 'rooms',
    prepare: async (driver) => {
      const attic = await roomOf(driver, 'attic', 'Attic');
      const lamp = await speakerOf(driver, ATTIC_SPEAKER_IDS.lamp, 'Attic lamp', { room: attic });
      const radio = await speakerOf(driver, ATTIC_SPEAKER_IDS.radio, 'Attic radio', { room: attic, online: false });
      return {
        user: await actor(driver, { manageRooms: [attic], manageSpeakers: [lamp, radio] }),
        path: `/rooms/${attic.id}`,
        ready: async (page) => {
          await expect(page.getByRole('heading', { level: 1, name: attic.name })).toBeVisible();
          await expect(page.getByRole('button', { name: `More actions for ${radio.name}` })).toBeVisible();
        },
      };
    },
  },
  {
    name: '/speaker-groups/:id (Manage, with members)',
    scenario: 'speaker-groups',
    prepare: async (driver) => {
      const deck = await speakerOf(driver, SPEAKER_IDS.deck, 'Deck');
      const lamp = await speakerOf(driver, ATTIC_SPEAKER_IDS.lamp, 'Attic lamp');
      const party = await groupOf(driver, 'party', 'Party', [deck, lamp]);
      return {
        user: await actor(driver, { manageGroups: [party], manageSpeakers: [deck, lamp] }),
        path: `/speaker-groups/${party.id}`,
        ready: async (page) => {
          await expect(page.getByRole('heading', { level: 1, name: party.name })).toBeVisible();
          await expect(page.getByRole('button', { name: `More actions for ${deck.name}` })).toBeVisible();
        },
      };
    },
  },
  {
    name: '/speakers/:id with the Change room dialog open',
    scenario: 'rooms',
    prepare: async (driver) => {
      const patio = await roomOf(driver, 'patio', 'Patio');
      const study = await roomOf(driver, 'study', 'Study');
      const deck = await speakerOf(driver, SPEAKER_IDS.deck, 'Deck', { room: patio });
      return {
        user: await actor(driver, { manageRooms: [patio, study], manageSpeakers: [deck] }),
        path: `/speakers/${deck.id}`,
        ready: async (page) => {
          await expect(page.getByRole('heading', { level: 1, name: deck.name })).toBeVisible();
          await page.getByRole('button', { name: /^Room/ }).click();
          await expect(openDialog(page, `Room of ${deck.name}`)).toBeVisible();
        },
      };
    },
  },
];

// One merged pass over the rooms, speaker groups and room plan screens; one page load per screen (ADR 0094).
// Verifies: NFR-APP-002 (Narrow viewport)
test('the rooms, groups and plan screens pass axe, overflow and targets', async ({ page, driver }) => {
  test.setTimeout(600_000);
  for (const screen of SCREENS) {
    const { user, path, ready, phone, everyLayout } = await screen.prepare(driver);
    await page.setViewportSize({ width: 1280, height: 800 });
    await openAs(page, driver, user, path, screen.scenario);
    await ready(page);
    await expectScreenPasses(page, screen.name);
    await phone?.(page);
    if (everyLayout) await expectAxeInEveryLayout(page, screen.name);
  }
  for (const state of ROOM_PLAN_SCREENS) {
    await page.setViewportSize({ width: 1280, height: 800 });
    await state.ready(page, driver);
    await expectScreenPasses(page, `room plan, ${state.name}`);
  }
});
