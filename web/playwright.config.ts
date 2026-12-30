import { existsSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { defineConfig, devices } from '@playwright/test';

// MOTIF_PREBUILT=1 (ADR 0055): refuse a web/dist that is older than any build input, so a stale
// bundle can never stand in for the code under test.
const BUILD_INPUTS = [
  'src', 'public', 'scripts', 'index.html', 'package.json', 'package-lock.json', 'vite.config.ts',
  'tsconfig.json', 'tsconfig.app.json', 'tsconfig.node.json',
  // The mock's contract validator bundles these documents (src/mock/contractValidator.ts).
  '../contracts/openapi',
];
function newestInput(path: string): { path: string; mtimeMs: number } {
  if (!existsSync(path)) return { path, mtimeMs: 0 };
  const stat = statSync(path);
  if (!stat.isDirectory()) return { path, mtimeMs: stat.mtimeMs };
  return readdirSync(path)
    .map((entry) => newestInput(join(path, entry)))
    .reduce((a, b) => (b.mtimeMs > a.mtimeMs ? b : a), { path, mtimeMs: 0 });
}
function assertPrebuiltIsFresh(): void {
  const bundle = join('dist', 'index.html');
  if (!existsSync(bundle)) {
    throw new Error('MOTIF_PREBUILT=1 but web/dist is missing: run `npm run build` first (ADR 0055).');
  }
  const builtAt = statSync(bundle).mtimeMs;
  const newest = BUILD_INPUTS.map(newestInput).reduce((a, b) => (b.mtimeMs > a.mtimeMs ? b : a));
  if (newest.mtimeMs > builtAt) {
    throw new Error(
      `MOTIF_PREBUILT=1 but web/dist is stale: ${newest.path} changed after the build. ` +
        'Run `npm run build` again, or drop MOTIF_PREBUILT (ADR 0055).',
    );
  }
}

// The integrated projects run against the real stack; no web server starts for them.
const projectArgs = process.argv.flatMap((arg, index, all) => {
  if (arg.startsWith('--project=')) return [arg.slice('--project='.length)];
  const next = all[index + 1];
  return arg === '--project' && next ? [next] : [];
});
// Each web server starts only for the project that needs it (ADR 0062); a run without --project
// starts both.
const selects = (name: string): boolean => projectArgs.length === 0 || projectArgs.includes(name);
const mockSelected = selects('chromium');
const bundleSelected = selects('bundle');
if (process.env.MOTIF_PREBUILT === '1' && bundleSelected) assertPrebuiltIsFresh();

// The integrated runs need the stack, so a failure there keeps its trace (docs/integration.md).
const INTEGRATED_TRACE = 'retain-on-failure' as const;

export default defineConfig({
  testDir: './e2e',
  // A run empties its folder when it starts and ends. The gate runs the mock and the integrated suite
  // side by side (ADR 0157), so each has its own.
  outputDir: 'test-results/mock',
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  // ADR 0019: never retry flaky tests automatically; fix root causes instead.
  retries: 0,
  // ADR 0062, point 4. Playwright's default is half of the host's CPUs, also where the container may
  // use fewer. The integrated tests share one admin, who keeps at most 5 sign-in sessions.
  workers: 4,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  // Multi-screen axe and responsive checks start a fresh mock worker for each page.
  timeout: 60_000,
  // Also for a host that is several times too slow (BUG-171); what is right passes at once.
  expect: {
    timeout: 20_000,
  },
  use: {
    // Must be localhost (not 127.0.0.1) so the origin is a secure context for MSW.
    baseURL: 'http://localhost:5173',
    // ADR 0062: no trace locally, because recording one for every passing test costs 30 to 55% of
    // the test time. Rerun a failing test alone with `--trace on`.
    trace: process.env.CI ? 'retain-on-failure' : 'off',
  },
  projects: [
    {
      // The mock suite, against the built mock bundle on port 5173.
      name: 'chromium',
      grepInvert: /@bundle/,
      use: { ...devices['Desktop Chrome'] },
    },
    {
      // The tests of the release bundle (tag @bundle), against the production preview on port 4173.
      name: 'bundle',
      grep: /@bundle/,
      use: { ...devices['Desktop Chrome'] },
    },
    {
      // Tests tagged @integrated against the real stack (docs/integration.md); no mock, no webServer.
      name: 'integrated',
      outputDir: 'test-results/integrated',
      grep: /@integrated/,
      grepInvert: /@stack-control/,
      use: {
        ...devices['Desktop Chrome'],
        baseURL: process.env.MOTIF_INTEGRATION_ORIGIN ?? 'https://motif-integration-server:8443',
        ignoreHTTPSErrors: true,
        trace: INTEGRATED_TRACE,
      },
    },
    {
      // Tests that stop the database, restart the server or change shared library fixtures (tag @stack-control). They run one at a
      // time after the integrated project, so they never disturb a test that runs in parallel.
      name: 'integrated-stack-control',
      outputDir: 'test-results/stack-control',
      grep: /@stack-control/,
      dependencies: ['integrated'],
      fullyParallel: false,
      workers: 1,
      use: {
        ...devices['Desktop Chrome'],
        baseURL: process.env.MOTIF_INTEGRATION_ORIGIN ?? 'https://motif-integration-server:8443',
        ignoreHTTPSErrors: true,
        trace: INTEGRATED_TRACE,
      },
    },
  ],
  // --bypass-lock (BUG-037): Vite allows one preview server per project; the mock and the bundle
  // projects each serve their own build on their own port, so one call may start both.
  webServer: [
    ...(mockSelected
      ? [
          {
            // ADR 0062: the mock suite runs against a development build with the mock, not the dev
            // server, which answers every page load with several hundred module requests.
            command:
              'npx vite build && npx vite preview --host localhost --port 5173 --strictPort --bypass-lock',
            env: { NODE_ENV: 'development', MOTIF_MOCK_BUNDLE: '1' },
            url: 'http://localhost:5173',
            reuseExistingServer: false,
            timeout: 120_000,
          },
        ]
      : []),
    ...(bundleSelected
      ? [
          {
            // MOTIF_PREBUILT=1: web/dist was built once for this commit (ADR 0055), so only serve it.
            // Otherwise the build runs inside this timeout; under load from other runs it took 173 s (TI-025).
            command: `${process.env.MOTIF_PREBUILT === '1' ? '' : 'npm run build && '}npm run preview -- --host localhost --port 4173 --strictPort --bypass-lock`,
            url: 'http://localhost:4173',
            reuseExistingServer: false,
            timeout: process.env.MOTIF_PREBUILT === '1' ? 60_000 : 360_000,
          },
        ]
      : []),
  ],
});
