import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useNavigate } from 'react-router';
import { TestRouter } from '../test/router';
import { describe, expect, it } from 'vitest';
import { ANNA_USER, MOCK_IDS, type MockScenarioName } from '../mock/scenarios';
import { LinkTokenProvider, useLinkToken } from '../session/LinkTokenContext';
import { SessionProvider, useSession } from '../session/SessionContext';
import { latestLocation, LocationTracker, mockServerLifecycle, renderMotifApp } from '../test/mockApp';

const { store } = mockServerLifecycle('user');

function renderAt(path: string, scenario: MockScenarioName) {
  return renderMotifApp(path, { scenario, track: true });
}

/** A stand-in for a C1.4/C1.5 page that ends the session after deleteMyAccount or a 401. */
function SessionEndProbe() {
  const { bootPhase, signInNotice, suppressNextOnUnauth, me, endLocalSession } = useSession();
  return (
    <div>
      <p>phase:{bootPhase}</p>
      <p>notice:{signInNotice?.kind ?? 'none'}</p>
      <p>suppressNext:{String(suppressNextOnUnauth)}</p>
      <p>me:{me?.username ?? 'none'}</p>
      <button type="button" onClick={() => endLocalSession('signed_out')}>
        end signed_out
      </button>
      <button type="button" onClick={() => endLocalSession('session_ended')}>
        end session_ended
      </button>
    </div>
  );
}

function renderProbe(path: string) {
  store.reset('user');
  return render(
    <TestRouter initialEntries={[path]}>
      <LocationTracker />
      <LinkTokenProvider>
        <SessionProvider readinessPollMs={30}>
          <SessionEndProbe />
        </SessionProvider>
      </LinkTokenProvider>
    </TestRouter>,
  );
}

/** A stand-in for a C1.4/C1.5 page that re-reads the profile after a change. */
function RefreshMeProbe() {
  const { bootPhase, me, pendingCount, signInNotice, refreshMe } = useSession();
  return (
    <div>
      <p>phase:{bootPhase}</p>
      <p>me:{me ? `${me.username}/${me.avatar ?? 'no-avatar'}/admin=${String(me.isAdmin)}` : 'none'}</p>
      <p>pending:{pendingCount}</p>
      <p>notice:{signInNotice?.kind ?? 'none'}</p>
      <button type="button" onClick={() => void refreshMe()}>
        refresh me
      </button>
    </div>
  );
}

function renderRefreshProbe() {
  store.reset('user');
  return render(
    <TestRouter initialEntries={['/profile']}>
      <LocationTracker />
      <LinkTokenProvider>
        <SessionProvider readinessPollMs={30}>
          <RefreshMeProbe />
        </SessionProvider>
      </LinkTokenProvider>
    </TestRouter>,
  );
}

/** Shows the in-memory signup token and moves between routes without a fragment. */
function LinkTokenProbe() {
  const { token } = useLinkToken('/signup');
  const navigate = useNavigate();
  return (
    <div>
      <p>token:{token ?? 'none'}</p>
      <button type="button" onClick={() => void navigate('/signin')}>
        to signin
      </button>
      <button type="button" onClick={() => void navigate('/signup')}>
        to signup
      </button>
      <button type="button" onClick={() => void navigate('/signup?step=again')}>
        stay on signup
      </button>
    </div>
  );
}

const PROBE_TOKEN = 'probe-token-0123456789-abcdefghijklmnop';

