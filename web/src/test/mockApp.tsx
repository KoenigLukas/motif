/**
 * The shared harness of the web unit tests that run against the mock server (FEAT-067): the MSW
 * lifecycle, the `MotifApp` render helper, a location probe, the async-query budget and the
 * `userEvent` set-up that each test file used to copy. Files under `src/test/` are exempt from the
 * layer rule of eslint.config.js, so this module may import from every layer.
 */
import { cleanup, render, waitFor, type RenderResult } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { useLayoutEffect, type ReactNode } from 'react';
import { Route, Routes, useLocation, useNavigationType } from 'react-router';
import { afterAll, afterEach, beforeAll, vi } from 'vitest';
import { MotifApp, type MotifAppProps } from '../app';
import { RacRouterBridge } from '../app/App';
import { ShellLiveViews } from '../app/ShellLiveViews';
import { ToastProvider } from '../components';
import { LinkTokenProvider } from '../session/LinkTokenContext';
import { SessionProvider, useSession } from '../session/SessionContext';
import { HouseholdProvider } from '../theme';
import type { Locale } from '../i18n';
import type { MockScenarioName } from '../mock/scenarios';
import { createMockServer, type MockServerSession } from '../mock/server';
import { createMockControlHandle, type MotifMockControlHandle } from '../mock/store';
import { TestRouter, type TestRouterEntries } from './router';
import { localeWrapper } from './testingLibrary';

export { testRouter } from './router';

/** The async-query budget of the page tests (a first render under a combined run takes seconds). */
export const WAIT = { timeout: 10_000 } as const;

/** How long the lifecycle lets the last test's pending timers run before the file ends. */
const SETTLE_MS = 50;

/** What `mockServerLifecycle` hands the test file. */
export interface MockHarness extends MockServerSession {
  readonly controls: MotifMockControlHandle;
}

export interface MockLifecycleOptions {
  /** Runs once after `server.listen()`, for example to attach a request listener. */
  readonly beforeAll?: (harness: MockHarness) => void;
  /** Runs after each test, before the handlers and the store are reset (timers, mocks, listeners). */
  readonly afterEach?: (harness: MockHarness) => void;
  /** Runs once before `server.close()`. */
  readonly afterAll?: (harness: MockHarness) => void;
}

interface ActiveHarness {
  readonly store: MockHarness['store'];
  readonly scenario: MockScenarioName;
}

let active: ActiveHarness | undefined;

/**
 * Creates the mock server and store for `scenario` and registers the lifecycle every file needs:
 * `server.listen({ onUnhandledFrame: 'error' })` before all tests; after each test the Testing
 * Library cleanup, the `afterEach` callback, `server.resetHandlers()` and `store.reset(scenario)`;
 * `server.close()` after all. Call it once at the top level of the test file.
 */
export function mockServerLifecycle(scenario: MockScenarioName, opts: MockLifecycleOptions = {}): MockHarness {
  const { server, store } = createMockServer(scenario);
  const harness: MockHarness = { server, store, controls: createMockControlHandle(store) };
  active = { store, scenario };

  beforeAll(() => {
    server.listen({ onUnhandledFrame: 'error' });
    opts.beforeAll?.(harness);
  });

  afterEach(() => {
    // Unmount under real timers: a library that finishes an unmount in a timer or frame callback
    // (react-aria's focus scopes) would otherwise lose it when the test's fake clock is dropped,
    // and leave its module state to the next test or file (ADR 0102).
    if (vi.isFakeTimers()) vi.useRealTimers();
    cleanup();
    opts.afterEach?.(harness);
    server.resetHandlers();
    store.reset(scenario);
  });

  afterAll(async () => {
    opts.afterAll?.(harness);
    // A read that settled during the last test may still hold a short timer (the focus guard of
    // useLiveRead); let it run while the DOM environment exists, not after its teardown.
    await new Promise((resolve) => setTimeout(resolve, SETTLE_MS));
    server.close();
  });

  return harness;
}

export interface RenderMotifAppOptions {
  /** Resets the mock store to this scenario before rendering; without it the store is left as it is. */
  readonly scenario?: MockScenarioName | undefined;
  /** Renders under this locale (English otherwise). */
  readonly locale?: Locale | undefined;
  /** The readiness poll of the app, 30 ms by default. */
  readonly readinessPollMs?: number;
  /** Mounts a `LocationTracker`, so `latestLocation()` follows the router. */
  readonly track?: boolean;
  /** Further `MotifApp` props, for example `apiClientOptions`. */
  readonly appProps?: Omit<MotifAppProps, 'readinessPollMs'>;
}

/** What failed, as the page tells it: in the row of messages of the shell, or in place where there is none (D-277). */
export const failures = (): HTMLElement[] => [
  ...document.querySelectorAll<HTMLElement>(
    '[data-message="danger"], [data-message="warning"], [role="alert"]:not([data-messages] *):not(:empty)',
  ),
];

/** The first failure whose words have `text`, once it is told. */
export async function findFailure(text = ''): Promise<HTMLElement> {
  let found: HTMLElement | undefined;
  await waitFor(() => {
    found = failures().find((each) => (each.textContent ?? '').includes(text));
    if (!found) throw new Error(`no failure says "${text}", only: ${failures().map((each) => each.textContent).join(' | ')}`);
  }, WAIT);
  return found!;
}

