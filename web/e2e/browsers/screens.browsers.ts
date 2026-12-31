import { fileURLToPath } from 'node:url';
import type { Locator, Page, TestInfo } from '@playwright/test';
import { gotoSignedOut } from '../appNav';
import { expect, test } from '../driver/fixtures';
import type { Driver } from '../driver/types';
import { expectNoHorizontalOverflow, gotoMocked, openMintedLink, submitSignIn } from '../helpers';
import { callMock } from '../live';
import { masterSlider } from '../playbackHelpers';
import { ATTIC_SPEAKER_IDS, GROUP_IDS, ROOM_IDS } from '../roomHelpers';
import { SPEAKER_IDS } from '../speakerHelpers';

// Screens and journeys in WebKit and Firefox (ADR 0128), on the mock only. See ../README.md.

const pictures = fileURLToPath(new URL('../../../.gate/feat-163-browsers/', import.meta.url));

const PHONE = { width: 390, height: 844 };
const DESKTOP = { width: 1280, height: 800 };

/** The user, administrator and playback IDs of the mock (src/mock/scenarios.ts: MOCK_IDS). */
const BERT = '0193a5f2-7c1e-7000-8000-000000000003';
const KITCHEN_SESSION = '0193a5f2-7c1e-7000-8000-000000000501';
const MUSIC_LIBRARY = '0193a5f2-7c1e-7000-8000-000000000601';
const DEFAULT_USER_GROUP = '0193a5f2-7c1e-7000-8000-000000000101';

interface ScreenCase {
  readonly name: string;
  readonly open: (page: Page) => Promise<unknown>;
  /** The page's heading; the level-1 heading when omitted. */
  readonly heading?: (page: Page) => Locator;
  readonly action: (page: Page) => Locator;
  /** Also checked in light. */
  readonly light?: boolean;
}

const at = (path: string, scenario: string) => (page: Page) => gotoMocked(page, `${path}?mockScenario=${scenario}`);
const button = (name: string | RegExp) => (page: Page) => page.getByRole('button', { name, exact: typeof name === 'string' }).first();
const link = (name: string | RegExp) => (page: Page) => page.getByRole('main').getByRole('link', { name, exact: typeof name === 'string' }).first();

/** The player's h1 is for screen readers only: the song is the heading one sees. */
const song = (title: string) => (page: Page) => page.getByRole('main').getByText(title, { exact: true }).filter({ visible: true }).first();

const SCREENS: readonly ScreenCase[] = [
  { name: 'sign-in', open: at('/signin', 'signed-out'), action: button('Sign in'), light: true },
  { name: 'sign-up', open: (page) => openMintedLink(page, '/signup'), action: button('Create account') },
  { name: 'recover', open: at('/recover', 'signed-out'), action: button(/password/i) },
  { name: 'recover-link', open: (page) => openMintedLink(page, '/recover/link'), action: button(/password/i) },
  { name: 'server-not-ready', open: at('/', 'not-ready'), action: button('Try now') },
  { name: 'home', open: at('/rooms', 'queue-covers'), action: button(/^(Pause|Resume|Play here:?) /), light: true },
  { name: 'room', open: at(`/rooms/${ROOM_IDS.attic}`, 'rooms-manage'), action: button(/^Play here/) },
  { name: 'play-sheet', open: at(`/rooms/${ROOM_IDS.patio}/play`, 'rooms-manage'), heading: (page) => page.getByRole('dialog').getByRole('heading').first(), action: (page) => page.getByRole('dialog').getByRole('button', { name: /^Start playback/ }) },
  { name: 'house-room', open: (page) => gotoMocked(page, `/house?room=${ROOM_IDS.attic}&mockScenario=room-plan`), action: button('Move speakers') },
  { name: 'speaker-group', open: at(`/speaker-groups/${GROUP_IDS.party}`, 'speaker-groups-admin'), action: button(/^Add/) },
  { name: 'speakers', open: at('/speakers', 'speakers-admin'), action: button(/^Play on /), light: true },
  { name: 'speaker', open: at(`/speakers/${SPEAKER_IDS.kitchen}`, 'speakers-admin'), action: button('Check') },
  { name: 'speaker-play-sheet', open: at(`/speakers/${SPEAKER_IDS.kitchen}/play`, 'speakers-admin'), heading: (page) => page.getByRole('dialog').getByRole('heading').first(), action: (page) => page.getByRole('dialog').getByRole('button', { name: /^Start playback/ }) },
  { name: 'speaker-logs', open: at(`/speakers/${SPEAKER_IDS.kitchen}/logs`, 'speakers-admin'), action: button('Refresh') },
  { name: 'libraries', open: at('/libraries', 'libraries'), action: link(/./) },
  { name: 'library-files', open: at(`/libraries/${MUSIC_LIBRARY}`, 'libraries'), action: button(/^(Open|Play) /) },
  { name: 'playing', open: at(`/playback/${KITCHEN_SESSION}`, 'playback-cover'), heading: song('Glass Harbour'), action: button(/^(Pause|Stop|Resume)( |$)/), light: true },
  { name: 'playing-files', open: at('/playback', 'queue-covers'), heading: song('Morning Light'), action: button(/^(Pause|Stop|Resume)( |$)/) },
  { name: 'profile', open: at('/profile', 'profile-rights'), action: button(/password/i) },
  { name: 'sessions', open: at('/profile/sessions', 'many-sessions'), action: button(/^Sign out on /) },
  { name: 'admin', open: at('/admin', 'admin'), action: link(/Users/) },
  { name: 'admin-users', open: at('/admin/users', 'admin-user-rights'), action: link(/^Bert/) },
  { name: 'admin-user', open: at(`/admin/users/${BERT}`, 'admin-user-rights'), action: button(/^Delete /) },
  { name: 'admin-invitations', open: at('/admin/invitations', 'invitations'), action: button(/invit/i) },
  { name: 'admin-pending', open: at('/admin/pending-speakers', 'pending-several'), action: button(/^Add /) },
  { name: 'admin-adopt-sheet', open: async (page) => { await at('/admin/pending-speakers', 'pending-several')(page); await page.getByRole('button', { name: /^Add / }).first().click(); }, heading: (page) => page.getByRole('dialog').getByRole('heading').first(), action: (page) => page.getByRole('dialog').getByText('Both keys match', { exact: true }) },
  { name: 'admin-user-groups', open: at('/admin/user-groups', 'user-groups-admin'), action: button(/(create|new)/i) },
  { name: 'admin-user-group', open: at(`/admin/user-groups/${DEFAULT_USER_GROUP}`, 'user-groups-admin'), action: button(/./) },
  { name: 'admin-libraries', open: at('/admin/libraries', 'libraries'), action: button(/(add|create|new)/i) },
  { name: 'not-found', open: at('/nowhere', 'user'), action: link(/./) },
];

