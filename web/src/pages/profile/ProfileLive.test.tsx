import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage, type PageRoutes } from '../../test/mockApp';
import { ProfilePage } from './ProfilePage';
import { ProfileSessionsPage } from './ProfileSessionsPage';

const { server, store } = mockServerLifecycle('live', {
  afterEach: () => {
    server.events.removeAllListeners();
  },
});

let requests: string[] = [];
const live = createStreamEmitter(store);

const ME = '/api/v1/me';
const RIGHTS = `/api/v1/users/${MOCK_IDS.annaUser}/rights`;
const SESSIONS = '/api/v1/me/sessions';

const ROUTES: PageRoutes = {
  '/profile': <ProfilePage />,
  '/profile/sessions': <ProfileSessionsPage />,
};

function renderAt(path: string, scenario: MockScenarioName = 'live') {
  store.reset(scenario);
  return renderPage(path, ROUTES);
}

const SHELL_READS = new Set(['/api/v1/playback/sessions', '/api/v1/pending-speakers']);
const reads = () =>
  requests
    .filter((entry) => entry.startsWith('GET'))
    .map((e) => e.slice(4))
    .filter((path) => !SHELL_READS.has(path));

async function settle(ms = 150) {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, ms));
  });
}

describe('C2.7 /profile and its sessions pane follow events', { timeout: 20_000 }, () => {
  beforeEach(() => {
    requests = [];
    server.events.on('request:start', ({ request }) => {
      requests.push(`${request.method} ${new URL(request.url).pathname}`);
    });
  });
  async function openProfile() {
    renderAt('/profile');
    await screen.findByRole('heading', { level: 2, name: 'Anna' });
    await screen.findByRole('heading', { level: 2, name: 'You may use' });
    await waitFor(() => expect(reads()).toContain(RIGHTS));
    await live.whenOpen();
    await settle();
    requests = [];
  }

  // Verifies: FR-APP-003 (Rights change while the page is open: P2, P6 on the delete dialog)
  it('keeps the delete dialog and its password when the user becomes an administrator', async () => {
    await openProfile();
    const user = userEvent.setup({ delay: null });
    await user.click(screen.getByRole('button', { name: 'Delete my account' }));
    const dialog = await screen.findByRole('alertdialog');
    const field = within(dialog).getByLabelText(/Current password/) as HTMLInputElement;
    await user.type(field, 'typed-secret');
    expect(field).toHaveFocus();
    store.getWorld().accountById(MOCK_IDS.annaUser)!.isAdmin = true;
    act(() => live.changed('rights', MOCK_IDS.annaUser));
    await waitFor(() =>
      expect(within(screen.getByRole('alertdialog')).getByText('You do not have permission to do that.')).toBeInTheDocument(),
    );
    const kept = screen.getByRole('alertdialog');
    // P1, P2: the same dialog and input element, with its value, caret and focus (no re-mount).
    expect(kept).toBe(dialog);
    expect(within(kept).getByLabelText(/Current password/)).toBe(field);
    expect(field).toHaveValue('typed-secret');
    expect(field).toHaveFocus();
    expect(field.selectionStart).toBe('typed-secret'.length);
    expect(within(kept).queryByRole('button', { name: 'Delete my account' })).toBeNull();
    await user.click(within(kept).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'Profile' })).toHaveFocus());
  });

  // Verifies: CON-APP-002 (a picture changed elsewhere shows at once; nothing is left unsaved)
  it('shows the picture another device saved', async () => {
    await openProfile();
    expect(screen.getByRole('button', { name: /Dog/ })).toHaveAttribute('aria-pressed', 'false');
    store.getWorld().accountById(MOCK_IDS.annaUser)!.avatar = 'dog';
    act(() => live.changed('user', MOCK_IDS.annaUser));
    await waitFor(() => expect(screen.getByRole('button', { name: /Dog/ })).toHaveAttribute('aria-pressed', 'true'));
    expect(screen.getByRole('button', { name: /Cat/ })).toHaveAttribute('aria-pressed', 'false');
  });

  describe('/profile/sessions', () => {
    const sessionRowCount = () => within(screen.getByRole('list', { name: 'Signed in on' })).getAllByRole('listitem').length;

    async function openSessions() {
      renderAt('/profile/sessions');
      await screen.findByRole('list', { name: 'Signed in on' });
      await live.whenOpen();
      await settle();
      requests = [];
    }

    // Verifies: CON-APP-002 (a changed sessionCount in the getMe answer re-reads listMySessions)
    it('re-reads the sessions when the getMe answer shows a changed sessionCount', async () => {
      await openSessions();
      expect(sessionRowCount()).toBeGreaterThan(0);
      const before = sessionRowCount();
      store.getWorld().createSession(MOCK_IDS.annaUser, 'Tablet X');
      act(() => live.changed('user', MOCK_IDS.annaUser));
      await waitFor(() =>
        expect(sessionRowCount()).toBe(before + 1),
      );
      expect(reads()).toEqual(expect.arrayContaining([ME, SESSIONS]));
      expect(document.querySelector('[aria-busy="true"]')).toBeNull();
    });

    // Verifies: CON-APP-002 (unchanged sessionCount: getMe only)
    it('does not re-read the sessions when sessionCount is unchanged', async () => {
      await openSessions();
      act(() => live.changed('user', MOCK_IDS.annaUser));
      await waitFor(() => expect(reads()).toContain(ME));
      await settle();
      expect(reads()).not.toContain(SESSIONS);
    });
  });
});
