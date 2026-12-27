import { act, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { MOCK_IDS } from '../../mock/scenarios';
import { latestLocation, mockServerLifecycle, renderPage, type PageRoutes } from '../../test/mockApp';
import { AdminInvitationsPage } from './AdminInvitationsPage';
import { AdminUserDetailPage } from './AdminUserDetailPage';
import { AdminUsersPage } from './AdminUsersPage';

const { server, store } = mockServerLifecycle('live-admin', {
  afterEach: () => {
    server.events.removeAllListeners();
  },
});

let requests: string[] = [];
const live = createStreamEmitter(store);

const API = '/api/v1';
const BERT = MOCK_IDS.bertUser;
const BERT_PATH = `/admin/users/${BERT}`;
const NOT_FOUND_TEXT = 'That item does not exist or you cannot see it.';

const ROUTES: PageRoutes = {
  '/admin/users': <AdminUsersPage />,
  '/admin/users/:userId': <AdminUserDetailPage />,
  '/admin/invitations': <AdminInvitationsPage />,
};

function renderAt(path: string, shellLiveViews = false) {
  return renderPage(path, ROUTES, { scenario: 'live-admin', track: true, shellLiveViews });
}

/** GET paths of the page's own reads: the shell's views (getMe, playback sessions, pending count) are left out. */
const SHELL_READS = new Set([`${API}/me`, `${API}/playback/sessions`, `${API}/pending-speakers`,
  // The household-hue provider (CV.6) reads rooms and speaker groups for the shell.
  `${API}/rooms`, `${API}/speaker-groups`]);
const allReads = () => requests.filter((entry) => entry.startsWith('GET')).map((e) => e.slice(4));
const reads = () => allReads().filter((path) => !SHELL_READS.has(path));

async function settle(ms = 150) {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, ms));
  });
}

/** Opens the screen, waits for its first reads to finish and forgets them. */
async function open(path: string, heading: string, shellLiveViews = false) {
  renderAt(path, shellLiveViews);
  await screen.findByRole('heading', { level: 1, name: heading });
  await live.whenOpen();
  // Wait for the first reads to be over, not for a fixed time: a busy machine can still be reading after
  // 400 ms, and such a read would then be counted as the page's answer to the test's first event.
  for (let seen = -1; seen !== requests.length || requests.length === 0; ) {
    seen = requests.length;
    await settle(400);
  }
  requests = [];
}

function expectSilent() {
  expect(document.querySelector('[aria-busy="true"]')).toBeNull();
  for (const region of document.querySelectorAll('[role="alert"], [role="status"], [aria-live]')) {
    // The Permissions section keeps its first-load status (ER-1 wireframe); a re-read does not change it.
    if (region.textContent === 'Permissions loaded.') continue;
    expect(region.textContent).toBe('');
  }
}

describe('C2.7 administration screens follow events', { timeout: 25_000 }, () => {
  beforeEach(() => {
    requests = [];
    server.events.on('request:start', ({ request }) => {
      requests.push(`${request.method} ${new URL(request.url).pathname}`);
    });
  });
  describe('/admin/users (frame)', () => {
    // Verifies: CON-APP-002 (the tab's count follows pendingSpeaker events through the shell's
    // view; the frame registers no read of its own, so there is a single listPendingSpeakers)
    it('updates the count on the New speakers tab from the shell on a pendingSpeaker event and on resync', async () => {
      // The count reaches the tab through the shell's pending-speaker view (ShellLiveViews).
      await open('/admin/users', 'Administration', true);
      const tab = () => screen.getByRole('link', { name: /^New speakers/ });
      expect(tab()).toHaveTextContent('1 waiting');
      const pending = (store as unknown as { pendingSpeakers: { id: string }[] }).pendingSpeakers;
      pending.push({ ...structuredClone(pending[0]!), id: MOCK_IDS.pendingPatio });
      act(() => live.changed('pendingSpeaker', MOCK_IDS.pendingPatio));
      await waitFor(() => expect(tab()).toHaveTextContent('2 waiting'));
      expect(allReads().filter((path) => path === `${API}/pending-speakers`)).toHaveLength(1);
      expectSilent();
      await settle(1100);
      pending.pop();
      await act(async () => live.resync());
      await waitFor(() => expect(tab()).toHaveTextContent('1 waiting'));
    });
  });

  describe('/admin/users', () => {

    // Verifies: FR-APP-003 (a deleted row is dropped; N6 focus goes to a surviving sibling)
    it('drops a deleted row and moves focus from it to a surviving row (N6, P7)', async () => {
      await open('/admin/users', 'Administration');
      const lenaLink = screen.getByRole('link', { name: /^Lena/ });
      const bertLink = screen.getByRole('link', { name: /^Bert/ });
      act(() => bertLink.focus());
      store.getWorld().deleteAccount(BERT);
      act(() => live.deleted('user', BERT));
      await waitFor(() => expect(screen.queryByRole('link', { name: /^Bert/ })).toBeNull());
      await waitFor(() => expect(document.activeElement).not.toBe(document.body));
      // The same DOM node of an unaffected row is kept (P7).
      expect(screen.getByRole('link', { name: /^Lena/ })).toBe(lenaLink);
      expect(document.activeElement).toHaveAccessibleName(/^(Anna|Lena)/);
    });
  });

  describe('/admin/users/:userId', () => {

    // Verifies: FR-APP-003, FR-PERM-004 (LU-16, N7: deleted viewed user shown in place, no redirect)
    it('shows Page not found in place with a link to Users when the viewed user is deleted', async () => {
      await open(BERT_PATH, 'Bert');
      store.getWorld().deleteAccount(BERT);
      act(() => live.deleted('user', BERT));
      expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument();
      expect(screen.getByText(NOT_FOUND_TEXT)).toBeInTheDocument();
      const link = screen.getByRole('link', { name: 'Go to Users' });
      expect(link).toHaveAttribute('href', '/admin/users');
      expect(latestLocation().pathname).toBe(BERT_PATH);
    });
  });

  describe('/admin/invitations', () => {

    // Verifies: FR-APP-012, CON-APP-002 (N5, P4: the one-time link dialog is never cleared or re-read)
    it('keeps the one-time link dialog through an invitation event and a resync', async () => {
      await open('/admin/invitations', 'Administration');
      const user = userEvent.setup({ delay: null });
      await user.click(screen.getAllByRole('button', { name: 'Invite' })[0]!);
      await user.click(await screen.findByRole('button', { name: 'Create link' }));
      await screen.findByRole('heading', { level: 2, name: 'Invitation issued' });
      const panelText = () => screen.getByRole('dialog', { name: 'Invitation issued' }).textContent;
      const before = panelText();
      await settle(1100);
      requests = [];
      act(() => live.changed('invitation', MOCK_IDS.validInvitation));
      await waitFor(() => expect(reads()).toEqual([`${API}/invitations`]));
      await settle(1100);
      await act(async () => live.resync());
      await settle(300);
      expect(screen.getByRole('heading', { level: 2, name: 'Invitation issued' })).toBeInTheDocument();
      expect(panelText()).toBe(before);
      expect(requests.filter((entry) => entry.startsWith('POST'))).toEqual([]);
    });
  });
});
