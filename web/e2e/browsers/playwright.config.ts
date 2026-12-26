import { fileURLToPath } from 'node:url';
import { defineConfig, devices } from '@playwright/test';

// Every screen once in WebKit and Firefox (ADR 0128). Its specs are named `*.browsers.ts`, so
// neither the normal config (`*.spec.ts`) nor the visual one (`*.visual.ts`) picks them up.
const directory = fileURLToPath(new URL('.', import.meta.url));
const webDirectory = fileURLToPath(new URL('../../', import.meta.url));
const output = fileURLToPath(new URL('../../../.gate/feat-163-browsers/', import.meta.url));

export default defineConfig({
  testDir: directory,
  testMatch: '*.browsers.ts',
  outputDir: `${output}results`,
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: 'list',
  timeout: 90_000,
  expect: { timeout: 10_000 },
  use: {
    baseURL: 'http://localhost:5173',
    colorScheme: 'dark',
    locale: 'en-US',
    viewport: { width: 390, height: 844 },
    deviceScaleFactor: 1,
    actionTimeout: 15_000,
    trace: 'off',
  },
  // MOTIF_BROWSERS_CHROMIUM=1 runs the same specs in Chromium instead, to try the check itself where
  // the other two engines are not at hand. It proves nothing about Safari or Firefox.
  projects:
    process.env.MOTIF_BROWSERS_CHROMIUM === '1'
      ? [{ name: 'chromium', use: { browserName: 'chromium' } }]
      : [
          { name: 'webkit', use: { browserName: 'webkit', userAgent: devices['Desktop Safari'].userAgent } },
          { name: 'firefox', use: { browserName: 'firefox' } },
        ],
  // The mock bundle, as the normal config serves it (ADR 0062).
  webServer: {
    command:
      'npx vite build && npx vite preview --host localhost --port 5173 --strictPort --bypass-lock',
    cwd: webDirectory,
    env: { NODE_ENV: 'development', MOTIF_MOCK_BUNDLE: '1' },
    url: 'http://localhost:5173',
    reuseExistingServer: false,
    timeout: 180_000,
  },
});
