
import { gotoSignedIn, signOutViaNav, usernamePattern } from './appNav';
import { settle } from './axe';
import { expect, test } from './driver/fixtures';
import { callMock } from './live';
import { openDialog, ROOM_IDS, SPEAKER_IDS } from './roomHelpers';
import {
  E2E_TEXT,
  fieldByLabel,
  gotoMocked,
  LAYOUT_TIMEOUT_MS,
} from './helpers';
import { rowEntry, SESSION_IDS, sessionBar, showInBar } from './playbackHelpers';

test.describe('Shell, routing, session lifecycle, and global UI states', () => {
  // Verifies: FR-APP-002
  // Verifies: FR-APP-013
  // Verifies: NFR-APP-002
  test('renders standard user vs administrator shell on desktop (1280x800) and phone (360x800)', async ({
    page,
    driver,
  }) => {
    const standard = await driver.createUser();
    const admin = await driver.createUser({ role: 'admin' });

    // Desktop standard user
    await page.setViewportSize({ width: 1280, height: 800 });
    await gotoSignedIn(page, driver, standard, '/');
    await expect(page).toHaveURL(/\/rooms$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible();
    await expect(page).toHaveTitle('Home - motif');

    const nav = page.getByRole('navigation', { name: 'Main' });
    await expect(nav).toContainText(usernamePattern(standard));
    await expect(nav).toContainText('Standard user');
    const signOutButton = nav.getByRole('button', { name: 'Sign out' });
    await expect(signOutButton).toBeVisible();

    const userNavLinks = nav.getByRole('link');
    await expect(userNavLinks).toHaveCount(4);
    // No library to play from, so no Library (D-244).
    for (const [index, name] of [/^Home/, /^Playing/, /^Speakers/, /Profile/].entries()) {
      await expect(userNavLinks.nth(index)).toHaveAccessibleName(name);
    }
    await expect(nav.getByRole('link', { name: /Administration/i })).toHaveCount(0);
    await expect(nav.getByRole('link', { name: 'Library', exact: true })).toHaveCount(0);

    const desktopDirection = await nav
      .locator('ul')
      .evaluate((el) => getComputedStyle(el).flexDirection);
    expect(desktopDirection).toBe('column');

    // Desktop administrator
    await signOutViaNav(page);
    await driver.signIn(page, admin);
    await expect(nav).toContainText(usernamePattern(admin));
    await expect(nav).toContainText('Administrator');
    await expect(nav.getByRole('link')).toHaveCount(6);
    await expect(nav.getByRole('link', { name: 'Library', exact: true })).toBeVisible();

    const adminNavLink = nav.getByRole('link', { name: /Administration/i });
    await expect(adminNavLink).toBeVisible();

    await adminNavLink.click();
    await expect(page.getByRole('heading', { level: 1, name: 'Administration' })).toBeVisible();
    // /admin leads to Users; the five areas are tabs.
    await expect(page).toHaveTitle('Users - motif');
    for (const area of ['Users', 'Invitations', 'User groups', 'New speakers', 'Libraries']) {
      await expect(page.locator('main').getByRole('link', { name: area })).toBeVisible();
    }

    // Phone administrator: the bottom row, with the rest and Sign out behind More
    await page.setViewportSize({ width: 360, height: 800 });
    await expect(signOutButton).toHaveCount(0);

    const phoneDirection = await nav
      .locator('ul')
      .evaluate((el) => getComputedStyle(el).flexDirection);
    expect(phoneDirection).toBe('row');
    await expect(nav.getByRole('link')).toHaveCount(3);
    const more = nav.getByRole('button', { name: /^More/ });
    await expect(more).toHaveAttribute('aria-current', 'true');
    await more.click();
    const sheet = page.getByRole('dialog', { name: 'More' });
    await expect(sheet.getByRole('link')).toHaveCount(3);
    await expect(sheet.getByRole('link', { name: /Administration/ })).toHaveAttribute('aria-current', 'page');
    await expect(sheet.getByRole('button', { name: 'Sign out' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(more).toBeFocused();

    // Phone standard user: Home and Playing, and only Profile under More.
    await signOutViaNav(page);
    await driver.signIn(page, standard);
    await expect(nav.getByRole('link')).toHaveCount(2);
    await expect(nav.getByRole('link', { name: /Administration/i })).toHaveCount(0);
    await expect(nav.getByRole('link', { name: 'Library', exact: true })).toHaveCount(0);
    await more.click();
    await expect(sheet.getByRole('link')).toHaveCount(2);
    await sheet.getByRole('link', { name: /Profile/ }).click();
    const profile = page.getByRole('heading', { level: 1, name: 'Profile' });
    await expect(profile).toBeFocused();
    await expect(sheet).toHaveCount(0);
    await page.goBack();
    await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible();
  });

  // Verifies: FR-APP-002, FR-APP-017 (D-244: the Library belongs to everyone who may play from one)
  test('the Library stands in the navigation with Use on one, and is an unknown page without', async ({ page }) => {
    await gotoMocked(page, '/rooms?mockScenario=queue');
    const entry = page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Library', exact: true });
    await entry.click();
    await expect(page).toHaveURL(/\/music$/);
    await expect(entry).toHaveAttribute('aria-current', 'page');
    await page.getByRole('navigation', { name: 'Views of the library' }).getByRole('link', { name: 'Folders' }).click();
    await expect(page).toHaveURL(/\/libraries\/[0-9a-f-]{36}/);
    await expect(entry).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('heading', { level: 1, name: /^Library/ })).toBeVisible();
    await gotoMocked(page, '/libraries?mockScenario=user');
    await expect(page.getByRole('heading', { level: 1, name: 'Page not found' })).toBeVisible();
    await expect(entry).toHaveCount(0);
  });

  // Verifies: NFR-APP-002 (A3: a heading the page focuses itself shows no ring, keyboard focus keeps it; BUG-053)
  test('a heading the page focuses shows no focus ring while keyboard focus keeps its ring', async ({ page, driver }) => {
    const user = await driver.createUser();
    await page.setViewportSize({ width: 1280, height: 800 });
    await gotoSignedIn(page, driver, user, '/rooms');
    const heading = page.getByRole('heading', { level: 1, name: 'Home' });
    await expect(heading).toBeVisible();
    const ring = () =>
      page.evaluate(() => {
        const style = getComputedStyle(document.activeElement ?? document.body);
        const outline =
          style.outlineStyle !== 'none' && style.outlineColor !== 'rgba(0, 0, 0, 0)' && parseFloat(style.outlineWidth) > 0;
        return { outline, shadow: style.boxShadow };
      });

    // A key press first, so the browser treats the next focus the page moves as keyboard focus (:focus-visible).
    await page.keyboard.press('Tab');
    expect((await ring()).outline).toBe(true);
    await heading.evaluate((element) => (element as HTMLElement).focus());
    await expect(heading).toBeFocused();
    expect(await ring()).toEqual({ outline: false, shadow: 'none' });
    // Back to the navigation before the heading (a new user's page may have nothing after it).
    await page.keyboard.press('Shift+Tab');
    await expect(heading).not.toBeFocused();
    // Some controls draw their ring on a wrapper (a card or a field), so look up a few levels.
    const keyboardRing = await page.evaluate(() => {
      let element: Element | null = document.activeElement;
      for (let level = 0; element && element !== document.body && level < 4; level += 1) {
        const style = getComputedStyle(element);
        if (style.outlineStyle !== 'none' && style.outlineColor !== 'rgba(0, 0, 0, 0)' && parseFloat(style.outlineWidth) > 0) {
          return true;
        }
        element = element.parentElement;
      }
      return document.activeElement?.outerHTML.slice(0, 200) ?? 'nothing focused';
    });
    expect(keyboardRing).toBe(true);
  });

  // Verifies: FR-OPS-008
  test('gates the app behind Server not ready and recovers via Try now and auto-poll', async ({
    page,
  }) => {
    await gotoMocked(page, '/?mockScenario=not-ready');
    const main = page.locator('main');

    await expect(
      page.getByRole('heading', { level: 1, name: E2E_TEXT.serverNotReadyHeading }),
    ).toBeVisible();
    await expect(main.getByRole('status')).toHaveText(E2E_TEXT.serverNotReadyBody);
    await expect(page.getByRole('navigation')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Sign out' })).toHaveCount(0);

    // Manual recovery
    await callMock(page, 'setReady', true);
    await main.getByRole('button', { name: 'Try now' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible();
    await expect(page).toHaveURL(/\/rooms/);

    // Auto-poll recovery without clicking Try now
    await gotoMocked(page, '/?mockScenario=not-ready');
    await expect(
      page.getByRole('heading', { level: 1, name: E2E_TEXT.serverNotReadyHeading }),
    ).toBeVisible();
    await callMock(page, 'setReady', true);
    await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible({
      timeout: 8_000,
    });
  });
});

// FEAT-077 (D-213): on a short desktop window Playing stays clear of the shell's fade at the top, and its end
// scrolls into view with room below it. Playing has no player bar (FEAT-162). A page with a queue and one without.
// Verifies: NFR-APP-002
test('a short desktop window keeps Playing clear of the fade and its last speaker in view', async ({ page, driver }) => {
  test.skip(driver.kind !== 'mock', 'mock scenarios');
  const pages = [
    ['queue', '/playback/0193a5f2-7c1e-7000-8000-000000000505'],
    ['playback-several', '/playback/0193a5f2-7c1e-7000-8000-000000000504'],
  ] as const;
  for (const [scenario, path] of pages) {
    await page.setViewportSize({ width: 1280, height: 700 });
    await gotoMocked(page, `${path}?mockScenario=${scenario}`);
    await expect(page.locator('main').getByRole('list', { name: 'Speakers' })).toBeVisible();
    await expect(page.locator('section[aria-label="Now playing"][data-lit]')).toBeHidden();
    for (const height of [700, 640]) {
      await page.setViewportSize({ width: 1280, height });
      for (const end of [false, true]) {
        await settle(page);
        const box = await page.evaluate((toEnd) => {
          const main = document.querySelector('main')!;
          main.scrollTop = toEnd ? main.scrollHeight : 0;
          const style = getComputedStyle(main);
          const rem = parseFloat(getComputedStyle(document.documentElement).fontSize);
          const px = (value: string) => parseFloat(value) * (value.trim().endsWith('rem') ? rem : 1);
          const mainBox = main.getBoundingClientRect();
          const pane = main.querySelector('[data-player]')!.getBoundingClientRect();
          const cards = main.querySelectorAll('ul[aria-label] > li');
          return {
            scrolled: main.scrollTop > 0,
            fadeTop: mainBox.top + px(style.getPropertyValue('--motif-shell-fade-top')),
            paneTop: pane.top,
            paneBottom: pane.bottom,
            lastCard: cards[cards.length - 1]!.getBoundingClientRect().bottom,
            end: window.innerHeight,
          };
        }, end);
        const where = `${scenario} at ${height} px, ${end ? 'end' : 'top'}`;
        if (!box.scrolled) {
          expect(box.paneTop, `${where}: pane under the top fade`).toBeGreaterThanOrEqual(box.fadeTop);
        }
        if (end) {
          expect(box.paneBottom, `${where}: the end of the page`).toBeLessThanOrEqual(box.end);
          expect(box.lastCard, `${where}: last speaker below the window`).toBeLessThanOrEqual(box.end);
        }
      }
    }
  }
});

// Verifies: FR-PLAY-007, FR-APP-016, NFR-APP-002 (the phone's bar: the song, one play button and a Stop that is seen)
test('the phone player bar shows the song, a 48 px play button, Next and a raised 44 px Stop on one line', async ({ page, driver }) => {
  test.skip(driver.kind !== 'mock', 'mock scenarios');
  await page.setViewportSize({ width: 360, height: 800 });
  // Home has every playback as a card, so there the bar leaves its row of playbacks out.
  await gotoMocked(page, '/libraries?mockScenario=queue');
  await showInBar(page, 'Patio');
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: /^Home/ }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible();
  await expect(rowEntry(page, 'Kitchen')).toHaveCount(0);
  await settle(page);
  const bar = sessionBar(page, 'Patio');
  // Previous is on the page of the playback; below 360 px Next goes too.
  await expect(bar.getByRole('button')).toHaveCount(3);
  const song = bar.getByRole('link', { name: /Patio.*Stadium Lights.*Playing/ });
  const play = bar.getByRole('button', { name: 'Pause playback on Patio' });
  const next = bar.getByRole('button', { name: /^Play next song/ });
  const stop = bar.getByRole('button', { name: 'Stop playback on Patio' });
  const [songBox, playBox, nextBox, stopBox] = (await Promise.all([song, play, next, stop].map((part) => part.boundingBox()))).map((box) => box!);
  for (const [box, size] of [[playBox!, 48], [nextBox!, 44], [stopBox!, 44]] as const) {
    expect(box.width).toBeCloseTo(size, 0);
    expect(box.height).toBeCloseTo(size, 0);
    const offset = box.y + box.height / 2 - (songBox!.y + songBox!.height / 2);
    expect(Math.abs(offset), 'vertically centred beside the song').toBeLessThanOrEqual(2);
  }
  expect(songBox!.x + songBox!.width).toBeLessThanOrEqual(playBox!.x);
  expect(playBox!.x + playBox!.width).toBeLessThanOrEqual(nextBox!.x);
  expect(nextBox!.x + nextBox!.width).toBeLessThanOrEqual(stopBox!.x);
  await expect(stop, 'Stop has a surface of its own').not.toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
  await page.setViewportSize({ width: 340, height: 800 });
  await expect(next).toBeHidden();
});

// Verifies: FR-PLAY-010 (Stop is not pressed by accident: it stands with the play keys, away from the volume, D-266)
test('the player bar keeps Stop behind the play keys from 768 px, with and without transport', async ({ page, driver }) => {
  test.skip(driver.kind !== 'mock', 'mock scenarios');
  await page.setViewportSize({ width: 768, height: 800 });
  await gotoMocked(page, '/rooms?mockScenario=queue');
  // A phone that takes no control leaves the bar without transport.
  await callMock(page, 'setBluetoothPhone', SESSION_IDS.kitchen, { controls: [] });
  for (const [place, hasTransport] of [['Patio', true], ['Kitchen', false]] as const) {
    await showInBar(page, place);
    const bar = sessionBar(page, place);
    await expect(bar.getByRole('button', { name: /^(Pause|Resume) playback/ })).toHaveCount(hasTransport ? 1 : 0);
    // The order of the keys is that of the line, so focus moves as the eye does.
    await expect(bar.getByRole('button').last()).toHaveAccessibleName(`Stop playback on ${place}`);
    for (const width of [768, 1024, 1180, 1440]) {
      await page.setViewportSize({ width, height: 800 });
      await expect(async () => {
        const found = await bar.evaluate((element) => {
          const box = (selector: string) => element.querySelector(selector)?.getBoundingClientRect();
          const frame = element.getBoundingClientRect();
          const stop = box('button[aria-label^="Stop playback"]')!;
          const volume = box('[class*="_volume_"]')!;
          const keys = [...element.querySelectorAll('button')].map((key) => key.getBoundingClientRect());
          const before = keys.at(-2);
          const parts = [box('a')!, ...keys, volume, box('[class*="_progress_"]')].filter((part) => part !== undefined);
          return {
            apartFromKeys: before === undefined || stop.left - before.right >= 12,
            apartFromVolume: volume.left - stop.right >= 8,
            overlaps: parts.filter((one, index) =>
              parts.slice(index + 1).some((other) =>
                one.left < other.right - 1 && other.left < one.right - 1 && one.top < other.bottom - 1 && other.top < one.bottom - 1,
              ),
            ).length,
            outside: parts.filter((part) => part.left < frame.left - 1 || part.right > frame.right + 1).length,
            page: document.documentElement.scrollWidth - document.documentElement.clientWidth,
          };
        });
        expect(found).toEqual({ apartFromKeys: true, apartFromVolume: true, overlaps: 0, outside: 0, page: 0 });
      }, `${place} at ${width} px`).toPass({ timeout: LAYOUT_TIMEOUT_MS });
    }
    await page.setViewportSize({ width: 768, height: 800 });
  }
});

// Verifies: FR-PLAY-010 (Playing: Stop stands behind the keys, on a phone beside the song, never next to the volume, D-266)
test('Playing keeps Stop off the volume at every width', async ({ page, driver }) => {
  test.skip(driver.kind !== 'mock', 'mock scenarios');
  await page.setViewportSize({ width: 1280, height: 800 });
  for (const session of [SESSION_IDS.patio, SESSION_IDS.kitchen]) {
    await gotoMocked(page, `/playback/${session}?mockScenario=queue`);
    const main = page.getByRole('main');
    const stop = main.getByRole('button', { name: /^Stop playback/ });
    const volume = main.locator('[data-region="volume"]');
    for (const [width, height] of [[1280, 800], [768, 1024], [390, 844], [320, 640]] as const) {
      await page.setViewportSize({ width, height });
      await expect(async () => {
        const [stopBox, volumeBox] = await Promise.all([stop.boundingBox(), volume.boundingBox()]);
        expect(volumeBox!.y - (stopBox!.y + stopBox!.height)).toBeGreaterThanOrEqual(8);
        expect(stopBox!.x + stopBox!.width).toBeLessThanOrEqual(width);
        expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
      }, `${session} at ${width} px`).toPass({ timeout: LAYOUT_TIMEOUT_MS });
    }
    await page.setViewportSize({ width: 1280, height: 800 });
  }
});

// Verifies: FR-APP-016, NFR-APP-002 (QU-15: Shuffle and Repeat stand at the ends of the key row wherever there is room for them)
test('Shuffle and Repeat frame the keys of the bar from 768 px and leave it on a phone', async ({ page, driver }) => {
  test.skip(driver.kind !== 'mock', 'mock scenarios');
  await page.setViewportSize({ width: 768, height: 800 });
  await gotoMocked(page, '/rooms?mockScenario=queue');
  await showInBar(page, 'Patio');
  const bar = sessionBar(page, 'Patio');
  const shuffle = bar.getByRole('button', { name: /^Shuffle/ });
  const repeat = bar.getByRole('button', { name: /^Repeat/ });
  await shuffle.click();
  await expect(shuffle).toHaveAttribute('aria-pressed', 'true');
  await repeat.click();
  await expect(repeat).toHaveAccessibleName(/^Repeat all is on/);
  for (const width of [768, 1181, 1440]) {
    await page.setViewportSize({ width, height: 800 });
    await settle(page);
    const parts = [bar.getByRole('link').first(), ...(await bar.getByRole('button').all())];
    const boxes = (await Promise.all(parts.map((part) => part.boundingBox()))).map((box) => box!);
    expect(boxes).toHaveLength(7);
    boxes.slice(1).forEach((box, index) => {
      expect(box.width, `target at ${width} px`).toBeGreaterThanOrEqual(44);
      expect(box.x, `no overlap at ${width} px`).toBeGreaterThanOrEqual(boxes[index]!.x + boxes[index]!.width - 1);
    });
    const middle = (box: { x: number; width: number }) => box.x + box.width / 2;
    expect((middle(boxes[1]!) + middle(boxes[5]!)) / 2, `Play keeps the middle at ${width} px`).toBeCloseTo(middle(boxes[3]!), 0);
  }
  await page.setViewportSize({ width: 390, height: 800 });
  await expect(shuffle).toBeHidden();
  await expect(repeat).toBeHidden();
});

// Verifies: FR-APP-016, NFR-APP-002 (FEAT-116.1: a soft-disabled bar control shows no hover tint, an enabled one does)
test('a disabled playback bar control gets no hover tint', async ({ page, driver }) => {
  test.skip(driver.kind !== 'mock', 'mock scenarios');
  await page.setViewportSize({ width: 1280, height: 800 });
  await gotoMocked(page, '/rooms?mockScenario=queue-last-item');
  await showInBar(page, 'Patio');
  const bar = sessionBar(page, 'Patio');
  await settle(page);
  const background = (name: RegExp) =>
    bar.getByRole('button', { name }).evaluate((el) => getComputedStyle(el).backgroundColor);
  const next = bar.getByRole('button', { name: /^Play next song/ });
  await expect(next).toHaveAttribute('aria-disabled', 'true');
  await next.hover();
  expect(await background(/^Play next song/)).toBe('rgba(0, 0, 0, 0)');
  await bar.getByRole('button', { name: /^Previous song/ }).hover();
  await expect.poll(() => background(/^Previous song/)).not.toBe('rgba(0, 0, 0, 0)');
});

// Verifies: FR-APP-002, NFR-APP-002 (one way back per page: it opens the page it names, the room for somebody who came from it)
test('the back link opens the page it names, at every width', async ({ page, driver }) => {
  test.skip(driver.kind !== 'mock', 'mock scenarios');
  const main = page.locator('main');
  const back = (name: string) => main.getByRole('link', { name: `Back to ${name}` });
  // From 1280 px a speaker has its list beside it and no way back to it (SK-32, speakers.spec.ts).
  for (const width of [390, 1279]) {
    await page.setViewportSize({ width, height: 844 });
    await gotoMocked(page, `/speakers/${SPEAKER_IDS.kitchen}?mockScenario=rooms`);
    // A deep link has no way behind it: the parent.
    await expect(back('Speakers')).toBeVisible();
    await expect(main.getByRole('link').first()).toHaveAccessibleName('Back to Speakers');
    await back('Speakers').click();
    await expect(page).toHaveURL(/\/speakers$/);

    await gotoMocked(page, `/rooms/${ROOM_IDS.kitchen}?mockScenario=rooms`);
    await main.getByRole('link', { name: 'Kitchen', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/speakers/${SPEAKER_IDS.kitchen}$`));
    expect((await back('Kitchen').boundingBox())!.height).toBeGreaterThanOrEqual(44);
    await back('Kitchen').click();
    await expect(page).toHaveURL(new RegExp(`/rooms/${ROOM_IDS.kitchen}$`));
    await back('Home').click();
    await expect(page).toHaveURL(/\/rooms$/);
  }
});

// Verifies: NFR-APP-002 (A22, D-246: a short message stands above the player bar and covers no control, also without a bar)
test('a short message covers no control', async ({ page, driver }) => {
  test.skip(driver.kind !== 'mock', 'mock scenarios');
  for (const { width, height, scenario } of [
    { width: 390, height: 700, scenario: 'rooms-admin' },
    { width: 390, height: 700, scenario: 'rooms-admin-empty' },
    { width: 1280, height: 640, scenario: 'rooms-admin' },
    { width: 1280, height: 640, scenario: 'rooms-admin-empty' },
  ]) {
    const where = `${width} px, ${scenario}`;
    await page.setViewportSize({ width, height });
    await gotoMocked(page, `/rooms?mockScenario=${scenario}`);
    // From Home, so the player bar of the scenario stays or stays away.
    await page.getByRole('button', { name: 'Create', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Room', exact: true }).click();
    const dialog = openDialog(page, 'Create room');
    await fieldByLabel(dialog, 'Name').fill('Office');
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog).toBeHidden();
    const message = page.locator('[data-messages] > * > *').filter({ hasText: 'Room Office created.' });
    await expect(message).toBeVisible();
    await message.hover(); // It stays while the pointer is on it.
    await settle(page);
    const covered = await message.evaluate((toast) => {
      const from = toast.getBoundingClientRect();
      const meets = (box: DOMRect) =>
        box.width > 0 && box.left < from.right - 1 && box.right > from.left + 1 && box.top < from.bottom - 1 && box.bottom > from.top + 1;
      const name = (element: Element) => element.getAttribute('aria-label') ?? element.textContent ?? '';
      const controls = 'a[href], button, input, [tabindex="0"]';
      const bars = [...document.querySelectorAll(controls)].filter((element) => !element.closest('main') && !toast.contains(element));
      const page = [...document.querySelectorAll(`main :is(${controls})`)].filter((element) => {
        element.scrollIntoView({ block: 'nearest' });
        return meets(element.getBoundingClientRect());
      });
      return [...bars.filter((element) => meets(element.getBoundingClientRect())), ...page].map(name);
    });
    expect(covered, where).toEqual([]);
    const box = (await message.boundingBox())!;
    expect(box.x, where).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width, where).toBeLessThanOrEqual(width);
    expect(box.y + box.height, where).toBeLessThanOrEqual(height);
  }
});

// Verifies: NFR-APP-002 (A22: messages on top of each other share one width, so glyphs and X buttons line up)
test('messages on top of each other line up', async ({ page, driver }) => {
  test.skip(driver.kind !== 'mock', 'mock scenarios');
  for (const { width, height } of [
    { width: 430, height: 800 },
    { width: 1280, height: 800 },
  ]) {
    await page.setViewportSize({ width, height });
    await gotoMocked(page, `/speakers/${SPEAKER_IDS.kitchen}?mockScenario=speakers-manage`);
    const outputs = page.getByRole('radiogroup', { name: 'Output' });
    const messages = page.locator('[data-messages] > * > *');
    for (const label of ['HDMI', 'Analog (headphone jack)']) {
      await outputs.getByText(label, { exact: true }).click();
      const message = messages.filter({ hasText: `set to ${label}.` });
      await expect(message).toBeVisible();
      await message.dispatchEvent('mouseover'); // Held open, as under a pointer.
    }
    await settle(page);
    await expect(messages).toHaveCount(2);
    const [first, second] = await messages.evaluateAll((all) =>
      all.map((message) => {
        const { left, right } = message.getBoundingClientRect();
        return { left, right };
      }),
    );
    expect(second, `${width} px`).toEqual(first);
    expect(first!.left, `${width} px`).toBeGreaterThanOrEqual(0);
    expect(first!.right, `${width} px`).toBeLessThanOrEqual(width);
  }
});

// Verifies: FR-OPS-015 (after an update an open tab still opens a page it had not loaded yet)
test('opens a page whose file went away with an update by loading the address anew', async ({
  context,
  driver,
  page,
}) => {
  // The update: the file of the page is gone and the server's page names another build, for a tab that is still open.
  let pageLoads = 0;
  page.on('request', (request) => {
    if (request.isNavigationRequest()) pageLoads += 1;
  });
  await context.route(/\/assets\/profile-[^/]+\.js$/, (route) => (pageLoads > 1 ? route.continue() : route.fulfill({ status: 404 })));
  await context.route((url) => url.pathname === '/', async (route) => {
    const answer = await route.fetch();
    await route.fulfill({ response: answer, body: (await answer.text()).replaceAll('/assets/index-', '/assets/index-next-') });
  });
  await gotoSignedIn(page, driver, await driver.createUser(), '/rooms');
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible();
  expect(pageLoads).toBe(1);

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Profile' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Profile' })).toBeVisible();
  await expect(page).toHaveURL(/\/profile/);
  expect(pageLoads).toBe(2);
});