/**
 * A real click of the engine's mouse in the middle of the element. Listeners above the app swallow
 * the events, so the click changes nothing; they say what the engine hit.
 */
async function expectEngineClick(page: Page, target: Locator, label: string): Promise<void> {
  await expect(target, label).toBeVisible();
  await target.scrollIntoViewIfNeeded();
  const box = await target.boundingBox();
  expect(box, `${label} has a box`).not.toBeNull();
  await target.evaluate((element) => {
    const hits: boolean[] = [];
    const types = ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click'];
    const swallow = (event: Event) => {
      if (event.type === 'click') hits.push(element.contains(event.target as Node));
      event.preventDefault();
      event.stopImmediatePropagation();
    };
    types.forEach((type) => window.addEventListener(type, swallow, true));
    Object.assign(window, {
      __endClickProbe: () => {
        types.forEach((type) => window.removeEventListener(type, swallow, true));
        return hits;
      },
    });
  });
  await page.mouse.click(box!.x + box!.width / 2, box!.y + box!.height / 2);
  const hits = await page.evaluate(() => (window as unknown as { __endClickProbe: () => boolean[] }).__endClickProbe());
  expect(hits, `${label} is what a click in its middle hits`).toEqual([true]);
}

/** The materials of styles/glass.css a surface is painted from: a failed colour leaves nothing. */
const MATERIALS = [
  'wall', 'field', 'sheet', 'pane', 'pane-lit', 'pane-low', 'bar', 'float', 'dense', 'fill', 'fill-2', 'well',
  'gem', 'lamp', 'deep', 'base',
];