// Explicit timeout, as in AccountPages.test.tsx: each test is a multi-step integration flow
// (several full renders against the MSW mock, user-event typing), and the first one also
// pays the one-off JSDOM, React Aria and MSW warm-up. Alone they take 0.3 to 3 s; with the
// whole suite and other containers on the same machine they passed 5 s. Not a retry: a
// hung flow still fails after 20 s.
describe('C1 routing and the session-end API', { timeout: 20_000 }, () => {
  // Verifies: FR-APP-002 (C1 routes registered, ia.md sections 3.6 and 3.7)
  it.each([
    ['/profile', 'user', 'Profile', 'Profile - motif'],
    ['/profile/sessions', 'user', 'Profile', 'Sign-in sessions - motif'],
    ['/admin', 'admin', 'Administration', 'New speakers - motif'],
    ['/admin', 'admin-empty', 'Administration', 'Users - motif'],
    ['/admin/users', 'admin', 'Administration', 'Users - motif'],
    [`/admin/users/${MOCK_IDS.annaUser}`, 'admin', 'User', 'User - motif'],
    ['/admin/invitations', 'admin', 'Administration', 'Invitations - motif'],
  ] as const)('renders %s for %s', async (path, scenario, heading, title) => {
    renderAt(path, scenario);
    expect(await screen.findByRole('heading', { level: 1, name: heading })).toBeInTheDocument();
    expect(document.title).toBe(title);
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeInTheDocument();
  });

  // Verifies: FR-APP-002 (C3.8: /admin/pending-speakers is the real page, current in the administration sub-navigation)
  it('renders /admin/pending-speakers as its own page with the sub-navigation item current', async () => {
    renderAt('/admin/pending-speakers', 'admin');
    expect(await screen.findByRole('heading', { level: 1, name: 'Administration' })).toBeInTheDocument();
    const subNav = within(screen.getByRole('navigation', { name: 'Administration areas' }));
    expect(subNav.getByRole('link', { name: /^New speakers/ })).toHaveAttribute('aria-current', 'page');
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeInTheDocument();
    await waitFor(() => expect(document.title).toBe('New speakers - motif'));
  });

  // Verifies: FR-PERM-004, FR-APP-003
  it.each([
    ['/admin', 'user'],
    ['/admin/users', 'user'],
    [`/admin/users/${MOCK_IDS.lenaUser}`, 'user'],
    ['/admin/invitations', 'user'],
    ['/admin/unknown-area', 'user'],
    ['/admin/unknown-area', 'admin'],
    ['/admin/users/x/y', 'admin'],
    ['/profile/unknown', 'user'],
  ] as const)('shows the identical Page not found for %s as %s', async (path, scenario) => {
    renderAt(path, scenario);
    expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument();
    expect(screen.getByText('There is no page at this address.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Go to Home' })).toHaveAttribute('href', '/rooms');
    expect(document.title).toBe('Page not found - motif');
  });

  // Verifies: FR-APP-013, FR-APP-011 (session-end path after deleteMyAccount / current endMySession, ia.md section 7)
  it("endLocalSession('signed_out') clears the session and opens a plain /signin without ?next=", async () => {
    const user = userEvent.setup();
    renderProbe('/profile');
    expect(await screen.findByText('phase:authenticated')).toBeInTheDocument();
    expect(screen.getByText('me:Anna')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'end signed_out' }));
    await waitFor(() => expect(latestLocation().pathname).toBe('/signin'));
    expect(latestLocation().search).toBe('');
    expect(screen.getByText('phase:unauthenticated')).toBeInTheDocument();
    expect(screen.getByText('notice:none')).toBeInTheDocument();
    expect(screen.getByText('suppressNext:true')).toBeInTheDocument();
    expect(screen.getByText('me:none')).toBeInTheDocument();
  });

  // Verifies: FR-APP-004 (a page that sees 401 unauthenticated ends the session like a failed renewal)
  it("endLocalSession('session_ended') opens /signin?next=<route> with the session-ended notice", async () => {
    const user = userEvent.setup();
    renderProbe('/profile/sessions');
    expect(await screen.findByText('phase:authenticated')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'end session_ended' }));
    await waitFor(() => expect(latestLocation().pathname).toBe('/signin'));
    expect(latestLocation().search).toBe('?next=%2Fprofile%2Fsessions');
    expect(screen.getByText('phase:unauthenticated')).toBeInTheDocument();
    expect(screen.getByText('notice:session_ended')).toBeInTheDocument();
    expect(screen.getByText('me:none')).toBeInTheDocument();
  });

  // Verifies: FR-APP-002, FR-APP-003, FR-APP-011 (refreshMe re-reads getMe and updates the rights the shell shows)
  it('refreshMe updates me after a promotion and a profile change, and keeps me on a network failure', async () => {
    const user = userEvent.setup();
    renderRefreshProbe();
    expect(await screen.findByText(`me:Anna/no-avatar/admin=false`)).toBeInTheDocument();

    store.setUser({ ...ANNA_USER, avatar: 'fox', isAdmin: true });
    await user.click(screen.getByRole('button', { name: 'refresh me' }));
    expect(await screen.findByText('me:Anna/fox/admin=true')).toBeInTheDocument();
    // An administrator now also gets the pending-speaker count.
    await waitFor(() => expect(screen.queryByText('pending:0')).toBeInTheDocument());

    store.setFault('/me', { kind: 'network', once: true });
    await user.click(screen.getByRole('button', { name: 'refresh me' }));
    await waitFor(() => expect(store.getState().faults['/me']).toBeUndefined());
    expect(screen.getByText('me:Anna/fox/admin=true')).toBeInTheDocument();
    expect(screen.getByText('phase:authenticated')).toBeInTheDocument();
  });

  // Verifies: FR-APP-004, FR-OPS-008 (refreshMe routes 401 and 503 like the boot getMe)
  it('refreshMe takes the session-end path on 401 and the readiness gate on 503', async () => {
    const user = userEvent.setup();
    renderRefreshProbe();
    expect(await screen.findByText('phase:authenticated')).toBeInTheDocument();

    store.setFault('/me', { kind: 'error', code: 'database_unavailable', once: true });
    await user.click(screen.getByRole('button', { name: 'refresh me' }));
    expect(await screen.findByText('phase:not_ready')).toBeInTheDocument();
    expect(await screen.findByText('phase:authenticated')).toBeInTheDocument();

    store.setAuthState('unauthenticated');
    await user.click(screen.getByRole('button', { name: 'refresh me' }));
    expect(await screen.findByText('phase:unauthenticated')).toBeInTheDocument();
    expect(screen.getByText('me:none')).toBeInTheDocument();
    await waitFor(() =>
      expect(`${latestLocation().pathname}${latestLocation().search}`).toBe('/signin?next=%2Fprofile'),
    );
    expect(screen.getByText('notice:session_ended')).toBeInTheDocument();
  });

  // Verifies: FR-APP-004, FR-AUTH-001 (sign-in.md E9: a deep link without a session is not a session end)
  it('opens the plain /signin?next=<route> without the notice when a profile route finds no session at boot', async () => {
    renderAt('/profile', 'signed-out');
    expect(await screen.findByRole('heading', { level: 1, name: 'Sign in' })).toBeInTheDocument();
    expect(screen.queryByText('Your session has ended. Sign in again.')).not.toBeInTheDocument();
    expect(`${latestLocation().pathname}${latestLocation().search}`).toBe('/signin?next=%2Fprofile');
  });

  // Verifies: FR-APP-013, FR-APP-004 (the real sign-in page shows the notice when this tab's session ends)
  it('shows "Your session has ended. Sign in again." on /signin when a signed-in tab loses its session', async () => {
    const user = userEvent.setup();
    renderAt('/speakers', 'user');
    store.setFault('/speakers', { kind: 'network', once: true });
    expect(await screen.findByRole('heading', { level: 1, name: 'Speakers' })).toBeInTheDocument();
    const retry = await screen.findByRole('button', { name: 'Retry' });

    store.setAuthState('unauthenticated');
    await user.click(retry);
    expect(await screen.findByRole('heading', { level: 1, name: 'Sign in' })).toBeInTheDocument();
    expect(screen.getByText('Your session has ended. Sign in again.')).toBeInTheDocument();
    expect(`${latestLocation().pathname}${latestLocation().search}`).toBe('/signin?next=%2Fspeakers');
  });

  // Verifies: FR-APP-002, NFR-APP-002 (A7 titles: a trailing slash is titled like the plain path)
  it.each([
    ['/profile/', 'user', 'Profile - motif'],
    ['/profile/sessions/', 'user', 'Sign-in sessions - motif'],
    ['/admin/', 'admin', 'Administration - motif'],
    ['/admin/users/', 'admin', 'Users - motif'],
    ['/admin/invitations/', 'admin', 'Invitations - motif'],
    ['/rooms/', 'user', 'Home - motif'],
    ['/libraries/', 'user', 'Library - motif'],
  ] as const)('titles %s for %s as %s', async (path, scenario, title) => {
    renderAt(path, scenario);
    await screen.findByRole('navigation', { name: 'Main' });
    await waitFor(() => expect(document.title).toBe(title));
  });

  // Verifies: FR-APP-010, NFR-SEC-003 (S2: an unredeemed link token is discarded on leaving the link page)
  it('discards the unredeemed signup token when the user leaves /signup, and keeps it while staying', async () => {
    const user = userEvent.setup();
    render(
      <TestRouter initialEntries={[`/signup#token=${PROBE_TOKEN}`]}>
        <LinkTokenProvider>
          <LinkTokenProbe />
        </LinkTokenProvider>
      </TestRouter>,
    );
    expect(screen.getByText(`token:${PROBE_TOKEN}`)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'stay on signup' }));
    expect(screen.getByText(`token:${PROBE_TOKEN}`)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'to signin' }));
    expect(screen.getByText('token:none')).toBeInTheDocument();

    // Coming back without a fragment finds no token: it is gone from memory, not hidden.
    await user.click(screen.getByRole('button', { name: 'to signup' }));
    expect(screen.getByText('token:none')).toBeInTheDocument();
  });
});
