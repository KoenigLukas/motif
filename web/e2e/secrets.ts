import { expect, type BrowserContext, type Page } from '@playwright/test';
import { DEV_ORIGIN } from './helpers';

interface BrowserSecretState {
  readonly cookies: string;
  readonly local: Record<string, string>;
  readonly session: Record<string, string>;
  readonly historyState: unknown;
  readonly url: string;
  readonly title: string;
  readonly windowName: string;
  readonly indexedDbNames: readonly string[];
  readonly cacheNames: readonly string[];
}

/** Reads every place a script can read that must never hold a secret (FR-APP-005, FR-APP-012, S2). */
async function readBrowserSecretState(page: Page): Promise<BrowserSecretState> {
  return page.evaluate(async () => ({
    cookies: document.cookie,
    local: { ...localStorage },
    session: { ...sessionStorage },
    historyState: history.state as unknown,
    url: location.href,
    title: document.title,
    windowName: window.name,
    // Only the names can be listed without opening a database; any database is a failure below.
    indexedDbNames: (await indexedDB.databases()).map((db) => db.name ?? ''),
    cacheNames: await caches.keys(),
  }));
}

const UUID = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;

/**
 * The one entry the app may keep in sessionStorage is the chosen playback of this tab (PlaybackBarChoice.ts):
 * the IDs of the user and of playbacks, nothing else. Asserts that and returns the other entries.
 */
export function withoutPlayerChoice(session: Record<string, string>): Record<string, string> {
  const { 'motif.player.chosen': choice, ...others } = session;
  if (choice !== undefined) {
    const { user, id, known, ...rest } = JSON.parse(choice) as Record<string, unknown>;
    expect(rest, 'unknown parts of the stored choice').toEqual({});
    for (const value of [user, ...(id === null ? [] : [id]), ...(known as unknown[])]) {
      expect(value, 'the stored choice holds only IDs').toEqual(expect.stringMatching(UUID));
    }
  }
  return others;
}

/**
 * Asserts that none of the secrets is in the address, document.cookie, localStorage,
 * sessionStorage, history.state, window.name or the document title, and that no storage (but the
 * chosen playback, `withoutPlayerChoice`), no IndexedDB database and no Cache Storage cache exists.
 */
async function expectNoSecretsInBrowserState(
  page: Page,
  secrets: readonly string[],
  step: string,
): Promise<void> {
  const state = await readBrowserSecretState(page);
  expect(state.cookies, `document.cookie at ${step}`).toBe('');
  expect(state.local, `localStorage at ${step}`).toEqual({});
  expect(withoutPlayerChoice(state.session), `sessionStorage at ${step}`).toEqual({});
  expect(JSON.stringify(state.historyState ?? null), `history.state at ${step}`).not.toMatch(
    /password|authorization|accessToken|refreshToken|token/i,
  );
  expect(new URL(state.url).hash, `address fragment at ${step}`).toBe('');
  expect(state.indexedDbNames, `IndexedDB databases at ${step}`).toEqual([]);
  // The development mock (MSW) keeps one bookkeeping cache of its own; it holds no app data.
  const appCaches = state.cacheNames.filter((name) => !name.startsWith('msw:active-clients:'));
  expect(appCaches, `Cache Storage caches at ${step}`).toEqual([]);
  expect(state.windowName, `window.name at ${step}`).toBe('');
  // Each raw string is checked as it is, so a secret with a quote or backslash is not hidden by
  // JSON escaping.
  const raw = [
    state.cookies,
    state.url,
    state.title,
    state.windowName,
    JSON.stringify(state.historyState ?? null),
    ...Object.keys(state.local),
    ...Object.values(state.local),
    ...Object.keys(state.session),
    ...Object.values(state.session),
    ...state.indexedDbNames,
    ...state.cacheNames,
  ];
  for (const secret of secrets) {
    if (secret === '') {
      continue;
    }
    for (const field of raw) {
      expect(field, `a secret in the browser state at ${step}`).not.toContain(secret);
    }
  }
}

/**
 * Watches one journey: collects requests that leave the origin (NFR-SYS-001) and console
 * output, and checks the browser state on demand. Call finish() at the end of the test.
 */
export class SecretGuard {
  private readonly secrets: string[] = [];
  private readonly external: string[] = [];
  private readonly console: string[] = [];

  constructor(
    private readonly page: Page,
    context: BrowserContext,
    initialSecrets: readonly string[] = [],
  ) {
    this.secrets.push(...initialSecrets);
    page.on('console', (message) => this.console.push(message.text()));
    page.on('pageerror', (error) => this.console.push(error.message));
    context.on('request', (request) => {
      const url = new URL(request.url());
      if (['http:', 'https:', 'ws:', 'wss:'].includes(url.protocol) && url.origin !== DEV_ORIGIN) {
        this.external.push(url.href);
      }
    });
    page.on('websocket', (socket) => {
      const url = new URL(socket.url());
      if (url.origin !== DEV_ORIGIN.replace(/^http/, 'ws')) {
        this.external.push(url.href);
      }
    });
  }

  /** Registers a secret the journey created or typed, such as a password, token or reset code. */
  add(...secrets: readonly string[]): void {
    this.secrets.push(...secrets);
  }

  async check(step: string): Promise<void> {
    await expectNoSecretsInBrowserState(this.page, this.secrets, step);
  }

  /** Asserts no external request and no secret in the console (NFR-SYS-001, FR-APP-005). */
  finish(): void {
    expect(this.external, 'requests that left the origin').toEqual([]);
    const output = this.console.join('\n');
    for (const secret of this.secrets) {
      if (secret !== '') {
        expect(output, 'console output').not.toContain(secret);
      }
    }
  }
}
