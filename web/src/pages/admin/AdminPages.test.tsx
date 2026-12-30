import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { errMessage } from '../../test/englishText';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { adminText } from './adminShared';
import { createAppIntl } from '../../i18n';
import { latestLocation, mockServerLifecycle, renderMotifApp, renderPage, setupUser, type PageRoutes } from '../../test/mockApp';
import { AdminHubPage } from './AdminHubPage';
import { AdminInvitationsPage, setupAddress } from './AdminInvitationsPage';
import { AdminPendingSpeakersPage } from './AdminPendingSpeakersPage';
import { AdminUserDetailPage } from './AdminUserDetailPage';
import { AdminUsersPage } from './AdminUsersPage';

const { server, store } = mockServerLifecycle('admin', {
  afterEach: () => {
    vi.restoreAllMocks();
    server.events.removeAllListeners();
    window.history.replaceState(null, '', '/');
    window.localStorage.clear();
    window.sessionStorage.clear();
  },
});

let requests: string[] = [];
const ROUTES: PageRoutes = {
  '/admin': <AdminHubPage />,
  '/admin/users': <AdminUsersPage />,
  '/admin/pending-speakers': <AdminPendingSpeakersPage />,
  '/admin/users/:userId': <AdminUserDetailPage />,
  '/admin/invitations': <AdminInvitationsPage />,
};

/** The administration pages under the page harness; passing a scenario resets the mock first. */
function renderAt(path: string, scenario?: MockScenarioName) {
  return renderPage(path, ROUTES, { scenario, track: true });
}

/** The whole app, for the cases whose subject is the shell (main navigation, document title). */
function renderAppAt(path: string, scenario?: MockScenarioName) {
  return renderMotifApp(path, { scenario, track: true });
}

function main() {
  return within(screen.getByRole('main'));
}

async function heading(name: string) {
  return screen.findByRole('heading', { level: 1, name });
}

const BERT_PATH = `/admin/users/${MOCK_IDS.bertUser}`;
const LENA_PATH = `/admin/users/${MOCK_IDS.lenaUser}`;

