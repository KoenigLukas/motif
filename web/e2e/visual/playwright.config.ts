import { fileURLToPath } from 'node:url';
import { defineConfig } from '@playwright/test';
import base from '../../playwright.config';
import { visualOutput } from './screens';

const directory = fileURLToPath(new URL('.', import.meta.url));
const webDirectory = fileURLToPath(new URL('../../', import.meta.url));
const webServers = [base.webServer ?? []].flat();

export default defineConfig({
  ...base,
  testDir: directory,
  testMatch: '*.visual.ts',
  reporter: 'list',
  fullyParallel: false,
  workers: 1,
  timeout: 150_000,
  use: { ...base.use, locale: 'en-US', deviceScaleFactor: 1, actionTimeout: 15_000 },
  webServer: webServers.map((server) => ({ ...server, cwd: webDirectory })),
  projects: [
    ...(base.projects ?? [])
      .filter(({ name }) => name === 'chromium' || name === 'integrated')
      .map((project) => ({
        ...project,
        testMatch: 'app.visual.ts',
        grep: undefined,
        grepInvert: undefined,
        dependencies: [],
        outputDir: `${visualOutput}/results/${project.name}`,
        use: { ...project.use, viewport: undefined, trace: 'retain-on-failure' as const },
      })),
  ],
});
