import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { Locator, Page, TestInfo } from '@playwright/test';

export const visualOutput = fileURLToPath(new URL('../../../.gate/feat-058-visual', import.meta.url));
export const sizes = [
  { width: 390, height: 700, phone: true },
  { width: 900, height: 800, phone: false },
  { width: 1440, height: 900, phone: false },
] as const;
export const schemes = ['light', 'dark'] as const;

export async function capture(page: Page, state: string, info: TestInfo): Promise<void> {
  const { width, height } = page.viewportSize()!;
  const scheme = await page.evaluate(() => matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light');
  await page.evaluate(async () => {
    await document.fonts.ready;
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  });
  await page.screenshot({
    path: join(visualOutput, info.project.name, `${width}x${height}-${scheme}`, `${state}.png`),
    animations: 'disabled',
    scale: 'css',
  });
}

export async function viewportHit(locator: Locator): Promise<boolean> {
  return locator.evaluate((element) => {
    const box = element.getBoundingClientRect();
    const x = box.left + box.width / 2;
    return [box.top + 2, box.top + box.height / 2, box.bottom - 2].every((y) =>
      element.contains(document.elementFromPoint(x, y)));
  });
}

export async function touchScroller(page: Page) {
  const main = page.getByRole('main');
  const client = await page.context().newCDPSession(page);
  return {
    position: () => main.evaluate((element) => ({
      main: Math.round(element.scrollTop),
      page: Math.round(window.scrollY),
    })),
    scroll: async (distance: number) => {
      const box = (await main.boundingBox())!;
      const top = Math.max(box.y, 0);
      const bottom = Math.min(box.y + box.height, page.viewportSize()!.height);
      const x = Math.round(box.x + box.width * 0.5);
      const y = Math.round(top + (bottom - top) * 0.65);
      const travel = Math.min(distance, y - top - 4);
      await client.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y }] });
      for (let step = 1; step <= 6; step += 1) {
        await client.send('Input.dispatchTouchEvent', {
          type: 'touchMove', touchPoints: [{ x, y: Math.round(y - travel * step / 6) }],
        });
      }
      // Let the browser consume the last movement before releasing the finger.
      await page.evaluate(async () => {
        for (let frame = 0; frame < 5; frame += 1) await new Promise(requestAnimationFrame);
      });
      await client.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
    },
    dispose: () => client.detach(),
  };
}
