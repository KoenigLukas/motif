import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import react from '@vitejs/plugin-react';
import type { Plugin } from 'vite';
import { defineConfig } from 'vitest/config';

const TESTING_LIBRARY_WITH_LOCALE = fileURLToPath(
  new URL('./src/test/testingLibrary.tsx', import.meta.url),
);

// Every `@testing-library/react` import resolves to src/test/testingLibrary.tsx, whose render and
// renderHook wrap the English LocaleProvider (ADR 0056); that module alone reaches the real package.
function testingLibraryWithLocale(): Plugin {
  return {
    name: 'motif-testing-library-with-locale',
    enforce: 'pre',
    resolveId(source, importer) {
      if (source !== '@testing-library/react' || !importer) {
        return null;
      }
      return importer.split('?')[0] === TESTING_LIBRARY_WITH_LOCALE ? null : TESTING_LIBRARY_WITH_LOCALE;
    },
  };
}

const TEST_FILES = ['src/**/*.test.{ts,tsx}', 'scripts/**/*.test.mjs'];

// ADR 0102: test files share their worker (isolate: false), so the setup, the DOM environment and
// the imports are paid once per worker instead of once per file; src/test/setup.ts gives each file a
// clean document. A file that replaces a module with `vi.mock` needs a module graph of its own, so
// such files run isolated. They are found by their text, so a new one needs no list.
const ROOT = path.dirname(fileURLToPath(import.meta.url));

function filesUsingViMock(dir: string): string[] {
  const found: string[] = [];
  for (const entry of fs.readdirSync(path.join(ROOT, dir), { withFileTypes: true })) {
    const relative = `${dir}/${entry.name}`;
    if (entry.isDirectory()) {
      found.push(...filesUsingViMock(relative));
    } else if (/\.test\.(ts|tsx|mjs)$/.test(entry.name)) {
      if (fs.readFileSync(path.join(ROOT, relative), 'utf8').includes('vi.mock(')) {
        found.push(relative);
      }
    }
  }
  return found;
}

const ISOLATED_FILES = [...filesUsingViMock('src'), ...filesUsingViMock('scripts')];

// Vitest's default leaves one core free, which is a single worker on a two-core host; the tests
// mostly wait on the mock server and timers, so two workers pay off there too.
const MAX_WORKERS = Math.max(2, os.availableParallelism() - 1);

export default defineConfig({
  plugins: [testingLibraryWithLocale(), react()],
  server: {
    fs: {
      allow: ['.', '../contracts/openapi'],
    },
  },
  test: {
    environment: 'jsdom',
    // Above the 10 s async query budget of src/test/setup.ts, so a failing query reports its DOM.
    testTimeout: 20_000,
    setupFiles: ['./src/test/setup.ts'],
    maxWorkers: MAX_WORKERS,
    // Measured only with --coverage, as scripts/gate.sh web:unit does for the whole suite (FEAT-135):
    // every product file, also those no test imports. The floors are in scripts/coverage-floors.json.
    coverage: {
      provider: 'v8',
      include: ['src/**/*.{ts,tsx}'],
      exclude: ['src/**/*.test.{ts,tsx}', 'src/test/**', 'src/mock/**', 'src/api/generated/**'],
      reporter: ['json-summary'],
      reportOnFailure: true,
    },
    projects: [
      { extends: true, test: { name: 'shared', include: TEST_FILES, exclude: ISOLATED_FILES, isolate: false } },
      { extends: true, test: { name: 'isolated', include: ISOLATED_FILES, isolate: true } },
    ],
  },
});
