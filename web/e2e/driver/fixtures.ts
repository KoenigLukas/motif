import { test as base, type BrowserContext, type Page } from '@playwright/test';
import { isIntegratedProjectName, isMockUrl } from './guard';
import { MockDriver } from './mock';
import { StackDriver } from './stack';
import type { Driver } from './types';

interface Fixtures {
  driver: Driver;
  /** Auto fixture: fails an integrated test that uses a mock-only control. */
  mockControlGuard: undefined;
}

export const test = base.extend<Fixtures>({
  // eslint-disable-next-line no-empty-pattern -- Playwright requires the destructuring pattern.
  driver: async ({}, use, testInfo) => {
    if (isIntegratedProjectName(testInfo.project.name)) {
      const driver = new StackDriver();
      await use(driver);
      await driver.dispose();
    } else {
      await use(new MockDriver());
    }
  },
  mockControlGuard: [
    async ({ page, browser }, use, testInfo) => {
      if (!isIntegratedProjectName(testInfo.project.name)) {
        await use(undefined);
        return;
      }
      const violations: string[] = [];
      const watchPage = (watched: Page): void => {
        watched.on('framenavigated', (frame) => {
          if (isMockUrl(frame.url())) {
            violations.push(`navigated to ${frame.url()}`);
          }
        });
      };
      // Context level, so every page of the context is covered, including the pages of contexts a
      // test opens itself with browser.newContext.
      const watchContext = (context: BrowserContext): void => {
        context.on('request', (request) => {
          if (isMockUrl(request.url())) {
            violations.push(`requested ${request.url()}`);
          }
        });
        context.on('page', watchPage);
        context.pages().forEach(watchPage);
      };
      watchContext(page.context());
      const newContext = browser.newContext.bind(browser);
      browser.newContext = async (...args: Parameters<typeof newContext>) => {
        const context = await newContext(...args);
        watchContext(context);
        return context;
      };
      const clock = page.clock as unknown as Record<string, unknown>;
      for (const method of ['install', 'setFixedTime', 'setSystemTime', 'fastForward', 'runFor']) {
        clock[method] = () => {
          throw new Error(`page.clock.${method} is mock-only and not allowed in the integrated project.`);
        };
      }
      await use(undefined);
      browser.newContext = newContext;
      if (violations.length > 0) {
        throw new Error(`Mock-only URL in the integrated project: ${violations.join('; ')}`);
      }
    },
    { auto: true },
  ],
});

export { expect } from '@playwright/test';
