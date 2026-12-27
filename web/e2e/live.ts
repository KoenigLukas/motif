import {
  expect,
  type Browser,
  type BrowserContext,
  type Locator,
  type Page,
  type Request,
  type TestInfo,
} from '@playwright/test';
import { gotoSignedIn } from './appNav';
import { assertMockAllowed } from './driver/guard';
import type { Driver, DriverRole, TestUser } from './driver/types';
import { gotoMocked } from './helpers';

/** The live-update controls of the dev mock (`window.__MOTIF_MOCK__`, CD2 section 8). */
interface StreamOpenRecord {
  readonly streamId: number;
  readonly sessionId: string;
  readonly lastEventId: string | null;
  readonly openedAt: number;
  readonly open: boolean;
}

interface StreamObservation {
  readonly total: number;
  readonly bySession: Readonly<Record<string, number>>;
  readonly opens: readonly StreamOpenRecord[];
}

interface RequestLogEntry {
  readonly operationId: string;
  readonly method: string;
  readonly path: string;
  readonly at: number;
}

type AnyMockFunction = (...args: unknown[]) => unknown;

/** Calls one control of the mock handle inside the page and returns its (serialisable) result. */
export async function callMock<T = void>(page: Page, name: string, ...args: unknown[]): Promise<T> {
  assertMockAllowed(`callMock(${name})`);
  return (await page.evaluate(
    ([method, parameters]) => {
      const handle = (window as unknown as { __MOTIF_MOCK__?: Record<string, AnyMockFunction> })
        .__MOTIF_MOCK__;
      const control = handle?.[method as string];
      if (!control) {
        throw new Error(`The mock handle has no control ${String(method)}.`);
      }
      return control.apply(handle, parameters as unknown[]);
    },
    [name, args] as const,
  )) as T;
}

export const observation = (page: Page): Promise<StreamObservation> =>
  callMock<StreamObservation>(page, 'getStreamObservation');

const requestLog = (page: Page): Promise<RequestLogEntry[]> =>
  callMock<RequestLogEntry[]>(page, 'getRequestLog');

export async function countOperation(page: Page, operationId: string): Promise<number> {
  return (await requestLog(page)).filter((entry) => entry.operationId === operationId).length;
}

/** Opens a live scenario on a route and waits until the one stream is open. */
export async function openLive(page: Page, path: string, scenario: string): Promise<void> {
  await gotoMocked(page, `${path}?mockScenario=${scenario}`);
  await waitForOpenStreams(page, 1);
}

export async function waitForOpenStreams(page: Page, total: number): Promise<void> {
  await expect
    .poll(async () => (await observation(page)).total, { message: 'open streams', timeout: 10_000 })
    .toBe(total);
}

/** The failures told in the shell's row of messages, a lost connection among them (D-277). */
export const failureMessages = (page: Page): Locator => page.locator('[data-message="danger"]');

/*
 * Integrated runs (docs/integration.md): the page talks to the real server, so streams and requests
 * are counted from the browser's own network events instead of the mock's log (I2).
 */

/** What a test needs to know about the event streams of a page, on the mock and on the stack. */
interface StreamView {
  /** Streams the server accepted and that are still open. */
  openCount(): Promise<number>;
  /** Every accepted stream open, oldest first, with the `Last-Event-ID` it sent. */
  opens(): Promise<{ lastEventId: string | null }[]>;
  /** The operations requested so far, oldest first (`login`, `getMe`, `streamEvents`, ...). */
  operations(): Promise<string[]>;
  /** Forgets the history; the mock forgets it on every load on its own. */
  reset(): Promise<void>;
  waitForOpen(total: number): Promise<void>;
}

/** One `streamEvents` answer that was not a stream: the status and the error code, if any. */
interface StreamRefusal {
  readonly status: number;
  readonly code: string | null;
}

const OPERATION_BY_PATH: Readonly<Record<string, string>> = {
  '/auth/login': 'login',
  '/auth/logout': 'logout',
  '/auth/refresh': 'refreshSession',
  '/me': 'getMe',
  '/events': 'streamEvents',
  '/playback/sessions': 'listPlaybackSessions',
};

interface StreamRecord {
  lastEventId: string | null;
  status: number | null;
  open: boolean;
}

/** Counts the streams of a page, or of every tab of a browser context, from its network events. */
export class StackStreamWatch implements StreamView {
  private records: StreamRecord[] = [];
  private names: string[] = [];
  private refused: Promise<StreamRefusal>[] = [];

  constructor(target: Page | BrowserContext) {
    const source = target as Page;
    const byRequest = new Map<Request, StreamRecord>();
    source.on('request', (request) => {
      const path = new URL(request.url()).pathname;
      if (!path.startsWith('/api/v1/')) {
        return;
      }
      const operation = path.slice('/api/v1'.length);
      this.names.push(OPERATION_BY_PATH[operation] ?? operation);
      if (operation === '/events') {
        const record = { lastEventId: request.headers()['last-event-id'] ?? null, status: null, open: true };
        byRequest.set(request, record);
        this.records.push(record);
      }
    });
    source.on('response', (response) => {
      const record = byRequest.get(response.request());
      if (record) {
        record.status = response.status();
        if (record.status !== 200) {
          this.refused.push(
            response
              .json()
              .then((body: { error?: { code?: string } }) => ({
                status: response.status(),
                code: body.error?.code ?? null,
              }))
              .catch(() => ({ status: response.status(), code: null })),
          );
        }
      }
    });
    const close = (request: Request): void => {
      const record = byRequest.get(request);
      if (record) {
        record.open = false;
      }
    };
    source.on('requestfinished', close);
    source.on('requestfailed', close);
  }

