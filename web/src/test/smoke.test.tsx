
import { describe, expect, it } from 'vitest';
import indexHtml from '../../index.html?raw';
import browserCheckJs from '../../public/browser-check.js?raw';

function parseIndexHtml(): Document {
  return new DOMParser().parseFromString(indexHtml, 'text/html');
}

describe('web scaffold smoke checks', () => {
  // Verifies: FR-APP-001
  it('includes the plain-HTML unsupported-browser fallback matching unsupported-browser.html', () => {
    const doc = parseIndexHtml();
    const fallback = doc.getElementById('unsupported-browser');
    expect(fallback).not.toBeNull();
    expect(fallback?.hasAttribute('hidden')).toBe(false);

    const heading = fallback?.querySelector('h1');
    expect(heading?.textContent).toBe('This browser is not supported');

    const paragraphs = Array.from(fallback?.querySelectorAll('p') ?? []).map((p) => p.textContent);
    expect(paragraphs).toContain(
      'motif needs a current version of Chrome, Edge, Firefox or Safari.',
    );
    expect(paragraphs).toContain(
      'Use the current or previous version, on a computer, phone or tablet.',
    );

    const browsers = Array.from(fallback?.querySelectorAll('li') ?? []).map((li) => li.textContent);
    expect(browsers).toEqual(['Chrome', 'Edge', 'Firefox', 'Safari']);
  });

  // Verifies: FR-APP-001
  it('checks required browser capabilities with a same-origin ES5-safe script, no inline code', () => {
    const doc = parseIndexHtml();
    const classic = Array.from(doc.querySelectorAll('script:not([type="module"])'));
    expect(classic.map((s) => s.getAttribute('src'))).toEqual(['/browser-check.js']);
    expect(classic.every((s) => !(s.textContent ?? '').trim())).toBe(true);
    expect(doc.querySelector('style')).toBeNull();
    expect(doc.querySelector('[style]')).toBeNull();
    const combined = browserCheckJs;

    expect(combined).toContain('Promise');
    expect(combined).toContain('fetch');
    expect(combined).toContain('URL');
    expect(combined).toContain('AbortController');
    expect(combined).toContain('selector(:focus-visible)');
    expect(combined).toContain('noModule');
  });

  // Verifies: NFR-APP-002
  it('sets lang="en", viewport-fit=cover, title motif, and #root mount point', () => {
    const doc = parseIndexHtml();
    expect(doc.documentElement.getAttribute('lang')).toBe('en');

    const viewport = doc.querySelector('meta[name="viewport"]');
    expect(viewport?.getAttribute('content')).toBe('width=device-width, initial-scale=1, viewport-fit=cover');

    expect(doc.title).toBe('motif');
    expect(doc.getElementById('root')).not.toBeNull();
  });

  // Verifies: NFR-APP-001 (the app has its own languages; a page the browser translated breaks React)
  it('asks the browser not to translate the page itself', () => {
    const page = new DOMParser().parseFromString(indexHtml, 'text/html');
    expect(page.documentElement.getAttribute('translate')).toBe('no');
    expect(page.querySelector('meta[name="google"]')?.getAttribute('content')).toBe('notranslate');
  });

  // Verifies: CON-APP-001
  it('contains no external http:// or https:// URLs in index.html', () => {
    expect(indexHtml).not.toMatch(/https?:\/\//i);
  });
});
