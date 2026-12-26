import { render, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '../../app';
import { sanitizeNextPath } from '../../session';
import { errMessage, errRecovery } from '../../test/englishText';
import { MOCK_RESET_CODES, type MockScenarioName } from '../../mock/scenarios';
import { latestLocation, mockServerLifecycle, renderPage, setupUser, type PageRoutes } from '../../test/mockApp';
import { RecoverPage } from './RecoverPage';
import { SignInPage } from './SignInPage';

const { server, store } = mockServerLifecycle('signed-out', {
  afterEach: () => {
    vi.useRealTimers();
    vi.restoreAllMocks();
    server.events.removeAllListeners();
    window.history.replaceState(null, '', '/');
    window.localStorage.clear();
    window.sessionStorage.clear();
  },
});

const NEW_PASSWORD = 'carla-new-pass-1';

let requests: string[] = [];
const ROUTES: PageRoutes = {
  '/signin': <SignInPage />,
  '/recover': <RecoverPage />,
};

/** The account pages under the page harness, signed out. */
function renderAt(path: string, scenario?: MockScenarioName) {
  return renderPage(path, ROUTES, { scenario, track: true, main: false });
}

/** The production App (BrowserRouter) on the real jsdom address, for history and fragment checks. */
function openInBrowser(pathWithHash: string, scenario?: MockScenarioName) {
  if (scenario) {
    store.reset(scenario);
  }
  window.history.replaceState(null, '', pathWithHash);
  return render(<App />);
}

function pathAndHash(link: string): string {
  const url = new URL(link);
  return `${url.pathname}${url.search}${url.hash}`;
}

function tokenOf(link: string): string {
  return new URL(link).hash.replace('#token=', '');
}

function expectNoSecretInBrowserState(secret: string) {
  expect(window.location.href).not.toContain(secret);
  expect(window.location.hash).toBe('');
  expect(JSON.stringify(window.history.state ?? null)).not.toContain(secret);
  for (const storage of [window.localStorage, window.sessionStorage]) {
    for (let index = 0; index < storage.length; index += 1) {
      const key = storage.key(index) ?? '';
      expect(`${key}=${storage.getItem(key) ?? ''}`).not.toContain(secret);
    }
  }
  expect(document.cookie).not.toContain(secret);
}

/** No per-keystroke timer, so long secrets type fast and the countdown tests can fake timers. */
async function typeInto(user: UserEvent, label: RegExp, value: string) {
  const field = screen.getByLabelText(label);
  await user.clear(field);
  if (value !== '') {
    await user.type(field, value);
  }
}

/** Captures the next request to an operation path, with its URL, headers and JSON body. */
function captureRequests(pathSuffix: string) {
  const captured: { url: string; headers: [string, string][]; body: unknown }[] = [];
  const pending: Promise<void>[] = [];
  server.events.on('request:start', ({ request }) => {
    if (!new URL(request.url).pathname.endsWith(pathSuffix)) {
      return;
    }
    const clone = request.clone();
    pending.push(
      clone.text().then((text) => {
        captured.push({
          url: request.url,
          headers: [...request.headers.entries()],
          body: text === '' ? null : (JSON.parse(text) as unknown),
        });
      }),
    );
  });
  return {
    captured,
    settled: () => Promise.all(pending),
  };
}

describe('C1 account entry pages against the MSW App API mock', { timeout: 20_000 }, () => {
  beforeEach(() => {
    requests = [];
    server.events.on('request:start', ({ request }) => {
      requests.push(`${request.method} ${new URL(request.url).pathname}`);
    });
  });

  describe('/signin', () => {

    // Verifies: FR-APP-004 (ia.md section 7: next= accepts internal app routes only)
    it.each([
      ['//evil.example/steal'],
      ['https://evil.example/steal'],
      ['/api/v1/me'],
      ['/signup'],
      ['/\\evil.example'],
      ['javascript:alert(1)'],
    ])('rejects the open redirect next=%s and lands on /rooms', async (next) => {
      const user = setupUser();
      expect(sanitizeNextPath(next)).toBe('/rooms');
      renderAt(`/signin?next=${encodeURIComponent(next)}`, 'signed-out');
      await screen.findByRole('heading', { level: 1, name: 'Sign in' });

      await typeInto(user, /^Username/, 'Anna');
      await typeInto(user, /^Password \(required\)/, 'any-password');
      await user.click(screen.getByRole('button', { name: 'Sign in' }));

      await waitFor(() => expect(latestLocation().pathname).toBe('/rooms'));
    });
  });

  describe('/signup', () => {
    // Verifies: FR-APP-010 (Link token leaves the address), FR-APP-005, NFR-SEC-003 (S2)
    it('strips #token= from the address before the readiness gate and keeps it out of history.state and storage', async () => {
      store.reset('signed-out');
      const link = store.mintSignupLink();
      const token = tokenOf(link);
      const hrefAtReadiness: string[] = [];
      server.events.on('request:start', ({ request }) => {
        if (new URL(request.url).pathname.endsWith('/health/ready')) {
          hrefAtReadiness.push(window.location.href);
        }
      });

      openInBrowser(pathAndHash(link));
      expect(await screen.findByRole('heading', { level: 1, name: 'Welcome to motif' })).toBeInTheDocument();

      expect(hrefAtReadiness.length).toBeGreaterThan(0);
      for (const href of hrefAtReadiness) {
        expect(href).not.toContain(token);
      }
      expect(window.location.pathname).toBe('/signup');
      expectNoSecretInBrowserState(token);
      // The signup route never asks getMe (signup-and-recovery.md SR-3).
      expect(requests).not.toContain('GET /api/v1/me');
    });

    // Verifies: FR-AUTH-002, FR-AUTH-011 (The invitee corrects a failed signup), FR-APP-005
    it('keeps the username and the in-memory token on username_taken so the retry succeeds', async () => {
      const user = setupUser();
      store.reset('signed-out');
      openInBrowser(pathAndHash(store.mintSignupLink()));
      await screen.findByRole('heading', { level: 1, name: 'Welcome to motif' });

      await typeInto(user, /^Username/, 'ANNA');
      await typeInto(user, /^Password \(required\)/, NEW_PASSWORD);
      await typeInto(user, /^Confirm password/, NEW_PASSWORD);
      await user.click(screen.getByRole('button', { name: 'Create account' }));

      expect(await screen.findByText(errMessage('username_taken'))).toBeInTheDocument();
      expect(screen.getByText('1 problem needs attention.')).toBeInTheDocument();
      expect(screen.getByText(errRecovery('username_taken'))).toBeInTheDocument();
      expect(screen.getByText('Code: username_taken')).toBeInTheDocument();
      const username = screen.getByLabelText(/^Username/);
      expect(username).toHaveValue('ANNA');
      await waitFor(() => expect(username).toHaveFocus());
      expect(screen.getByLabelText(/^Password \(required\)/)).toHaveValue('');
      expect(screen.getByLabelText(/^Confirm password/)).toHaveValue('');

      await typeInto(user, /^Username/, 'Carla');
      expect(screen.queryByText(errMessage('username_taken'))).not.toBeInTheDocument();
      await typeInto(user, /^Password \(required\)/, NEW_PASSWORD);
      await typeInto(user, /^Confirm password/, NEW_PASSWORD);
      await user.click(screen.getByRole('button', { name: 'Create account' }));
      expect(await screen.findByRole('heading', { level: 1, name: 'Reset code' })).toBeInTheDocument();
      expect(store.getResetCode('Carla')).not.toBeNull();
    });

    // Verifies: FR-APP-010, NFR-SEC-003 (S2: the link token travels only in the request body)
    it('sends the invitation token only in the signup request body, never in the URL or headers', async () => {
      const user = setupUser();
      store.reset('signed-out');
      const link = store.mintSignupLink();
      const token = tokenOf(link);
      const signup = captureRequests('/auth/signup');

      openInBrowser(pathAndHash(link));
      await screen.findByRole('heading', { level: 1, name: 'Welcome to motif' });
      await typeInto(user, /^Username/, 'Carla');
      await typeInto(user, /^Password \(required\)/, NEW_PASSWORD);
      await typeInto(user, /^Confirm password/, NEW_PASSWORD);
      await user.click(screen.getByRole('button', { name: 'Create account' }));
      await screen.findByRole('heading', { level: 1, name: 'Reset code' });
      await signup.settled();

      expect(signup.captured).toHaveLength(1);
      const [request] = signup.captured;
      expect(request?.url).not.toContain(token);
      expect(new URL(request?.url ?? 'http://x').search).toBe('');
      for (const [name, value] of request?.headers ?? []) {
        expect(`${name}: ${value}`).not.toContain(token);
      }
      expect(request?.body).toEqual({ token, username: 'Carla', password: NEW_PASSWORD });
    });
  });

  describe('/recover', () => {

    // Verifies: NFR-SEC-003 (Enumeration), FR-AUTH-006 (No partial reset state), FR-APP-005
    it('answers a wrong code and an unknown username identically, keeps the username and clears the secrets', async () => {
      const user = setupUser();
      renderAt('/recover', 'many-sessions-signed-out');
      await screen.findByRole('heading', { level: 1, name: 'New password' });

      const texts: string[] = [];
      for (const name of ['anna', 'nobody-here']) {
        await typeInto(user, /^Username/, name);
        await typeInto(user, /^Reset code/, 'WRNG-CODE-0000-0000');
        await typeInto(user, /^New password/, NEW_PASSWORD);
        await typeInto(user, /^Confirm new password/, NEW_PASSWORD);
        await user.click(screen.getByRole('button', { name: 'Reset password' }));

        const alert = await within(screen.getByRole('main')).findByRole('alert');
        await waitFor(() => expect(alert).toHaveTextContent('The username or reset code is not correct.'));
        expect(alert).toHaveTextContent(
          'Check them and try again, or ask an administrator for a recovery link.',
        );
        texts.push(alert.textContent ?? '');
        expect(screen.getByLabelText(/^Username/)).toHaveValue(name);
        expect(screen.getByLabelText(/^Reset code/)).toHaveValue('');
        expect(screen.getByLabelText(/^New password/)).toHaveValue('');
        expect(screen.getByLabelText(/^Confirm new password/)).toHaveValue('');
      }
      expect(texts[0]).toBe(texts[1]);
      expect(store.getResetCode('anna')).toBe(MOCK_RESET_CODES.anna);
    });
  });
});