  private accepted(): StreamRecord[] {
    return this.records.filter((record) => record.status === 200);
  }

  openCount(): Promise<number> {
    return Promise.resolve(this.accepted().filter((record) => record.open).length);
  }

  opens(): Promise<{ lastEventId: string | null }[]> {
    return Promise.resolve(this.accepted().map(({ lastEventId }) => ({ lastEventId })));
  }

  operations(): Promise<string[]> {
    return Promise.resolve([...this.names]);
  }

  reset(): Promise<void> {
    this.records = [];
    this.names = [];
    this.refused = [];
    return Promise.resolve();
  }

  /** The stream opens the server refused (any answer that was not 200), oldest first. */
  refusals(): Promise<StreamRefusal[]> {
    return Promise.all(this.refused);
  }

  async waitForOpen(total: number): Promise<void> {
    await expect
      .poll(() => this.openCount(), { message: 'open streams', timeout: 10_000 })
      .toBe(total);
  }
}

class MockStreamView implements StreamView {
  constructor(private readonly page: Page) {}

  async openCount(): Promise<number> {
    return (await observation(this.page)).total;
  }

  async opens(): Promise<{ lastEventId: string | null }[]> {
    return (await observation(this.page)).opens.map(({ lastEventId }) => ({ lastEventId }));
  }

  operations(): Promise<string[]> {
    return requestLog(this.page).then((log) => log.map((entry) => entry.operationId));
  }

  reset(): Promise<void> {
    return Promise.resolve();
  }

  waitForOpen(total: number): Promise<void> {
    return waitForOpenStreams(this.page, total);
  }
}

/** The stream view of a page: the mock's log on the mock, the browser's network events on the stack. */
export function streamView(page: Page, driver: Driver): StreamView {
  return driver.kind === 'stack' ? new StackStreamWatch(page) : new MockStreamView(page);
}

/**
 * Opens a signed-in live screen in the mock (scenario) or on the stack (a new user of the role,
 * signed in through the driver) and waits until the one stream is open. Create the view first so
 * the stack's requests are watched from the start.
 */
export async function openLiveAs(
  page: Page,
  driver: Driver,
  view: StreamView,
  options: { path: string; scenario: string; role?: DriverRole },
): Promise<TestUser> {
  const user = await driver.createUser({ role: options.role ?? 'standard' });
  if (driver.kind === 'mock') {
    await openLive(page, options.path, options.scenario);
  } else {
    await gotoSignedIn(page, driver, user, options.path);
    await view.waitForOpen(1);
  }
  return user;
}

/** A second browser context on the stack's origin: the other user or tab of a live-update test. */
export function openOtherContext(browser: Browser, testInfo: TestInfo): Promise<BrowserContext> {
  return browser.newContext({
    baseURL: testInfo.project.use.baseURL,
    ignoreHTTPSErrors: true,
  });
}

interface SeenEvent {
  readonly id: string | null;
  readonly event: string | null;
  readonly data: unknown;
}

/**
 * Starts reading one more stream of the page's own session (through the App API) into
 * `window.__e2eSeen`, so a test can tell which events the server sends.
 */
export async function collectEvents(page: Page): Promise<void> {
  await page.evaluate(() => {
    const probe = window as unknown as { __e2eSeen?: SeenEvent[] };
    probe.__e2eSeen = [];
    void (async () => {
      const response = await fetch('/api/v1/events', { headers: { Accept: 'text/event-stream' } });
      const reader = response.body?.getReader();
      if (!reader) {
        return;
      }
      const decoder = new TextDecoder();
      let buffer = '';
      for (;;) {
        const chunk = await reader.read().catch(() => null);
        if (!chunk || chunk.done) {
          return;
        }
        buffer += decoder.decode(chunk.value, { stream: true });
        for (let end = buffer.indexOf('\n\n'); end >= 0; end = buffer.indexOf('\n\n')) {
          const frame = buffer.slice(0, end);
          buffer = buffer.slice(end + 2);
          const field = (name: string): string | null =>
            frame
              .split('\n')
              .find((line) => line.startsWith(`${name}:`))
              ?.slice(name.length + 1)
              .trim() ?? null;
          const data = field('data');
          if (data !== null) {
            probe.__e2eSeen?.push({
              id: field('id'),
              event: field('event'),
              data: JSON.parse(data) as unknown,
            });
          }
        }
      }
    })();
  });
}

export const seenEvents = (page: Page): Promise<SeenEvent[]> =>
  page.evaluate(() => (window as unknown as { __e2eSeen?: SeenEvent[] }).__e2eSeen ?? []);

/**
 * Opens the stream once more from the page with a `Last-Event-ID` and returns what the server
 * sends in the first `listenMs` (replay frames or `resync` come at once).
 */
export async function readStreamStart(page: Page, lastEventId: string, listenMs = 1_000): Promise<string> {
  return page.evaluate(
    async ([id, ms]) => {
      const controller = new AbortController();
      const response = await fetch('/api/v1/events', {
        headers: { Accept: 'text/event-stream', 'Last-Event-ID': id },
        signal: controller.signal,
      });
      let text = `status ${response.status}\n`;
      const reader = response.body?.getReader();
      const timer = setTimeout(() => controller.abort(), ms);
      const decoder = new TextDecoder();
      try {
        for (;;) {
          const chunk = await reader?.read();
          if (!chunk || chunk.done) {
            break;
          }
          text += decoder.decode(chunk.value, { stream: true });
        }
      } catch {
        // The abort after the listening time ends the read.
      }
      clearTimeout(timer);
      return text;
    },
    [lastEventId, listenMs] as [string, number],
  );
}