/** The materials and the floating surfaces on screen are painted; the floating ones also blur. */
async function expectGlass(page: Page, width: number): Promise<void> {
  const unpainted = await page.evaluate((names) => {
    const probe = document.body.appendChild(document.createElement('i'));
    const missing = names.filter((name) => {
      probe.style.background = `var(--motif-${name})`;
      const style = getComputedStyle(probe);
      return style.backgroundImage === 'none' && ['transparent', 'rgba(0, 0, 0, 0)'].includes(style.backgroundColor);
    });
    probe.remove();
    return missing;
  }, MATERIALS);
  expect(unpainted, 'materials that paint nothing').toEqual([]);

  // The navigation is a frosted row on a phone; the side column of the desktop is checked by eye.
  const floating: Locator[] = [page.getByRole('region', { name: 'Now playing' }), page.getByRole('dialog')];
  if (width === PHONE.width) floating.push(page.getByRole('navigation', { name: 'Main' }));
  for (const surface of floating) {
    for (const element of await surface.all()) {
      if (!(await element.isVisible())) continue;
      const found = await element.evaluate((start) => {
        const near = [start, ...start.querySelectorAll('*')];
        for (let parent = start.parentElement; parent; parent = parent.parentElement) near.push(parent);
        return near.some((node) => {
          const style = getComputedStyle(node);
          const filter = style.backdropFilter || style.getPropertyValue('-webkit-backdrop-filter');
          const painted = style.backgroundImage !== 'none' || !['transparent', 'rgba(0, 0, 0, 0)'].includes(style.backgroundColor);
          return /blur\(/.test(filter) && painted;
        });
      });
      expect(found, `a painted, blurring surface at ${await element.evaluate((node) => node.outerHTML.slice(0, 120))}`).toBe(true);
    }
  }
}

/** Waits until fonts and pictures are there and the entry animations are over. */
async function painted(page: Page): Promise<void> {
  await expect(page.getByText('Loading', { exact: false })).toHaveCount(0);
  await page.evaluate(async () => {
    await document.fonts.ready;
    // A lazy picture outside the view never decodes.
    await Promise.all(Array.from(document.images).filter((image) => image.complete).map((image) => image.decode().catch(() => undefined)));
  });
  // The light of a cover fades for 1.1 s (styles/glass.css).
  await page.waitForTimeout(1_300);
}

/**
 * The mock's intended refusals, which WebKit logs: a signed-out browser, a server that is not ready,
 * and the library list of a user without a library (the shell asks to decide on its entry).
 */
const EXPECTED_ANSWERS =
  /status of (401 |503 |403 .*\/api\/v1\/libraries\))/;

/**
 * Faults of an engine that are known and listed in the pull request: only the matching message is
 * set aside, and every run prints it again. Everything else still fails.
 */
const KNOWN_FAULTS: ReadonlyArray<{ engine: string; test: string; message: RegExp; reason: string }> = [
];

/**
 * Firefox logs one of these for each request the app cancels while the mock's service worker holds
 * it. There is no such worker outside the mock.
 */
const CANCELLED_IN_WORKER = /A ServiceWorker intercepted the request and encountered an unexpected error/;

/** The console errors and uncaught errors of the page, read when the test ends. */
function recordErrors(page: Page): () => string[] {
  const errors: string[] = [];
  let cancelled = 0;
  page.on('requestfailed', (request) => {
    if (request.failure()?.errorText === 'NS_BINDING_ABORTED') cancelled += 1;
  });
  page.on('console', (message) => {
    const text = `${message.text()} (${message.location().url})`;
    if (message.type() === 'error' && !EXPECTED_ANSWERS.test(text)) errors.push(text);
  });
  page.on('pageerror', (error) => errors.push(`uncaught: ${error.message}`));
  // As many of Firefox's messages are set aside as there were cancelled requests, never more.
  return () => {
    let spare = cancelled;
    return errors.filter((error) => !(CANCELLED_IN_WORKER.test(error) && spare-- > 0));
  };
}

function expectNoErrors(errors: readonly string[], info: TestInfo): void {
  const unknown = errors.filter((error) => {
    const known = KNOWN_FAULTS.find(
      (fault) => fault.engine === info.project.name && fault.test === info.title && fault.message.test(error),
    );
    if (known) console.log(`KNOWN FAULT ${info.project.name}, ${info.title}: ${known.reason}`);
    return !known;
  });
  expect(unknown, `console errors:\n${unknown.join('\n')}`).toEqual([]);
}

test.describe('screens', () => {
  for (const screen of SCREENS) {
    // Verifies: FR-APP-001
    test(`screen ${screen.name}`, async ({ page }, info) => {
      const errors = recordErrors(page);
      await screen.open(page);
      await expect(page.locator('html')).toHaveClass(/motif-supported/);
      await expect(page.locator('#unsupported-browser')).toBeHidden();
      for (const size of [PHONE, DESKTOP]) {
        await page.setViewportSize(size);
        for (const scheme of screen.light ? (['dark', 'light'] as const) : (['dark'] as const)) {
          await page.emulateMedia({ colorScheme: scheme });
          const label = `${screen.name} ${size.width} ${scheme}`;
          const heading = screen.heading?.(page) ?? page.getByRole('heading', { level: 1 });
          await expect(heading, label).toBeVisible();
          // The click probe of the round before has scrolled and left the mouse on a control.
          await page.mouse.move(0, 0);
          await page.evaluate(() => document.querySelectorAll('*').forEach((element) => element.scrollTo(0, 0)));
          await painted(page);
          await page.screenshot({
            path: `${pictures}${info.project.name}/${screen.name}-${size.width}-${scheme}.png`,
            animations: 'disabled',
          });
          await expectNoHorizontalOverflow(page, label);
          await expectGlass(page, size.width);
          await expectEngineClick(page, heading, `heading of ${label}`);
          await expectEngineClick(page, screen.action(page), `main action of ${label}`);
        }
      }
      expectNoErrors(errors(), info);
    });
  }
});