describe('C1.5 administration screens against the MSW App API mock', { timeout: 20_000 }, () => {
  beforeEach(() => {
    requests = [];
    server.events.on('request:start', ({ request }) => {
      requests.push(`${request.method} ${new URL(request.url).pathname}`);
    });
  });

  describe('/admin frame', () => {

    // Verifies: FR-APP-006, NFR-APP-002 (E15)
    it('leads /admin to Users, leaves the badge off the New speakers tab when the count fails and offers Retry on that page', async () => {
      const user = setupUser();
      store.reset('admin');
      store.setFault('/pending-speakers', { kind: 'error', code: 'internal_error' });
      renderAt('/admin');
      await heading('Administration');
      expect(latestLocation().pathname).toBe('/admin/users');
      const tabs = within(screen.getByRole('navigation', { name: 'Administration areas' }));
      expect(tabs.getByRole('link', { name: 'Users' })).toHaveAttribute('aria-current', 'page');
      expect(tabs.getByRole('link', { name: 'Invitations' })).toBeInTheDocument();

      await user.click(tabs.getByRole('link', { name: /^New speakers/ }));
      expect(await main().findByRole('alert')).toBeInTheDocument();
      expect(tabs.getByRole('link', { name: /^New speakers/ })).not.toHaveTextContent('waiting');

      store.setFault('/pending-speakers', null);
      await user.click(main().getByRole('button', { name: 'Retry' }));
      expect(await main().findByRole('heading', { name: 'Waiting' })).toBeInTheDocument();
    });
  });

  describe('/admin/users/:userId', () => {

    // Verifies: FR-PERM-012, FR-PERM-011, FR-APP-003, FR-APP-006 (PA-14)
    it('makes a standard user an administrator and removes the recovery-link row', async () => {
      const user = setupUser();
      renderAt(BERT_PATH, 'admin');
      await heading('Bert');
      expect(await main().findByRole('button', { name: 'Create a link' })).toBeInTheDocument();

      const toggle = main().getByRole('switch', { name: 'Administrator' });
      expect(toggle).not.toBeChecked();
      await user.click(toggle);

      await waitFor(() => expect(main().getByRole('switch', { name: 'Administrator' })).toBeChecked());
      expect(main().queryByRole('button', { name: 'Create a link' })).not.toBeInTheDocument();
      expect(requests).toContain(`PUT /api/v1/users/${MOCK_IDS.bertUser}/administrator`);
    });

    // Verifies: FR-PERM-012, FR-APP-006 (PA-14, E10)
    it('keeps the switch on and explains last_administrator', async () => {
      const user = setupUser();
      renderAt(LENA_PATH, 'admin');
      await heading('Lena');
      expect(main().getByText('You')).toBeInTheDocument();
      // FR-APP-003, FR-AUTH-015: no recovery link for an administrator.
      expect(main().queryByRole('button', { name: 'Create a link' })).not.toBeInTheDocument();

      await user.click(main().getByRole('switch', { name: 'Administrator' }));
      const dialog = await screen.findByRole('alertdialog', { name: 'Remove your administrator status?' });
      expect(within(dialog).getByText('You will lose access to Administration.')).toBeInTheDocument();
      await user.click(within(dialog).getByRole('button', { name: 'Remove administrator status' }));

      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
      const alert = await main().findByRole('alert');
      expect(alert).toHaveTextContent(errMessage('last_administrator'));
      expect(alert).toHaveTextContent('Code: last_administrator');
      expect(main().getByRole('switch', { name: 'Administrator' })).toBeChecked();
      expect(latestLocation().pathname).toBe(LENA_PATH);
    });

    // Verifies: FR-PERM-012, FR-APP-003, FR-PERM-001 (PA-14): demoting yourself ends admin access
    it('leaves Administration after the caller removes their own administrator status', async () => {
      const user = setupUser();
      // The shell's main navigation drops Administration: this case renders the whole app.
      renderAppAt(LENA_PATH, 'two-admins');
      await heading('Lena');

      await user.click(main().getByRole('switch', { name: 'Administrator' }));
      const dialog = await screen.findByRole('alertdialog', { name: 'Remove your administrator status?' });
      requests = [];
      await user.click(within(dialog).getByRole('button', { name: 'Remove administrator status' }));

      await waitFor(() => expect(latestLocation().pathname).toBe('/rooms'));
      expect(await screen.findByText('You are no longer an administrator.')).toBeInTheDocument();
      // D-3: the session re-reads getMe through refreshMe, not through a 403 side effect.
      expect(requests).toContain('GET /api/v1/me');
      await waitFor(() =>
        expect(
          within(screen.getByRole('navigation', { name: /main|primary|sections/i })).queryByRole('link', {
            name: /Administration/,
          }),
        ).not.toBeInTheDocument(),
      );
    });

    // Verifies: FR-APP-008, FR-APP-012, FR-AUTH-015, FR-APP-005 (PA-15): link shown once
    it('issues a one-time recovery link and discards it on Done', async () => {
      const user = setupUser();
      renderAt(BERT_PATH, 'admin');
      await heading('Bert');
      await user.click(await main().findByRole('button', { name: 'Create a link' }));

      const secret = await screen.findByTestId('one-time-secret-value');
      const link = secret.textContent ?? '';
      expect(link).toMatch(/\/recover\/link#token=.{20,}/);
      const issued = within(screen.getByRole('dialog', { name: 'New password for Bert' }));
      expect(issued.getByText(/^This recovery link is shown once\./)).toBeInTheDocument();
      expect(issued.getByText(/^Expires .* \(24 hours\)$/)).toBeInTheDocument();
      const token = new URL(link).hash.replace('#token=', '');
      expect(window.location.href).not.toContain(token);
      expect(document.title).not.toContain(token);
      expect(JSON.stringify(window.history.state ?? null)).not.toContain(token);
      expect(window.localStorage.length + window.sessionStorage.length).toBe(0);

      await user.click(issued.getByRole('button', { name: 'Copy recovery link' }));
      expect(await issued.findByText('Copied')).toBeInTheDocument();

      await user.click(issued.getByRole('button', { name: 'Done' }));
      expect(screen.queryByTestId('one-time-secret-value')).not.toBeInTheDocument();
      expect(document.body.textContent).not.toContain(token);
      expect(main().getByRole('button', { name: 'Create a link' })).toBeInTheDocument();
      // A4: Done removed itself; focus moves to the button that issues a new link.
      await waitFor(() => expect(main().getByRole('button', { name: 'Create a link' })).toHaveFocus());
    });

    // Verifies: FR-AUTH-009, FR-PERM-012, FR-APP-008 (PA-17, E10)
    it('refuses to delete the last administrator inside the dialog', async () => {
      const user = setupUser();
      renderAt(LENA_PATH, 'admin');
      await heading('Lena');
      await user.click(main().getByRole('button', { name: 'Delete Lena' }));
      const dialog = await screen.findByRole('alertdialog', { name: 'Delete account Lena?' });
      await user.click(within(dialog).getByRole('button', { name: 'Delete account' }));

      const alert = await within(dialog).findByRole('alert');
      expect(alert).toHaveTextContent(errMessage('last_administrator'));
      expect(alert).toHaveTextContent('Code: last_administrator');
      expect(latestLocation().pathname).toBe(LENA_PATH);
      expect(store.getWorld().adminCount()).toBe(1);
    });

    // Verifies: FR-PERM-004, FR-APP-003 (E9)
    it.each([
      ['unknown', '0193a5f2-7c1e-7000-8000-0000000000ff'],
      ['malformed', 'not-a-user-id'],
    ])('shows the not-found state for a %s user ID', async (_label, id) => {
      // The document title is the shell's: this case renders the whole app.
      renderAppAt(`/admin/users/${id}`, 'admin');
      await heading('Page not found');
      expect(main().getByText(errMessage('not_found'))).toBeInTheDocument();
      expect(main().getByRole('link', { name: 'Go to Users' })).toHaveAttribute('href', '/admin/users');
      await waitFor(() => expect(document.title).toBe('Page not found - motif'));
      if (_label === 'malformed') {
        expect(requests.filter((entry) => entry.includes('/users/'))).toEqual([]);
      }
    });
  });

  describe('/admin/invitations', () => {

    // Verifies: FR-APP-012 (S3): a reload never shows the link again; expired invitations lose Withdraw
    it('never shows an issued link again and shows Expired after the lifetime passes', async () => {
      const user = setupUser();
      renderAt('/admin/invitations', 'admin-empty');
      await heading('Administration');
      await user.click((await main().findAllByRole('button', { name: 'Invite' }))[0]!);
      await user.type(await screen.findByLabelText('Note (optional)'), 'for Mum');
      await user.click(screen.getByRole('button', { name: 'Create link' }));
      const token = new URL((await screen.findByTestId('one-time-secret-value')).textContent ?? '').hash;
      // The test page runs on a port of its own, where no setup page answers over plain HTTP.
      expect(screen.getByRole('dialog').textContent).not.toContain('/trust');
      cleanup();

      store.advanceTime(8 * 24 * 3_600_000);
      renderAt('/admin/invitations');
      await heading('Administration');
      const table = await screen.findByRole('list', { name: 'Invitations' });
      expect(screen.queryByTestId('one-time-secret-value')).not.toBeInTheDocument();
      expect(document.body.textContent).not.toContain(token);
      expect(within(table).getByText('for Mum')).toBeInTheDocument();
      expect(within(table).getByText(/^Expired/)).toBeInTheDocument();
      expect(within(table).queryByRole('button', { name: /^Withdraw/ })).not.toBeInTheDocument();
    });

    // Verifies: NFR-SEC-008 (the setup address is named only on the default HTTPS port)
    it.each([
      ['', 'motif.local', 'http://motif.local/trust'],
      ['', '192.168.0.245', 'http://192.168.0.245/trust'],
      ['8443', 'motif.local', null],
    ])('gives the setup address for port "%s" on %s', (port, hostname, address) => {
      expect(setupAddress({ port, hostname })).toBe(address);
    });

    // Verifies: FR-AUTH-014, FR-APP-006 (E13): redeemed or expired while the dialog was open
    it('explains invitation_invalid when the invitation expired before the revoke settled', async () => {
      const user = setupUser();
      renderAt('/admin/invitations', 'invitations');
      await heading('Administration');
      const table = await screen.findByRole('list', { name: 'Invitations' });
      await user.click(within(table).getAllByRole('button', { name: /^Withdraw invitation created / })[0]!);
      const dialog = await screen.findByRole('alertdialog', { name: 'Withdraw invitation?' });

      store.advanceTime(8 * 24 * 3_600_000);
      await user.click(within(dialog).getByRole('button', { name: 'Withdraw invitation' }));

      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
      expect(await main().findByText(adminText(createAppIntl('en'), 'invitationNotRevocable'))).toBeInTheDocument();
      await waitFor(() => expect(within(table).queryAllByText('Valid')).toHaveLength(0));
      expect(within(table).queryAllByRole('button', { name: /^Withdraw/ })).toHaveLength(0);
    });
  });
});
