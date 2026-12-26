import { setupWorker, type SetupWorker } from 'msw/browser';
import { createMockHandlers } from './handlers';
import type { MockScenarioName } from './scenarios';
import {
  createMockControlHandle,
  createMockStore,
  resolveScenarioFromSearch,
  type MockStore,
  type MotifMockControlHandle,
} from './store';

export type { MotifMockControlHandle } from './store';

export interface StartBrowserMockOptions {
  readonly scenario?: MockScenarioName;
  readonly quiet?: boolean;
}

declare global {
  interface Window {
    __MOTIF_MOCK__?: MotifMockControlHandle;
  }
}

export interface BrowserMockSession {
  readonly worker: SetupWorker;
  readonly store: MockStore;
  readonly controls: MotifMockControlHandle;
}

function resolveInitialScenario(explicit?: MockScenarioName): MockScenarioName {
  if (explicit !== undefined) {
    return explicit;
  }
  if (typeof window !== 'undefined') {
    return resolveScenarioFromSearch(window.location.search, 'user');
  }
  return 'user';
}

let activeSession: BrowserMockSession | null = null;

/**
 * Starts the MSW service worker in the browser and attaches window.__MOTIF_MOCK__
 * for Playwright and manual scenario driving.
 */
export async function startBrowserMock(
  options?: StartBrowserMockOptions,
): Promise<BrowserMockSession> {
  const scenario = resolveInitialScenario(options?.scenario);

  if (activeSession !== null) {
    activeSession.store.reset(scenario);
    if (typeof window !== 'undefined') {
      window.__MOTIF_MOCK__ = activeSession.controls;
    }
    return activeSession;
  }

  const store = createMockStore(scenario);
  const worker = setupWorker(...createMockHandlers(store));
  const controls = createMockControlHandle(store);

  if (typeof window !== 'undefined') {
    window.__MOTIF_MOCK__ = controls;
  }

  await worker.start({
    quiet: options?.quiet ?? true,
    serviceWorker: {
      url: '/mockServiceWorker.js',
    },
    onUnhandledFrame({ frame, defaults }) {
      if (
        frame.protocol === 'http' &&
        typeof frame.data === 'object' &&
        frame.data !== null &&
        'request' in frame.data &&
        frame.data.request instanceof Request
      ) {
        const url = new URL(frame.data.request.url);
        if (url.pathname.startsWith('/api/')) {
          defaults.warn();
        }
      }
    },
  });

  activeSession = { worker, store, controls };
  return activeSession;
}
