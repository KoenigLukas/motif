import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';
import { describe, expect, it } from 'vitest';
import { findBundleViolations } from './check-bundle.mjs';
import { findCssViolations } from './check-css-focus.mjs';
import {
  APACHE_20_SHA256,
  checkProductionLicenses,
  isSpdxExpressionAllowed,
  sha256NormalizedLf,
} from './check-licenses.mjs';
import { extractErrorCodes, renderErrorCodesTs } from './generate-api.mjs';

const SCRIPTS_DIR = path.dirname(fileURLToPath(import.meta.url));
const WEB_DIR = path.resolve(SCRIPTS_DIR, '..');
const INDEX_HTML = fs.readFileSync(path.join(WEB_DIR, 'index.html'), 'utf8');
const BROWSER_CHECK_CSS = fs.readFileSync(path.join(WEB_DIR, 'public', 'browser-check.css'), 'utf8');

/** The code of a classic script of index.html: its own text, or the file in public/ its src names (no inline code, NFR-APP-001). */
function scriptSource(script) {
  const src = script.getAttribute('src');
  return src
    ? fs.readFileSync(path.join(WEB_DIR, 'public', src.replace(/^\//, '')), 'utf8')
    : (script.textContent ?? '');
}

function runIndexInlineScripts(overrides = {}) {
  const dom = new JSDOM(INDEX_HTML, { runScripts: 'outside-only' });
  const { window } = dom;
  const ctx = vm.createContext({
    document: window.document,
    Promise: window.Promise,
    fetch: () => Promise.resolve(),
    URL: window.URL,
    AbortController: window.AbortController,
    CSS: {
      supports: (query, value) => query === 'selector(:focus-visible)' || value === 'oklch(from red l c h)',
    },
    ...overrides,
  });

  const scripts = Array.from(
    window.document.querySelectorAll('script:not([type="module"])'),
  );
  for (const script of scripts) {
    vm.runInContext(scriptSource(script), ctx);
  }
  return window.document;
}

describe('unsupported-browser capability detection', () => {
  // Verifies: FR-APP-001
  it('hides #unsupported-browser when all required browser capabilities exist', () => {
    const origCreate = JSDOM.prototype;
    expect(origCreate).toBeDefined();

    const dom = new JSDOM(INDEX_HTML, { runScripts: 'outside-only' });
    const origCreateElement = dom.window.document.createElement.bind(dom.window.document);
    dom.window.document.createElement = (tag) => {
      const el = origCreateElement(tag);
      if (tag.toLowerCase() === 'script') {
        Object.defineProperty(el, 'noModule', { value: false, configurable: true });
      }
      return el;
    };

    const ctx = vm.createContext({
      document: dom.window.document,
      Promise: dom.window.Promise,
      fetch: () => Promise.resolve(),
      URL: dom.window.URL,
      AbortController: dom.window.AbortController,
      CSS: {
        supports: (query, value) => query === 'selector(:focus-visible)' || value === 'oklch(from red l c h)',
      },
    });

    for (const s of dom.window.document.querySelectorAll('script:not([type="module"])')) {
      vm.runInContext(scriptSource(s), ctx);
    }

    expect(dom.window.document.documentElement.className).toContain('motif-supported');
    // The page hides it with CSS once the class is set (public/browser-check.css; no inline code).
    expect(BROWSER_CHECK_CSS).toMatch(/\.motif-supported #unsupported-browser\s*\{\s*display:\s*none;/);
  });

  // Verifies: FR-APP-001
  it('keeps #unsupported-browser visible when a required capability is missing', () => {
    const docWithoutFetch = runIndexInlineScripts({ fetch: undefined });
    expect(docWithoutFetch.documentElement.className).not.toContain('motif-supported');
    expect(docWithoutFetch.getElementById('unsupported-browser')).not.toBeNull();

    const docWithoutFocusVisible = runIndexInlineScripts({
      CSS: { supports: () => false },
    });
    expect(docWithoutFocusVisible.documentElement.className).not.toContain('motif-supported');
    expect(docWithoutFocusVisible.getElementById('unsupported-browser')).not.toBeNull();
  });
});

describe('app icons', () => {
  const inPublic = (url) => path.join(WEB_DIR, 'public', url.replace(/^\//, ''));

  // Verifies: FR-APP-001
  it('links only icon and manifest files that are in public/', () => {
    const { document } = new JSDOM(INDEX_HTML).window;
    const links = Array.from(document.querySelectorAll('link[rel="icon"], link[rel="apple-touch-icon"], link[rel="manifest"]'));
    expect(links.map((link) => link.getAttribute('href'))).toEqual([
      '/favicon.ico',
      '/favicon.svg',
      '/icons/apple-touch-icon.png',
      '/manifest.json',
    ]);
    for (const link of links) {
      expect(fs.existsSync(inPublic(link.getAttribute('href')))).toBe(true);
    }
  });

  // Verifies: FR-APP-001
  it('declares each manifest icon with the size its PNG really has', () => {
    const { icons } = JSON.parse(fs.readFileSync(inPublic('/manifest.json'), 'utf8'));
    expect(icons.map((icon) => icon.purpose)).toEqual(['any', 'any', 'maskable']);
    for (const icon of icons) {
      const png = fs.readFileSync(inPublic(icon.src));
      // Width and height are the first two numbers of a PNG's IHDR chunk.
      expect(`${png.readUInt32BE(16)}x${png.readUInt32BE(20)}`).toBe(icon.sizes);
    }
  });
});

describe('check-css-focus helpers', () => {
  // Verifies: NFR-APP-002
  it('rejects outline: none and outline: 0 while allowing fractional outline widths and semantic focus rings', () => {
    const bad = findCssViolations(
      [
        '.a:focus-visible { outline: none; }',
        '.b:focus { outline: 0; }',
        '.c:focus { outline: 0px !important; }',
      ].join('\n'),
      'src/bad.css',
    );
    expect(bad).toHaveLength(3);
    expect(bad.map((v) => v.line)).toEqual([1, 2, 3]);

    const good = findCssViolations(
      [
        '/* Never write outline: none here */',
        '.ok:focus-visible { outline: var(--motif-focus-ring-width) solid var(--motif-color-focus-ring); outline-offset: var(--motif-focus-ring-offset); }',
        '.frac { outline: 0.25rem solid var(--motif-color-accent); outline-offset: 0; }',
      ].join('\n'),
      'src/good.css',
    );
    expect(good).toEqual([]);
  });

  it('rejects primitive palette tokens in component stylesheets', () => {
    const bad = findCssViolations(
      '.chip { color: var(--motif-color-teal-600); background: var(--motif-color-neutral-50); }',
      'src/chip.module.css',
    );
    expect(bad).toHaveLength(2);
    expect(bad.every((v) => v.rule === 'semantic-tokens-only')).toBe(true);
  });
});

describe('check-bundle helpers', () => {
  // Verifies: CON-APP-003
  it('rejects mock artifacts and wireframe files or references in dist/', () => {
    const violations = findBundleViolations([
      { path: 'mockServiceWorker.js', content: 'self.addEventListener("fetch", () => {});' },
      { path: 'assets/app.js', content: 'import("msw/browser");' },
      { path: 'assets/app.css', content: '.wf-bar { color: red; }' },
      { path: 'design/wireframes/shell/preview.html', content: '<html></html>' },
    ]);
    expect(violations.length).toBeGreaterThanOrEqual(4);
  });

  // Verifies: NFR-SYS-001
  it('rejects external URLs in html/css and CDN/font hosts in js', () => {
    const violations = findBundleViolations([
      { path: 'index.html', content: '<link rel="stylesheet" href="https://example.com/a.css">' },
      { path: 'assets/index.css', content: '@import url("https://fonts.googleapis.com/css2");' },
      { path: 'assets/index.js', content: 'const u = "https://cdn.jsdelivr.net/npm/x";' },
    ]);
    expect(violations).toHaveLength(3);

    const clean = findBundleViolations([
      { path: 'index.html', content: '<!DOCTYPE html><html lang="en"><title>motif</title></html>' },
      { path: 'assets/index.css', content: ':root { --motif-color-bg: #f5f6f8; }' },
      { path: 'assets/index.js', content: 'console.log("http://www.w3.org/2000/svg");' },
    ]);
    expect(clean).toEqual([]);
  });
});

describe('check-licenses helpers', () => {
  // Verifies: NFR-SEC-006
  it('matches the canonical Apache-2.0 SHA-256 across LF and CRLF', () => {
    const license = fs.readFileSync(path.resolve(WEB_DIR, '..', 'LICENSE'), 'utf8');
    expect(sha256NormalizedLf(license)).toBe(APACHE_20_SHA256);
    expect(sha256NormalizedLf(license.replace(/\n/g, '\r\n'))).toBe(APACHE_20_SHA256);
  });

  // Verifies: CON-OPS-004
  it('evaluates simple and compound SPDX expressions against the ADR 0018 allow-list', () => {
    expect(isSpdxExpressionAllowed('MIT')).toBe(true);
    expect(isSpdxExpressionAllowed('Apache-2.0')).toBe(true);
    expect(isSpdxExpressionAllowed('MPL-2.0')).toBe(true);
    expect(isSpdxExpressionAllowed('(MIT OR GPL-3.0-only)')).toBe(true);
    expect(isSpdxExpressionAllowed('(MIT AND BSD-3-Clause)')).toBe(true);

    expect(isSpdxExpressionAllowed('GPL-3.0-only')).toBe(false);
    expect(isSpdxExpressionAllowed('(MIT AND GPL-3.0-only)')).toBe(false);
    expect(isSpdxExpressionAllowed('')).toBe(false);
    expect(isSpdxExpressionAllowed('UNLICENSED')).toBe(false);
  });

  it('skips dev dependencies and rejects disallowed production licenses', () => {
    const result = checkProductionLicenses({
      packages: {
        '': { name: 'motif-web' },
        'node_modules/good-prod': { version: '1.0.0', license: 'MIT' },
        'node_modules/dev-gpl': { version: '1.0.0', license: 'GPL-3.0', dev: true },
        'node_modules/bad-prod': { version: '2.0.0', license: 'LGPL-2.1-only' },
      },
    });
    expect(result.checkedCount).toBe(2);
    expect(result.violations).toEqual([
      { pkgPath: 'node_modules/bad-prod', version: '2.0.0', license: 'LGPL-2.1-only' },
    ]);
  });
});

describe('generate-api error code extraction', () => {
  it('extracts every catalogued ErrorCode entry from contracts/openapi/common.yaml', () => {
    const commonYaml = fs.readFileSync(
      path.resolve(WEB_DIR, '..', 'contracts', 'openapi', 'common.yaml'),
      'utf8',
    );
    const entries = extractErrorCodes(commonYaml);
    // BUG-066: the count comes from the committed generated map (kept current by generate:check), not a
    // number that every new error code made stale.
    const committed = fs.readFileSync(path.resolve(WEB_DIR, 'src', 'api', 'generated', 'error-codes.ts'), 'utf8');
    const catalogued = committed.match(/^ {2}[a-z_]+: \d{3},$/gm) ?? [];
    expect(catalogued.length).toBeGreaterThan(50);
    expect(entries).toHaveLength(catalogued.length);
    const rendered = renderErrorCodesTs(entries);
    expect(rendered).toContain('DO NOT EDIT');
    expect(rendered).toContain("'invalid_request'");
    expect(rendered).toContain('node_timeout: 504,');
  });
});