/** `MotifApp` under a memory data router (`TestRouter`) at `path`, on the store of the lifecycle. */
export function renderMotifApp(path: string, opts: RenderMotifAppOptions = {}): RenderResult {
  if (opts.scenario !== undefined) {
    if (active === undefined) {
      throw new Error('renderMotifApp with a scenario needs mockServerLifecycle first');
    }
    active.store.reset(opts.scenario);
  }
  latest = { pathname: path, search: '', hash: '', navigationType: 'POP' };
  return render(
    <TestRouter initialEntries={[path]}>
      {opts.track ? <LocationTracker /> : null}
      <MotifApp readinessPollMs={opts.readinessPollMs ?? 30} {...opts.appProps} />
    </TestRouter>,
    opts.locale === undefined ? undefined : { wrapper: localeWrapper(opts.locale) },
  );
}

/** The routes a page test renders: a route pattern of App.tsx and the page element it shows. */
export type PageRoutes = Readonly<Record<string, ReactNode>>;

export interface RenderPageOptions extends Omit<RenderMotifAppOptions, 'appProps'> {
  /** Further `SessionProvider` props, for example `apiClientOptions`. */
  readonly sessionProps?: Omit<MotifAppProps, 'readinessPollMs'>;
  /** Mounts `ShellLiveViews`, the shell's background toasts of the playback sessions. */
  readonly shellLiveViews?: boolean;
  /** Wraps the routes in the shell's `<main id="main">`; false for pages that bring their own (account pages). */
  readonly main?: boolean;
  /** The history to start with, for entries with location state; `[path]` otherwise. */
  readonly entries?: TestRouterEntries;
}

/** What the page harness shows at a path none of its routes match (the page left for another screen). */
export const ELSEWHERE_TEST_ID = 'page-harness-elsewhere';

interface PageRoutesViewProps {
  readonly routes: PageRoutes;
  readonly shellLiveViews: boolean;
  readonly main: boolean;
}

function PageRoutesView({ routes, shellLiveViews, main }: PageRoutesViewProps) {
  const { bootPhase } = useSession();
  if (bootPhase === 'booting') {
    return null;
  }
  const pages = (
    <Routes>
      {Object.entries(routes).map(([pattern, element]) => (
        <Route key={pattern} path={pattern} element={element} />
      ))}
      <Route path="*" element={<p data-testid={ELSEWHERE_TEST_ID} />} />
    </Routes>
  );
  const view = (
    <>
      {shellLiveViews ? <ShellLiveViews /> : null}
      {main ? (
        <main id="main" tabIndex={-1}>
          {pages}
        </main>
      ) : (
        pages
      )}
    </>
  );
  // As in AppContent: the household hues (and their reads) exist only for a signed-in user.
  return bootPhase === 'authenticated' ? <HouseholdProvider>{view}</HouseholdProvider> : view;
}

/**
 * The page harness (FEAT-020): `routes` under the providers `MotifApp` gives every page (theme, React
 * Aria router, toasts with their region, link token, session) and a memory data router at `path`,
 * on the store of the lifecycle, without the shell, the boot screens or the other pages. The routes
 * render once the session has booted, in either phase, so account pages render signed out.
 */
export function renderPage(path: string, routes: PageRoutes, opts: RenderPageOptions = {}): RenderResult {
  if (opts.scenario !== undefined) {
    if (active === undefined) {
      throw new Error('renderPage with a scenario needs mockServerLifecycle first');
    }
    active.store.reset(opts.scenario);
  }
  latest = { pathname: path, search: '', hash: '', navigationType: 'POP' };
  return render(
    <TestRouter initialEntries={opts.entries ?? [path]}>
      {opts.track ? <LocationTracker /> : null}
      <RacRouterBridge>
        <ToastProvider>
          <LinkTokenProvider>
            <SessionProvider readinessPollMs={opts.readinessPollMs ?? 30} {...opts.sessionProps}>
              <PageRoutesView
                routes={routes}
                shellLiveViews={opts.shellLiveViews ?? false}
                main={opts.main ?? true}
              />
            </SessionProvider>
          </LinkTokenProvider>
        </ToastProvider>
      </RacRouterBridge>
    </TestRouter>,
    opts.locale === undefined ? undefined : { wrapper: localeWrapper(opts.locale) },
  );
}

export interface TrackedLocation {
  readonly pathname: string;
  readonly search: string;
  readonly hash: string;
  readonly navigationType: string;
}

let latest: TrackedLocation = { pathname: '/', search: '', hash: '', navigationType: 'POP' };

/** Records the router location of its render; read it with `latestLocation()`. */
export function LocationTracker() {
  const location = useLocation();
  const navigationType = useNavigationType();
  useLayoutEffect(() => {
    latest = {
      pathname: location.pathname,
      search: location.search,
      hash: location.hash,
      navigationType,
    };
  });
  return null;
}

/** The location the `LocationTracker` saw last. */
export function latestLocation(): TrackedLocation {
  return latest;
}

/** `userEvent` without its inter-key delay, as the page tests use it. */
export function setupUser(): UserEvent {
  return userEvent.setup({ delay: null });
}
