import '@testing-library/jest-dom/vitest';
import { cleanup, configure } from '@testing-library/react';
import { setInteractionModality } from 'react-aria';
import { afterAll, beforeAll, vi } from 'vitest';
import { keepAnimationFramesRunning } from './animationFrames';

// Page tests run MSW, a real event stream and a real scheduler; under a combined run (TI-013) a
// first render can take several seconds, so async queries get a realistic budget.
configure({ asyncUtilTimeout: 10_000 });

// Test files share their worker and its DOM (isolate: false in vitest.config.ts, ADR 0102), so
// each file starts from the document a fresh environment would give it and leaves nothing behind:
// no mounted tree, no element or attribute a dialog or a test added, no storage, timers or stubs,
// and no interaction modality: react-aria keeps the last one in a module global, and a file that
// ended on a virtual click would make the next file's dialogs move focus a frame late.
// Within a file nothing changes; these hooks run once per file.
// The setup file runs again for every file; the address is taken from the first, untouched one.
const START_URL = ((globalThis as { __motifStartUrl?: string }).__motifStartUrl ??= window.location.href);

function resetDocument(): void {
  document.body.replaceChildren();
  for (const element of [document.documentElement, document.body]) {
    for (const name of element.getAttributeNames()) {
      element.removeAttribute(name);
    }
  }
  document.head.replaceChildren();
  document.title = '';
  window.localStorage.clear();
  window.sessionStorage.clear();
  window.history.replaceState(null, '', START_URL);
  (document.activeElement as HTMLElement | null)?.blur?.();
  // A fresh environment starts with no modality; the type admits only the three real ones.
  setInteractionModality(null as unknown as 'pointer');
}

beforeAll(() => {
  resetDocument();
  // Once per worker: animation frames keep firing after a file that used fake timers (BUG-075).
  keepAnimationFramesRunning();
});

afterAll(() => {
  // Real timers first, so an unmount that finishes in a timer or frame callback is not lost.
  vi.useRealTimers();
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  resetDocument();
});
