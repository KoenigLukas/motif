import { screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { latestLocation, mockServerLifecycle, renderPage, setupUser } from '../../test/mockApp';
import { SignInPage } from '../account/SignInPage';
import { ProfileSessionsPage } from './ProfileSessionsPage';

const { server, store } = mockServerLifecycle('two-sessions', {
  afterEach: () => {
    vi.useRealTimers();
    server.events.removeAllListeners();
  },
});

let requests: string[] = [];
async function openSessions(scenario: MockScenarioName) {
  // Sign in is routed too: ending the current session opens it, and a test checks it shows no notice.
  renderPage(
    '/profile/sessions',
    { '/profile/sessions': <ProfileSessionsPage />, '/signin': <SignInPage /> },
    { scenario, track: true },
  );
  await screen.findByRole('list', { name: 'Signed in on' });
}

function rows(): HTMLElement[] {
  return within(screen.getByRole('list', { name: 'Signed in on' })).getAllByRole('listitem');
}

describe('C1.4 the sessions pane at /profile/sessions against the MSW App API mock', { timeout: 20_000 }, () => {
  beforeEach(() => {
    requests = [];
    server.events.on('request:start', ({ request }) => {
      requests.push(`${request.method} ${new URL(request.url).pathname}`);
    });
  });

  // Verifies: FR-AUTH-016 (the address stays valid: the profile opens at its sessions pane, the heading focused)
  it('opens the profile with the focus on the heading of the sessions pane', async () => {
    await openSessions('two-sessions');
    expect(screen.getByRole('heading', { level: 1, name: 'Profile' })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('heading', { level: 2, name: 'Signed in on' })).toHaveFocus());
    expect(rows()).toHaveLength(2);
    expect(screen.queryByRole('button', { name: 'Refresh' })).not.toBeInTheDocument();
  });

  // Verifies: FR-AUTH-016, FR-AUTH-005, FR-APP-007 (PA-9: the current session signs this device out)
  it('confirms before ending the current session, then opens /signin without a notice', async () => {
    const user = setupUser();
    await openSessions('two-sessions');
    await user.click(screen.getByRole('button', { name: 'Sign out on Laptop — Firefox on Linux' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('You will be signed out on this device.')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    expect(latestLocation().pathname).toBe('/profile/sessions');

    await user.click(screen.getByRole('button', { name: 'Sign out on Laptop — Firefox on Linux' }));
    const again = await screen.findByRole('alertdialog');
    await user.click(within(again).getByRole('button', { name: 'Sign out' }));
    await waitFor(() => expect(latestLocation().pathname).toBe('/signin'));
    expect(latestLocation().search).toBe('');
    expect(screen.queryByText('Your session has ended. Sign in again.')).not.toBeInTheDocument();
  });

  // Verifies: FR-AUTH-016 (E6: a vanished or foreign session is not found, handled cleanly)
  it('says the session has already ended on not_found and refreshes the list', async () => {
    const user = setupUser();
    await openSessions('two-sessions');
    store.getWorld().endSession(MOCK_IDS.annaPhoneAuthSession);
    requests = [];
    await user.click(screen.getByRole('button', { name: 'Sign out on Phone — Safari on iOS' }));
    expect(await screen.findByText('That session has already ended.')).toBeInTheDocument();
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(requests).toContain('GET /api/v1/me/sessions');
  });

  // Verifies: FR-APP-006 (E18: failure keeps the shown state, the list is re-read)
  it('keeps the list and reports a server fault when ending a session fails', async () => {
    const user = setupUser();
    await openSessions('two-sessions');
    store.setFault(`/me/sessions/${MOCK_IDS.annaPhoneAuthSession}/end`, {
      kind: 'error',
      code: 'internal_error',
      once: true,
    });
    await user.click(screen.getByRole('button', { name: 'Sign out on Phone — Safari on iOS' }));
    expect(await screen.findByText(/Something went wrong on the server/)).toBeInTheDocument();
    expect(rows()).toHaveLength(2);
  });

  // Verifies: FR-AUTH-016 (PA-10: All others asks first, then only this device is left)
  it('signs out all others after a confirmation and leaves this device', async () => {
    const user = setupUser();
    await openSessions('two-sessions');
    await user.click(screen.getByRole('button', { name: 'Sign out all others' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('1 other device will be signed out.')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Sign out all others' }));
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(screen.getByText('No other sessions are active.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Sign out all others' })).toBeDisabled();
  });
});
