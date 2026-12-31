import fs from 'node:fs';
import path from 'node:path';
import react from '@vitejs/plugin-react';
import { defineConfig, type Plugin } from 'vite';

// MOTIF_MOCK_BUNDLE=1 with NODE_ENV=development: the build the Playwright mock suite runs against
// (ADR 0062). It goes to dist-mock, keeps the mock's service worker and is served without the
// release bundle's Content-Security-Policy, like the dev server before it: under that policy the
// mock answers the queue operations with 500. The release build in dist is unchanged.
const MOCK_BUNDLE = process.env.MOTIF_MOCK_BUNDLE === '1';

function excludeDevAssets(): Plugin {
  let outDir = '';
  return {
    name: 'motif-exclude-dev-assets',
    apply: 'build',
    configResolved(config) {
      outDir = path.resolve(config.root, config.build.outDir);
    },
    closeBundle() {
      if (!outDir) {
        return;
      }
      if (!MOCK_BUNDLE) {
        fs.rmSync(path.join(outDir, 'mockServiceWorker.js'), { force: true });
      }
      fs.rmSync(path.join(outDir, 'design'), { recursive: true, force: true });
    },
  };
}

// ADR 0171: only the release build asks early; under the mock the first requests would miss its service worker.
function readEarly(): Plugin {
  return {
    name: 'motif-read-early',
    apply: 'build',
    transformIndexHtml: () =>
      MOCK_BUNDLE ? [] : [{ tag: 'script', attrs: { src: '/early-read.js', async: true }, injectTo: 'head-prepend' }],
  };
}

// ADR 0124: the OFL license text of the bundled font ships with the bundle.
function shipFontLicenses(): Plugin {
  let outDir = '';
  let root = '';
  return {
    name: 'motif-ship-font-licenses',
    apply: 'build',
    configResolved(config) {
      root = config.root;
      outDir = path.resolve(config.root, config.build.outDir);
    },
    closeBundle() {
      if (!outDir) {
        return;
      }
      const src = path.resolve(root, 'src/styles/fonts');
      const dest = path.join(outDir, 'fonts');
      fs.mkdirSync(dest, { recursive: true });
      fs.copyFileSync(path.join(src, 'OFL-instrument-sans.txt'), path.join(dest, 'OFL-instrument-sans.txt'));
    },
  };
}

// React Aria carries its own few words in 34 languages; motif speaks two of them. A language without words falls
// back to English inside React Aria, and motif never asks for one (LocaleProvider sets the locale).
const FOREIGN_WORDS = /[\\/]react-(?:aria|stately|aria-components)[\\/].*[\\/]intl[\\/].*[\\/](?!(?:de-DE|en-US)\.)[a-z]{2}-[A-Z]{2}\.m?js$/;
function onlyOurLanguages(): Plugin {
  return {
    name: 'motif-only-our-languages',
    apply: 'build',
    enforce: 'pre',
    load: { filter: { id: FOREIGN_WORDS }, handler: () => 'export default {};' },
  };
}

export default defineConfig(() => {
  const apiMode = process.env.VITE_API_MODE === 'proxy' ? 'proxy' : 'mock';
  const apiTarget = process.env.VITE_API_TARGET || 'https://localhost:8443';
  const certPath = process.env.VITE_DEV_TLS_CERT;
  const keyPath = process.env.VITE_DEV_TLS_KEY;

  const https =
    certPath && keyPath && fs.existsSync(certPath) && fs.existsSync(keyPath)
      ? {
          cert: fs.readFileSync(certPath),
          key: fs.readFileSync(keyPath),
        }
      : undefined;

  return {
    plugins: [react(), onlyOurLanguages(), readEarly(), excludeDevAssets(), shipFontLicenses()],
    // Fonts are always files, never data: URLs (CSP, ADR 0124).
    build: {
      assetsInlineLimit: 0,
      outDir: MOCK_BUNDLE ? 'dist-mock' : 'dist',
      // The license texts of the bundled packages ship with the bundle (NFR-SEC-006).
      license: MOCK_BUNDLE ? false : { fileName: 'licenses.md' },
    },
    // Same policy as the real server (server/internal/web/web.go setHeaders), so
    // bundle tests on the preview origin catch inline scripts and styles.
    preview: MOCK_BUNDLE
      ? {}
      : {
          headers: {
            'Content-Security-Policy':
              "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'",
          },
        },
    server: {
      port: 5173,
      strictPort: true,
      https,
      proxy:
        apiMode === 'proxy'
          ? {
              '/api': {
                target: apiTarget,
                secure: false,
                changeOrigin: false,
              },
            }
          : undefined,
    },
  };
});