async function signIn(page: Page, driver: Driver): Promise<void> {
  const user = await driver.createUser();
  await gotoSignedOut(page, driver, '/signin');
  await submitSignIn(page, user.username, user.password);
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible();
}

async function playAndChangeVolume(page: Page): Promise<void> {
  await at('/rooms', 'rooms-manage')(page);
  await page.getByRole('button', { name: 'Play here: Patio', exact: true }).click();
  const sheet = page.getByRole('dialog', { name: 'Play on Patio' });
  await sheet.locator('label').filter({ hasText: 'Bluetooth' }).first().click();
  await sheet.getByRole('button', { name: 'Start playback' }).click();
  await expect(page).toHaveURL(/\/playback\/[0-9a-f-]{36}$/);
  // The address changes before the page: until Playing is drawn, `main` still holds the room's own volume slider.
  await expect(page.getByRole('heading', { level: 1, name: 'Playback on Patio' })).toBeAttached();
  const slider = masterSlider(page.getByRole('main'));
  const before = await slider.inputValue();
  await slider.focus();
  await page.keyboard.press(before === '100' ? 'ArrowLeft' : 'ArrowRight');
  // A playback that still waits for the phone may take the new level back at once: the change is shown by the
  // request the key made, which the mock logs, not by the value the slider ends on.
  await expect
    .poll(async () => (await callMock<{ operationId: string }[]>(page, 'getRequestLog')).filter((entry) => entry.operationId === 'setMasterVolume').length)
    .toBeGreaterThan(0);
}

/** A speaker moved in its room by numbers: the way that also works where the house is not drawn. */
async function moveSpeakerInHouse(page: Page): Promise<void> {
  await gotoMocked(page, `/house?room=${ROOM_IDS.attic}&mockScenario=room-plan`);
  await page.getByRole('button', { name: 'Move speakers' }).click();
  await page.getByRole('list', { name: 'Speakers to move in Attic' }).getByRole('button', { name: 'Attic lamp' }).click();
  await page.getByRole('button', { name: 'Exact position' }).click();
  const dialog = page.getByRole('alertdialog', { name: 'Position of Attic lamp' });
  await dialog.getByRole('textbox', { name: 'From the left, in metres' }).fill('1,5');
  await dialog.getByRole('textbox', { name: 'From the front, in metres' }).fill('1');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Attic lamp: 1.5 m from the left, 1 m from the front.', { exact: true }).first()).toBeAttached();
  const log = await callMock<{ operationId: string }[]>(page, 'getRequestLog');
  expect(log.filter((entry) => entry.operationId === 'setRoomSpeakerPosition')).toHaveLength(1);
}

/** A speaker dragged in the picture: the engine's own pointer events, and the picture it has to draw for them. */
async function dragSpeakerInHouse(page: Page): Promise<void> {
  await gotoMocked(page, `/house?room=${ROOM_IDS.attic}&mockScenario=room-plan`);
  await page.getByRole('button', { name: 'Move speakers' }).click();
  // Headless Firefox has no WebGL2: there is no picture to drag in. WebKit has one, and must draw it.
  const isFirefox = page.context().browser()?.browserType().name() === 'firefox';
  const noPicture = page.getByText('The house cannot be drawn on this device.', { exact: false });
  await expect(noPicture.or(page.locator('[data-house-picture] canvas')).first()).toBeAttached();
  test.skip(isFirefox && (await noPicture.isVisible()), 'no WebGL2 in this Firefox');
  const grip = page.locator(`[data-house-picture] [data-speaker-grip="${ATTIC_SPEAKER_IDS.lamp}"]`);
  // The camera flies to the room first.
  let last = '';
  let from = { x: 0, y: 0 };
  await expect
    .poll(async () => {
      const box = await grip.boundingBox();
      const now = JSON.stringify(box);
      const isStill = box !== null && now === last;
      last = now;
      if (box) from = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
      return isStill;
    }, { intervals: [200] })
    .toBe(true);
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x + 50, from.y - 30, { steps: 6 });
  await page.mouse.up();
  await expect
    .poll(async () => (await callMock<{ operationId: string }[]>(page, 'getRequestLog')).filter((entry) => entry.operationId === 'setRoomSpeakerPosition').length)
    .toBe(1);
}

test.describe('journeys', () => {
  for (const [name, journey] of [
    ['sign in', signIn],
    ['play and change a volume', playAndChangeVolume],
    ['move a speaker in the house', moveSpeakerInHouse],
    ['drag a speaker in the house', dragSpeakerInHouse],
  ] as const) {
    // Verifies: FR-APP-001
    test(`journey: ${name}`, async ({ page, driver }, info) => {
      const errors = recordErrors(page);
      await journey(page, driver);
      expectNoErrors(errors(), info);
    });
  }
});
