import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { TestRouter } from '../test/router';
import { describe, expect, it, vi } from 'vitest';
import { en, errMessage } from '../test/englishText';
import { ANNA_USER, MOCK_IDS, type MockScenarioName } from '../mock/scenarios';
import { sanitizeNextPath } from '../session';
import { MotifApp } from './index';
import { PLAYER_CHOICE_KEY } from '../pages/playback/player/PlaybackBarChoice';
import { failures, findFailure, latestLocation, mockServerLifecycle, renderMotifApp, WAIT } from '../test/mockApp';

const { server, store } = mockServerLifecycle('user', {
  afterEach: () => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  },
});

interface RenderAppOptions {
  readonly scenario?: MockScenarioName;
  readonly path?: string;
  readonly readinessPollMs?: number;
}

function renderApp({
  scenario = 'user',
  path = '/',
  readinessPollMs = 30,
}: RenderAppOptions = {}) {
  const utils = renderMotifApp(path, { scenario, readinessPollMs, track: true });
  return { ...utils, getLocation: latestLocation };
}

// Explicit timeout, as in AccountPages.test.tsx: each test is a multi-step integration flow
// (several full renders against the MSW mock, user-event typing), and the first one also
// pays the one-off JSDOM, React Aria and MSW warm-up. Alone they take 0.3 to 3 s; with the
// whole suite and other containers on the same machine they passed 5 s. Not a retry: a
// hung flow still fails after 20 s.
describe('MotifApp integration with MSW App API mock', { timeout: 20_000 }, () => {
  // Verifies: FR-OPS-008
  it('calls getReadiness first, renders Server not ready without nav or Sign out, and recovers via Try now and auto-poll', async () => {
    const user = userEvent.setup();
    const { getLocation } = renderApp({
      scenario: 'not-ready',
      path: '/',
      readinessPollMs: 60_000,
    });

    expect(within(screen.getByRole('main')).getByRole('status')).toHaveTextContent('Loading motif.');

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Server not ready' }),
    ).toBeInTheDocument();
    const status = within(screen.getByRole('main')).getByRole('status');
    expect(status).toHaveTextContent(/^This page opens by itself\.$/);
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Sign out' })).not.toBeInTheDocument();

    // Too early: it says so and keeps waiting
    await user.click(screen.getByRole('button', { name: 'Try now' }));
    await waitFor(() => expect(status).toHaveTextContent('Not ready yet.'));

    // Flip ready and recover manually with Try now
    store.setReady(true);
    await user.click(screen.getByRole('button', { name: 'Try now' }));

    expect(await screen.findByRole('heading', { level: 1, name: 'Home' })).toBeInTheDocument();
    expect(getLocation().pathname).toBe('/rooms');

    cleanup();

    // Auto-poll recovery without pressing Try now
    renderApp({
      scenario: 'not-ready',
      path: '/speakers',
      readinessPollMs: 25,
    });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Server not ready' }),
    ).toBeInTheDocument();

    store.setReady(true);
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Speakers' }),
    ).toBeInTheDocument();
  });

  // Verifies: FR-OPS-008
  it('enters Server not ready on 503 database_unavailable during authenticated calls and recovers', async () => {
    renderApp({
      scenario: 'database-unavailable',
      path: '/speakers',
      readinessPollMs: 25,
    });

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Server not ready' }),
    ).toBeInTheDocument();
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument();

    // BUG-091: the server says ready while the read after it still answers 503. The gate must ask again.
    let reads = 0;
    const countReads = ({ request }: { readonly request: Request }) => {
      reads += new URL(request.url).pathname.endsWith('/me') ? 1 : 0;
    };
    server.events.on('request:end', countReads);
    await waitFor(() => expect(reads).toBeGreaterThanOrEqual(2));
    server.events.removeListener('request:end', countReads);

    store.reset('user');
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Speakers' }),
    ).toBeInTheDocument();
  });

  // Verifies: FR-OPS-008
  it('shows full-page retryable error when getMe suffers a network failure and recovers on Retry', async () => {
    const user = userEvent.setup();
    renderApp({ scenario: 'user', path: '/speakers' });
    store.setFault('/me', { kind: 'network', once: true });

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Connection error' }),
    ).toBeInTheDocument();
    const alert = within(screen.getByRole('main')).getByRole('alert');
    expect(alert).toHaveTextContent(en('errors.networkError.message'));
    expect(alert).toHaveTextContent(en('errors.networkError.details'));
    const details = alert.querySelector('details');
    expect(details).not.toHaveAttribute('open');

    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Speakers' }),
    ).toBeInTheDocument();
  });

  // Verifies: FR-APP-002
  it('redirects / to /rooms, hides Administration for standard users, and shows Administration + pending count for admins', async () => {
    const user = userEvent.setup();
    const { getLocation } = renderApp({ scenario: 'user', path: '/' });

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Home' }),
    ).toBeInTheDocument();
    expect(getLocation().pathname).toBe('/rooms');

    const userNav = screen.getByRole('navigation', { name: 'Main' });
    const userLinks = within(userNav).getAllByRole('link');
    expect(userLinks.map((el) => el.getAttribute('href'))).toEqual(['/rooms', '/playback', '/speakers', '/profile']);
    expect(within(userNav).queryByText(/Administration/i)).not.toBeInTheDocument();

    cleanup();

    renderApp({ scenario: 'admin', path: '/speakers' });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Speakers' }),
    ).toBeInTheDocument();

    const adminNav = screen.getByRole('navigation', { name: 'Main' });
    const adminLinks = within(adminNav).getAllByRole('link');
    expect(adminLinks).toHaveLength(6);
    const adminEntry = within(adminNav).getByRole('link', { name: /Administration/i });
    await waitFor(() => {
      expect(adminEntry).toHaveTextContent(', 2 new speakers');
    });

    await user.click(adminEntry);
    const adminHeading = await screen.findByRole('heading', { level: 1, name: 'Administration' });
    // Speakers wait, so the administration opens on them.
    expect(document.title).toBe('New speakers - motif');
    expect(adminHeading).toHaveFocus();
    const adminMain = screen.getByRole('main');
    expect(within(adminMain).getByRole('link', { name: /^New speakers/ })).toHaveTextContent('2 waiting');
    for (const areaName of ['Users', 'Invitations', 'User groups', 'Libraries']) {
      expect(within(adminMain).getByRole('link', { name: areaName })).toBeInTheDocument();
    }
  });

  // Verifies: FR-ROOM-010 (D-289: the old address of a room's plan opens the room in the house, for anyone and any room)
  it.each([
    { who: 'a manager', scenario: 'room-plan', roomId: MOCK_IDS.atticRoom },
    { who: 'a user without rights, for an unknown room', scenario: 'user', roomId: 'no-such-room' },
  ] as const)('leads $who from the old plan address to the house', async ({ scenario, roomId }) => {
    renderApp({ scenario, path: `/rooms/${roomId}/plan` });
    expect(await screen.findByRole('heading', { level: 1, name: 'House' }, WAIT)).toBeInTheDocument();
    expect(latestLocation()).toMatchObject({ pathname: '/house', search: `?room=${roomId}`, navigationType: 'REPLACE' });
  });

  // Verifies: FR-PERM-004
  // Verifies: FR-APP-003
  it('shows identical Page not found for unknown routes and non-admin /admin*, and refreshes rights on 403 forbidden', async () => {
    const user = userEvent.setup();

    renderApp({ scenario: 'user', path: '/does-not-exist' });
    const unknownHeading = await screen.findByRole('heading', { level: 1, name: 'Page not found' });
    expect(unknownHeading).toBeInTheDocument();
    expect(screen.getByText('There is no page at this address.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Go to Home' })).toHaveAttribute(
      'href',
      '/rooms',
    );
    expect(document.title).toBe('Page not found - motif');

    cleanup();

    renderApp({ scenario: 'user', path: '/admin/users' });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Page not found' }),
    ).toBeInTheDocument();
    expect(screen.getByText('There is no page at this address.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Go to Home' })).toHaveAttribute(
      'href',
      '/rooms',
    );
    expect(document.title).toBe('Page not found - motif');

    cleanup();

    // Forbidden error renders plain-English alert with collapsed Code: forbidden and triggers silent getMe()
    store.reset('admin');
    // Not once: the page re-reads listSpeakers when the live stream opens (LU-2), and a
    // successful re-read rightly replaces the alert with the data.
    store.setFault('/speakers', { kind: 'network' });
    renderMotifApp('/speakers', { readinessPollMs: 25 });

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Speakers' }),
    ).toBeInTheDocument();
    const missing = await within(screen.getByRole('main')).findByText('This could not be loaded.');
    expect(screen.getByRole('navigation', { name: 'Main' })).toHaveTextContent(/Administration/);

    // Revoke admin right in store and return 403 forbidden on Retry -> message + silent getMe removes Administration
    store.setUser(ANNA_USER);
    // Not once: the shell's background retry of its failed re-read (T9) must see it too.
    store.setFault('/speakers', { kind: 'error', code: 'forbidden' });
    await user.click(within(missing.parentElement!).getByRole('button', { name: 'Retry' }));

    const alert = await findFailure(errMessage('forbidden'));
    const details = alert.querySelector('details');
    expect(details).not.toHaveAttribute('open');
    await user.click(within(alert).getByText('Details'));
    expect(details).toHaveAttribute('open');
    expect(within(alert).getByText('Code: forbidden')).toBeVisible();

    // Silent getMe() removed Administration entry from nav
    await waitFor(() => {
      expect(
        within(screen.getByRole('navigation', { name: 'Main' })).queryByText(/Administration/i),
      ).not.toBeInTheDocument();
    });
  });

  // Verifies: FR-APP-004
  it('silently refreshes access-expired without /signin, redirects refresh-fails and signed-out to /signin?next=, and keeps credentials out of script storage', async () => {
    const localGetSpy = vi.spyOn(Storage.prototype, 'getItem');
    const localSetSpy = vi.spyOn(Storage.prototype, 'setItem');
    const sessionGetSpy = vi.spyOn(window.sessionStorage, 'getItem');
    const sessionSetSpy = vi.spyOn(window.sessionStorage, 'setItem');
    const cookieSetter = vi.spyOn(document, 'cookie', 'set');

    const expiredApp = renderApp({
      scenario: 'access-expired',
      path: '/speakers',
    });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Speakers' }),
    ).toBeInTheDocument();
    expect(expiredApp.getLocation().pathname).toBe('/speakers');
    expect(store.getState().authState).toBe('authenticated');

    // MSW's internal debug logger checks localStorage.getItem('debugLevel') and the data router reads its
    // view-transition key (written only for view transitions, which the app does not use). App code reads
    // only its UI memory (the playback chosen in the player bar, FEAT-161) and when a tab renewed the session
    // (ADR 0173), never a credential, and writes only these two on this path: IDs and a time, no secret.
    const renewedKey = 'motif.session.renewed.v1';
    const foreignKeys = new Set(['debugLevel', 'remix-router-transitions', PLAYER_CHOICE_KEY, renewedKey]);
    const writes = [...localSetSpy.mock.calls, ...sessionSetSpy.mock.calls];
    expect(localGetSpy.mock.calls.filter(([key]) => !foreignKeys.has(String(key)))).toEqual([]);
    expect(writes.filter(([key]) => key !== PLAYER_CHOICE_KEY && key !== renewedKey)).toEqual([]);
    expect(sessionGetSpy.mock.calls.filter(([key]) => !foreignKeys.has(String(key)))).toEqual([]);
    expect(cookieSetter).not.toHaveBeenCalled();
    expect({ ...window.localStorage }).toEqual({ [renewedKey]: expect.stringMatching(/^\d+$/) });
    expect(Object.keys(window.sessionStorage).filter((key) => key !== PLAYER_CHOICE_KEY)).toEqual([]);
    expect(Object.keys(JSON.parse(window.sessionStorage.getItem(PLAYER_CHOICE_KEY) ?? '{}') as object).filter((key) => !['user', 'id', 'known'].includes(key))).toEqual([]);
    expect(document.cookie).toBe('');

    cleanup();

    // refresh-fails at boot opens /signin?next=%2Frooms; this tab held no session, so there
    // is no session-ended notice (sign-in.md E9)
    const refreshFailApp = renderApp({
      scenario: 'refresh-fails',
      path: '/rooms',
    });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Sign in' }),
    ).toBeInTheDocument();
    expect(screen.queryByText('Your session has ended. Sign in again.')).not.toBeInTheDocument();
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Now playing' })).not.toBeInTheDocument();
    expect(`${refreshFailApp.getLocation().pathname}${refreshFailApp.getLocation().search}`).toBe(
      '/signin?next=%2Frooms',
    );

    cleanup();

    // signed-out at boot (getMe 401 unauthenticated) opens the plain /signin?next=%2Frooms
    // without a notice (sign-in.md E9)
    const signedOutApp = renderApp({
      scenario: 'signed-out',
      path: '/rooms',
    });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Sign in' }),
    ).toBeInTheDocument();
    expect(screen.queryByText('Your session has ended. Sign in again.')).not.toBeInTheDocument();
    expect(within(screen.getByRole('main')).queryByRole('status')).not.toBeInTheDocument();
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Now playing' })).not.toBeInTheDocument();
    expect(`${signedOutApp.getLocation().pathname}${signedOutApp.getLocation().search}`).toBe(
      '/signin?next=%2Frooms',
    );

    // sanitizeNextPath rejects unsafe or disallowed return paths
    expect(sanitizeNextPath('/rooms')).toBe('/rooms');
    expect(sanitizeNextPath('/playback/123?tab=queue')).toBe('/playback/123?tab=queue');
    expect(sanitizeNextPath(null)).toBe('/rooms');
    expect(sanitizeNextPath('/')).toBe('/rooms');
    expect(sanitizeNextPath('//evil.example')).toBe('/rooms');
    expect(sanitizeNextPath('https://evil.example/steal')).toBe('/rooms');
    expect(sanitizeNextPath('javascript:alert(1)')).toBe('/rooms');
    expect(sanitizeNextPath('/api/v1/me')).toBe('/rooms');
    expect(sanitizeNextPath('/signin')).toBe('/rooms');
    expect(sanitizeNextPath('/signin?next=/rooms')).toBe('/rooms');
    expect(sanitizeNextPath('/\\evil.example')).toBe('/rooms');
  });

  // Verifies: CON-APP-001, FR-APP-004
  it('forgets the playback chosen in the player bar when the session expires', async () => {
    renderApp({ scenario: 'user', path: '/speakers' });
    await screen.findByRole('heading', { level: 1, name: 'Speakers' });
    await waitFor(() => expect(window.sessionStorage.getItem(PLAYER_CHOICE_KEY)).not.toBeNull());
    store.setAuthState('unauthenticated');
    fireEvent.click(screen.getByRole('link', { name: 'Home' }));
    expect(await screen.findByText('Your session has ended. Sign in again.', undefined, WAIT)).toBeInTheDocument();
    expect(window.sessionStorage.getItem(PLAYER_CHOICE_KEY)).toBeNull();
  });

  // Verifies: FR-APP-013
  // Verifies: FR-AUTH-001
  it('supports online sign-out, offline sign-out fallback, and signing back in with password clearing and admin hint', async () => {
    const user = userEvent.setup();
    const { getLocation } = renderApp({
      scenario: 'user',
      path: '/speakers',
    });

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Speakers' }),
    ).toBeInTheDocument();

    await waitFor(() => expect(window.sessionStorage.getItem(PLAYER_CHOICE_KEY)).not.toBeNull());
    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Sign in' }),
    ).toBeInTheDocument();
    expect(getLocation().pathname).toBe('/signin');
    expect(getLocation().search).toBe('');
    // The playback chosen in the player bar goes with the session: it names the user.
    expect(window.sessionStorage.getItem(PLAYER_CHOICE_KEY)).toBeNull();
    expect(store.getState().authState).toBe('unauthenticated');
    expect(screen.queryByText('Your session has ended. Sign in again.')).not.toBeInTheDocument();
    // The hint for a first start comes only after a refused sign-in.
    const setupHint = 'First start? Run the setup command on the server host.';
    expect(screen.queryByText(setupHint)).not.toBeInTheDocument();

    // Toggle password visibility and test failed login clears password while keeping username (S1)
    // C1 (CD1 signin.html) marks both fields "(required)" in their visible labels (A10).
    const usernameInput = screen.getByLabelText(/^Username/);
    const passwordInput = screen.getByLabelText(/^Password/);
    expect(usernameInput).toHaveAttribute('autocomplete', 'username');
    expect(passwordInput).toHaveAttribute('autocomplete', 'current-password');
    expect(passwordInput).toHaveAttribute('type', 'password');

    const togglePasswordBtn = screen.getByRole('button', { name: 'Show password' });
    await user.click(togglePasswordBtn);
    expect(passwordInput).toHaveAttribute('type', 'text');
    expect(togglePasswordBtn).toHaveAttribute('aria-pressed', 'true');
    expect(screen.queryByRole('button', { name: 'Hide password' })).not.toBeInTheDocument();
    await user.click(togglePasswordBtn);
    expect(togglePasswordBtn).toHaveAttribute('aria-pressed', 'false');
    expect(passwordInput).toHaveAttribute('type', 'password');

    await user.type(usernameInput, 'lena');
    await user.type(passwordInput, 'wrong');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));

    const loginAlert = await within(screen.getByRole('main')).findByRole('alert');
    expect(loginAlert).toHaveTextContent(errMessage('invalid_credentials'));
    expect(loginAlert).toHaveTextContent('Code: invalid_credentials');
    expect(usernameInput).toHaveValue('lena');
    expect(screen.getByText(setupHint)).toBeInTheDocument();
    expect(passwordInput).toHaveValue('');

    // Successful sign-in returns to /speakers as Administrator
    await user.type(passwordInput, 'correct-password');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Home' }),
    ).toBeInTheDocument();
    expect(getLocation().pathname).toBe('/rooms');
    expect(
      screen.getByRole('link', { name: /Administration/i }),
    ).toBeInTheDocument();

    cleanup();

    // Offline sign-out scenario clears local shell and shows warning Alert with Sign out again
    const offlineApp = renderApp({
      scenario: 'offline-signout',
      path: '/speakers',
    });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Speakers' }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Sign in' }),
    ).toBeInTheDocument();
    expect(offlineApp.getLocation().pathname).toBe('/signin');
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument();

    const offlineAlert = within(screen.getByRole('main')).getByRole('status');
    expect(offlineAlert).toHaveTextContent(en('errors.offlineSignOut.title'));
    expect(offlineAlert).toHaveTextContent(en('errors.offlineSignOut.body'));

    store.setLogoutBehavior('succeed');
    await user.click(screen.getByRole('button', { name: 'Sign out again' }));
    await waitFor(() => {
      expect(
        screen.queryByText(en('errors.offlineSignOut.title')),
      ).not.toBeInTheDocument();
    });
  });

  // Verifies: FR-APP-006, FR-APP-013
  it('leaves no toast to the next user of the tab, not even of an answer that comes after the sign-out', async () => {
    const user = userEvent.setup();
    renderApp({ scenario: 'admin', path: '/rooms' });
    const create = async (name: string) => {
      await user.click(await screen.findByRole('button', { name: 'Create' }, WAIT));
      await user.click(await screen.findByRole('menuitem', { name: 'Room' }));
      const dialog = await screen.findByRole('alertdialog', { name: 'Create room' });
      await user.type(within(dialog).getByLabelText(/^Name/), name);
      await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    };
    let answer: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      answer = resolve;
    });
    let asked = false;
    server.use(
      http.post('*/rooms', async ({ request }) => {
        const { name } = (await request.json()) as { name: string };
        asked = true;
        await held;
        return HttpResponse.json({ id: MOCK_IDS.kitchenRoom, name, description: '', symbol: null, hasPlan: false, members: [], playback: { state: 'idle' }, rights: { use: true, manage: true } }, { status: 201 });
      }),
    );
    await create('Study');
    await waitFor(() => expect(asked).toBe(true));
    fireEvent.click(screen.getByRole('button', { name: 'Sign out', hidden: true }));
    await screen.findByRole('heading', { level: 1, name: 'Sign in' }, WAIT);
    await act(async () => answer());
    await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
    await user.type(screen.getByLabelText(/^Username/), 'lena');
    await user.type(screen.getByLabelText(/^Password/), 'correct-password');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    await screen.findByRole('heading', { level: 1, name: 'Home' }, WAIT);
    expect(screen.queryByText(/Study/)).toBeNull();
  });

  // Verifies: FR-APP-006
  // Verifies: NFR-APP-001
  // Verifies: NFR-APP-002
  it('renders PlaybackBar, empty M7 variants, network error alert + Retry, 10 s slow-load alert, and route-change focus/title (A7, M9)', async () => {
    const user = userEvent.setup();

    // Single session -> Playing badge; route changes update document.title and focus h1
    renderApp({ scenario: 'user', path: '/speakers' });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Speakers' }),
    ).toBeInTheDocument();
    expect(document.title).toBe('Speakers - motif');

    const pbar = await screen.findByRole('region', { name: 'Now playing' });
    await waitFor(() => expect(pbar).toHaveTextContent('Kitchen'), { timeout: 5_000 });
    expect(pbar).toHaveTextContent('Playing');
    expect(pbar).toHaveTextContent('Bluetooth');

    // Navigate to Home -> focus moves to h1 and title updates
    await user.click(screen.getByRole('link', { name: 'Home' }));
    const roomsHeading = await screen.findByRole('heading', { level: 1, name: 'Home' });
    expect(document.title).toBe('Home - motif');
    expect(roomsHeading).toHaveFocus();
    // C5.1: listing the Kitchen session needs Use on its origin room, so Kitchen is a visible room.
    expect(await screen.findByRole('link', { name: 'Kitchen' })).toBeInTheDocument();
    expect(screen.queryByText('Create a room.')).not.toBeInTheDocument();

    await user.click(screen.getByRole('link', { name: /Profile/ }));
    const profileHeading = await screen.findByRole('heading', { level: 1, name: 'Profile' });
    expect(document.title).toBe('Profile - motif');
    expect(profileHeading).toHaveFocus();
    expect(await within(screen.getByRole('main')).findByText('Standard user')).toBeInTheDocument();

    // Clicking the Now playing bar opens /playback/:sessionId with its details, and no Back: Playing is a place of the navigation
    await user.click(within(pbar).getByRole('link'));
    // C5.6: the session view (PB-8) names the source as "Bluetooth" (never the display name).
    await within(screen.getByRole('main')).findAllByText('Bluetooth');
    const playbackHeading = screen.getByRole('heading', { level: 1, name: /^Playback/ });
    await waitFor(() => expect(document.title).toBe(`${playbackHeading.textContent} - motif`));
    expect(playbackHeading).toHaveFocus();

    // Unknown playback session ID shows item not-found variant
    cleanup();
    renderApp({ scenario: 'user', path: '/playback/00000000-0000-0000-0000-000000000000' });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Page not found' }),
    ).toBeInTheDocument();
    expect(screen.getByText("This playback has ended or isn't visible to you.")).toBeInTheDocument();

    // Two playbacks: the row names both, the buttons belong to the chosen one.
    cleanup();
    renderApp({ scenario: 'multi-session', path: '/speakers' });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Speakers' }),
    ).toBeInTheDocument();
    const multiPbar = await screen.findByRole('region', { name: 'Now playing' });
    expect(await within(multiPbar).findByRole('button', { name: /^Kitchen: / })).toBeInTheDocument();
    expect(within(multiPbar).getByRole('button', { name: /^Stop playback on/ })).toBeInTheDocument();

    // Empty standard vs empty admin (M7)
    cleanup();
    renderApp({ scenario: 'empty', path: '/speakers' });
    expect(await screen.findByText('No speakers yet.')).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Now playing' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Go to Pending speakers' })).not.toBeInTheDocument();

    cleanup();
    renderApp({ scenario: 'admin-empty', path: '/speakers' });
    expect(await screen.findByText('No speakers yet.')).toBeInTheDocument();
    expect(
      screen.getByText('A speaker appears here after you add it from the pending speakers.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Go to Pending speakers' })).toHaveAttribute(
      'href',
      '/admin/pending-speakers',
    );

    // A network error is told once, in the row of messages (D-277), however much could not be read.
    // The place that stays empty says so, with Retry.
    cleanup();
    renderApp({ scenario: 'network-error', path: '/speakers' });
    store.setFault('/speakers', { kind: 'network' });
    await screen.findByRole('heading', { level: 1, name: 'Speakers' });
    const missing = await within(screen.getByRole('main')).findByText('This could not be loaded.');
    await findFailure(en('errors.networkError.message'));
    expect(failures()).toHaveLength(1);

    store.setFault('/speakers', null);
    store.setFault('/playback/sessions', null);
    await user.click(within(missing.parentElement!).getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText('No speakers yet.')).toBeInTheDocument();
    await waitFor(() => expect(failures()).toHaveLength(0));

    // Forgot password link opens /recover placeholder
    cleanup();
    const recoverApp = renderApp({ scenario: 'signed-out', path: '/signin' });
    await user.click(await screen.findByRole('link', { name: 'Forgot password' }));
    const recoverHeading = await screen.findByRole('heading', {
      level: 1,
      name: 'New password',
    });
    expect(recoverApp.getLocation().pathname).toBe('/recover');
    expect(document.title).toBe('Forgot password - motif');
    expect(recoverHeading).toHaveFocus();

    // Slow-load shows SkeletonList and after 10 s shows M9 Retry warning
    cleanup();
    vi.useFakeTimers();
    store.reset('slow-load');
    render(
      <TestRouter initialEntries={['/speakers']}>
        <MotifApp />
      </TestRouter>,
    );

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    // Advance past MSW zero-delay readiness/getMe microtasks until SkeletonList mounts
    for (let i = 0; i < 10 && !screen.queryByText('Loading speakers.'); i += 1) {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(10);
      });
    }
    expect(screen.getByText('Loading speakers.')).toBeInTheDocument();
    expect(screen.queryByText('This is taking longer than expected.')).not.toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });
    expect(screen.getByText('This is taking longer than expected.')).toBeInTheDocument();
    expect(screen.getByText('The speakers have not loaded yet.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();

    // Complete delayed response cleanly
    store.setDelayMs(0);
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(50);
    });
    expect(screen.getByText('No speakers yet.')).toBeInTheDocument();
    // The shell's own delayed sessions read (12 s) completes meanwhile.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5_000);
    });
    expect(screen.getByRole('region', { name: 'Now playing' })).toBeInTheDocument();
  });

  // Verifies: FR-APP-006
  it('shows Home with its places from the first moment when they were asked for before the program ran', async () => {
    store.reset('user');
    const paths = ['/health/ready', '/me', '/playback/sessions', '/rooms', '/speaker-groups', '/speakers'];
    const answers = Object.fromEntries(paths.map((path) => [path, fetch(new URL(`/api/v1${path}`, window.location.origin))]));
    window.motifEarlyAnswers = { since: performance.now(), answers };
    await Promise.all(Object.values(answers));
    const asked: string[] = [];
    const note = ({ request }: { request: Request }) => asked.push(new URL(request.url).pathname.replace('/api/v1', ''));
    server.events.on('request:start', note);
    try {
      renderApp({ path: '/rooms' });
      await screen.findByRole('heading', { level: 1, name: 'Home' });
      // No waiting here: the page that has the heading has the places too.
      expect(screen.getByRole('main')).toHaveTextContent('Kitchen');
      expect(asked).not.toContain('/health/ready');
      expect(asked).not.toContain('/me');
      // What was asked for early may be out of date: everything is read again.
      await waitFor(() => expect(asked).toEqual(expect.arrayContaining(['/me', '/playback/sessions', '/rooms', '/speakers'])), WAIT);
    } finally {
      server.events.removeListener('request:start', note);
      delete window.motifEarlyAnswers;
    }
  });

  // Verifies: FR-APP-006
  it('renders waiting Bluetooth source without claiming Playing (FR-APP-016)', async () => {
    renderApp({ scenario: 'user', path: '/speakers' });
    await screen.findByRole('heading', { level: 1, name: 'Speakers' });

    const currentSessions = store.getState().playbackSessions;
    expect(currentSessions[0]).toBeDefined();

    // Inject waiting state via route handler override
    const { http, HttpResponse } = await import('msw');
    server.use(
      http.get('*/api/v1/playback/sessions', () =>
        HttpResponse.json({
          items: [
            {
              ...currentSessions[0]!,
              sourceStatus: 'waiting',
            },
          ],
        }),
      ),
    );

    server.use(
      http.get('*/api/v1/playback/sessions/:id', () =>
        HttpResponse.json({ ...currentSessions[0]!, sourceStatus: 'waiting' }),
      ),
    );
    // The bar leaves out the session whose page is open (PB-1), so it is read on another page.
    cleanup();
    render(
      <TestRouter initialEntries={['/speakers']}>
        <MotifApp />
      </TestRouter>,
    );

    const pbar = await screen.findByRole('region', { name: 'Now playing' });
    await waitFor(() => expect(pbar).toHaveTextContent('Waiting for a phone'));
    expect(within(pbar).queryByText('Playing')).not.toBeInTheDocument();
    await userEvent.setup().click(within(pbar).getByRole('link'));
    const h1 = await screen.findByRole('heading', { level: 1, name: /^Playback on / }, WAIT);
    const main = screen.getByRole('main');
    await waitFor(() => expect(main).toHaveTextContent('Waiting for a phone'), WAIT);
    // A member's own status may say Playing; the stage's state must not.
    const stage = h1.closest<HTMLElement>('[data-surface="pane"]')!;
    expect(within(stage).queryByText('Playing')).not.toBeInTheDocument();
  });
});

function CrashingPage(): never {
  throw new Error('render failed');
}

describe('render errors below the data router (FEAT-078)', () => {
  // Verifies: FEAT-078 (a render error shows the localized error screen with Reload, no stack trace)
  it('shows the error screen with Reload instead of the router default', async () => {
    const user = userEvent.setup();
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const reload = vi.fn();
    vi.spyOn(window, 'location', 'get').mockReturnValue({ ...window.location, reload });
    render(
      <TestRouter>
        <CrashingPage />
      </TestRouter>,
    );

    const heading = await screen.findByRole('heading', { level: 1, name: en('errors.renderError.heading') });
    expect(heading).toHaveFocus();
    expect(document.title).toBe(en('errors.renderError.heading'));
    expect(screen.getByText(en('errors.renderError.body'))).toBeInTheDocument();
    expect(screen.queryByText(/render failed/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Unexpected Application Error/)).not.toBeInTheDocument();
    expect(consoleError).toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: en('errors.renderError.reload') }));
    expect(reload).toHaveBeenCalledTimes(1);
  });
});
