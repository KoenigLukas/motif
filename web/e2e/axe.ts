import AxeBuilder from '@axe-core/playwright';
import { expect, type Locator, type Page } from '@playwright/test';
import { expectNoHorizontalOverflow } from './helpers';

const WCAG_22_AA_TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

/**
 * Waits until the page has settled, so axe measures final colours. A screen that has just loaded
 * still runs entrance animations and the fade of its light (glass.css), and a scheme switch
 * repaints in a later frame. So: the emulated
 * scheme is the one in effect (no `data-theme` on <html> overrides it), every finite animation
 * and transition on the document timeline has finished (infinite ones such as spinners and
 * scroll-driven ones are ignored), then two frames pass.
 */
export async function settle(page: Page, colorScheme?: 'light' | 'dark'): Promise<void> {
  if (colorScheme) {
    await page.waitForFunction((scheme) => {
      const chosen = document.documentElement.getAttribute('data-theme');
      return (chosen ?? (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')) === scheme;
    }, colorScheme);
  }
  const running = () =>
    page.evaluate(() =>
      document
        .getAnimations()
        // Scroll-driven animations (animation-timeline: scroll(), the list fades) run as long as the
        // page lives and change with scrolling, not time; only animations on the document timeline count.
        .filter((animation) => animation.playState === 'running' && animation.timeline === document.timeline &&
          animation.effect?.getComputedTiming().endTime !== Infinity)
        .map((animation) => {
          const target = (animation.effect as KeyframeEffect | null)?.target;
          const name = 'animationName' in animation ? String(animation.animationName)
            : 'transitionProperty' in animation ? `transition ${String(animation.transitionProperty)}` : animation.id;
          const timing = animation.effect?.getComputedTiming();
          return `${name} on ${target?.tagName ?? '?'}.${target?.className ?? ''} (${String(timing?.duration)} ms, ${String(timing?.iterations)}x)`;
        }),
    );
  await expect.poll(running, { message: 'finite animations still running before the axe scan', timeout: 15_000 }).toEqual([]);
  await page.evaluate(
    () => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))),
  );
}

/**
 * Runs an automated WCAG 2.2 AA axe-core scan against the settled page state
 * with zero disabled rules (ADR 0033).
 */
export async function expectNoAxeViolations(page: Page, contextLabel: string, colorScheme?: 'light' | 'dark'): Promise<void> {
  await settle(page, colorScheme);
  const results = await new AxeBuilder({ page }).withTags(WCAG_22_AA_TAGS).analyze();

  const summary = results.violations.map((violation) => ({
    id: violation.id,
    impact: violation.impact,
    description: violation.description,
    nodes: violation.nodes.map((node) => ({
      target: node.target,
      failureSummary: node.failureSummary,
    })),
  }));

  expect(summary, `WCAG 2.2 AA axe violations for ${contextLabel}`).toEqual([]);
}

/** Both schemes at the phone and the desktop width (A19, A23). */
const AXE_VARIANTS = [
  ['light', 1280],
  ['dark', 360],
  ['light', 360],
  ['dark', 1280],
] as const;

/** R1, A22: 640x360 is the CSS viewport at 200% zoom from 1280x720. */
const OVERFLOW_VIEWPORTS = [[360, 800], [768, 800], [1280, 800], [1920, 1080], [640, 360]] as const;

/** Rendered hit areas at the current width. Returns one line per control below 24x24 px (WCAG 2.2 AA 2.5.8; the 44 px goal is checked in design review, ADR 0052). */
async function smallTargets(page: Page): Promise<string[]> {
  return page
    .locator(
      'button:visible, a:visible, input:visible, select:visible, summary:visible, [role="radio"]:visible, [role="switch"]:visible',
    )
    .evaluateAll((elements) =>
      elements.flatMap((element) => {
        // A control React replaced after the query (a re-render after a viewport change) is no target.
        if (!element.isConnected) {
          return [];
        }
        // The skip link shows on keyboard focus only.
        if (element.textContent?.trim() === 'Skip to main content') {
          return [];
        }
        // React Aria's hidden native <select> (inside an aria-hidden, clipped wrapper) is no target.
        if (element.closest('[aria-hidden="true"]')) {
          return [];
        }
        // Inline text links (the "inline" link variant) are exempt under A18.
        if (element instanceof HTMLAnchorElement && /(^|[\s_])inline([\s_]|$)/.test(element.className)) {
          return [];
        }
        // Radio and checkbox inputs are covered by the label that wraps them.
        const labelled =
          element instanceof HTMLInputElement &&
          (element.type === 'radio' || element.type === 'checkbox') &&
          element.labels?.[0]
            ? element.labels[0]
            : element;
        // A slider's hit area is its whole track (A18), not React Aria's native range input inside it.
        const target =
          element instanceof HTMLInputElement && element.type === 'range'
            ? (element.closest('[data-rac][class*="track"]') ?? labelled)
            : labelled;
        const { width, height } = target.getBoundingClientRect();
        if (width >= 24 && height >= 24) {
          return [];
        }
        const name =
          element.getAttribute('aria-label') || element.textContent?.trim() || element.id || element.tagName;
        return [`${name}: ${Math.round(width)}x${Math.round(height)}`];
      }),
    );
}

/**
 * The merged accessibility and layout pass of one screen (NFR-APP-002, A18, A19, A22, A23, R1):
 * axe in both schemes at 360 and 1280 px, no horizontal overflow at every viewport, and 24x24 px
 * targets at 360 px. `marker` asserts the screen is still in its state after every variant.
 */
export async function expectScreenPasses(
  page: Page,
  label: string,
  marker: () => Promise<void> = async () => {},
): Promise<void> {
  for (const [colorScheme, width] of AXE_VARIANTS) {
    await page.emulateMedia({ colorScheme });
    await page.setViewportSize({ width, height: 800 });
    await expectNoAxeViolations(page, `${label}, ${colorScheme}, ${width}px`, colorScheme);
    await marker();
  }
  await page.emulateMedia({ colorScheme: 'light' });
  for (const [width, height] of OVERFLOW_VIEWPORTS) {
    await page.setViewportSize({ width, height });
    await expectNoHorizontalOverflow(page, `${label}, ${width}x${height}`);
    await marker();
  }
  await page.setViewportSize({ width: 360, height: 800 });
  // Polled: for a moment after the resize the side navigation still stands in the phone's row, until the
  // media-query listeners have re-rendered it. A target that stays small fails.
  await expect.poll(() => smallTargets(page), { message: `targets below 24x24 px on ${label}` }).toEqual([]);
  await marker();
}

/**
 * The control answers a tap anywhere in a `size` px square around its centre: the design's 44 px
 * touch target (A18), which `expectScreenPasses` does not check. A control may reach it with a
 * pseudo-element hit area instead of its drawn size, so this asks the page what is under each edge.
 */
export async function expectHitArea(control: Locator, label: string, size = 44): Promise<void> {
  const missed = await control.evaluate((element, reach) => {
    const box = element.getBoundingClientRect();
    const x = box.left + box.width / 2;
    const y = box.top + box.height / 2;
    const points = [
      [x - reach, y],
      [x + reach, y],
      [x, y - reach],
      [x, y + reach],
    ];
    return points
      .filter(([px = 0, py = 0]) => {
        const hit = document.elementFromPoint(px, py);
        return !hit || !element.contains(hit);
      })
      .map(([px = 0, py = 0]) => `${Math.round(px - x)},${Math.round(py - y)}`);
  }, size / 2 - 1);
  expect(missed, `points off the ${size} px hit area of ${label}`).toEqual([]);
}
