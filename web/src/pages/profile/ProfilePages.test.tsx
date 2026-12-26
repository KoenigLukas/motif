import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { MOCK_IDS, MOCK_TEST_PASSWORDS, type MockScenarioName } from '../../mock/scenarios';
import { latestLocation, mockServerLifecycle, renderMotifApp, renderPage, setupUser } from '../../test/mockApp';
import { ProfilePage } from './ProfilePage';

const { server, store } = mockServerLifecycle('profile-rights', {
  afterEach: () => {
    vi.useRealTimers();
    server.events.removeAllListeners();
  },
});

let requests: string[] = [];
function renderAt(path: string, scenario: MockScenarioName) {
  return renderPage(path, { '/profile': <ProfilePage /> }, { scenario, track: true });
}

async function typeInto(user: UserEvent, label: RegExp, value: string) {
  const field = screen.getByLabelText(label);
  await user.clear(field);
  await user.type(field, value);
}

async function openProfile(scenario: MockScenarioName) {
  renderAt('/profile', scenario);
  await screen.findByRole('heading', { level: 2, name: /^(Anna|Lena)$/ });
}

/** The key of the face in the head of the page. */
const headFace = () =>
  screen.getByRole('region', { name: /^(Anna|Lena)$/ }).querySelector('[data-avatar-key]')?.getAttribute('data-avatar-key');

const NEW_PASSWORD = 'anna-new-pass-9';

/** Opens the password dialog from its row; the fields and Change password are in the returned dialog. */
async function openPasswordDialog(user: UserEvent) {
  await user.click(await screen.findByRole('button', { name: 'Change password' }));
  return screen.findByRole('dialog', { name: 'Change password' });
}

describe('C1.4 /profile against the MSW App API mock', { timeout: 20_000 }, () => {
  beforeEach(() => {
    requests = [];
    server.events.on('request:start', ({ request }) => {
      requests.push(`${request.method} ${new URL(request.url).pathname}`);
    });
  });

  describe('picture', () => {
    // Verifies: FR-APP-006 (a tap saves at once)
    it('saves a tapped face at once', async () => {
      const user = setupUser();
      await openProfile('profile-rights');
      await user.click(await screen.findByRole('button', { name: /Owl/ }));
      await waitFor(() => expect(store.getWorld().accountById(MOCK_IDS.annaUser)!.avatar).toBe('owl'));
      await waitFor(() => expect(screen.getByRole('button', { name: /Owl/ })).toHaveAttribute('aria-pressed', 'true'));
      expect(requests.filter((entry) => entry === 'PATCH /api/v1/me')).toHaveLength(1);
    });

    // Verifies: FR-APP-006 (E4, E18 failed save keeps the confirmed avatar)
    it('puts the old face back and says why when the save fails', async () => {
      const user = setupUser();
      await openProfile('profile-rights');
      store.setFault('/me', { kind: 'error', code: 'internal_error', once: true });
      await user.click(await screen.findByRole('button', { name: /Owl/ }));
      expect(
        await screen.findByText(/Something went wrong on the server/),
      ).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /Owl/ })).toHaveAttribute('aria-pressed', 'false');
      expect(screen.getByRole('button', { name: /No avatar/ })).toHaveAttribute('aria-pressed', 'true');
      expect(store.getWorld().accountById(MOCK_IDS.annaUser)!.avatar).toBeNull();
    });

    // Verifies: NFR-APP-002 (PA-3: one tab stop; arrow keys move, Enter and Space choose)
    it('moves between the faces with the arrow keys and saves only on Enter', async () => {
      const user = setupUser();
      await openProfile('profile-rights');
      const first = await screen.findByRole('button', { name: /No avatar/ });
      const faces = within(screen.getByRole('group', { name: 'Choose a picture' })).getAllByRole('button');
      const stops = () => faces.filter((face) => face.tabIndex === 0);
      expect(stops()).toEqual([first]);
      act(() => first.focus());
      await user.keyboard('{ArrowRight}{ArrowDown}');
      expect(faces[2]).toHaveFocus();
      expect(stops()).toEqual([faces[2]]);
      await user.keyboard('{ArrowLeft}{ArrowUp}{ArrowUp}');
      expect(faces.at(-1)).toHaveFocus();
      await user.keyboard('{ArrowRight}');
      expect(first).toHaveFocus();
      expect(requests).not.toContain('PATCH /api/v1/me');

      await user.keyboard('{ArrowRight}{Enter}');
      await waitFor(() => expect(faces[1]).toHaveAttribute('aria-pressed', 'true'));
      expect(await screen.findByText('Picture saved.')).toBeInTheDocument();
      // Outside the group the chosen face is the tab stop again.
      await user.keyboard('{ArrowRight}');
      await user.tab();
      expect(stops()).toEqual([faces[1]]);
    });

    // Verifies: FR-APP-006 (a tap between the end of a save and the next picture of the page is saved too)
    it('saves a tap that comes when the save has ended but the page does not show it yet', async () => {
      await openProfile('profile-rights');
      const rabbit = await screen.findByRole('button', { name: /Rabbit/ });
      const none = screen.getByRole('button', { name: /No avatar/ });
      const avatar = () => store.getWorld().accountById(MOCK_IDS.annaUser)!.avatar;
      let answer = () => {};
      const held = new Promise<void>((resolve) => (answer = resolve));
      server.use(http.patch('*/api/v1/me', () => held, { once: true }));
      fireEvent.click(rabbit);
      expect(await screen.findByText('Saving picture.')).toBeInTheDocument();
      await act(async () => {
        // Nothing renders inside act: the page still says "saving" long after the answer.
        answer();
        await new Promise((resolve) => setTimeout(resolve, 500));
        expect(avatar()).toBe('rabbit');
        fireEvent.click(none);
      });
      await waitFor(() => expect(avatar()).toBeNull());
      await waitFor(() => expect(none).toHaveAttribute('aria-pressed', 'true'));
      await waitFor(() => expect(screen.queryByText('Saving picture.')).not.toBeInTheDocument());
    });

    // Verifies: FR-APP-006 (the last of several quick taps is the picture)
    it('sends the last face tapped while a save was running', async () => {
      const user = setupUser();
      await openProfile('profile-rights');
      let answer = () => {};
      const held = new Promise<void>((resolve) => (answer = resolve));
      server.use(http.patch('*/api/v1/me', () => held, { once: true }));
      await user.click(await screen.findByRole('button', { name: /Owl/ }));
      await user.click(screen.getByRole('button', { name: /Frog/ }));
      await user.click(screen.getByRole('button', { name: /Rabbit/ }));
      // The head shows it before the answer too (ADR 0145).
      expect(headFace()).toBe('rabbit');
      expect(screen.getByRole('button', { name: /Rabbit/ })).toHaveAttribute('aria-pressed', 'true');
      answer();
      await waitFor(() => expect(store.getWorld().accountById(MOCK_IDS.annaUser)!.avatar).toBe('rabbit'));
      expect(await screen.findAllByText('Picture saved.')).toHaveLength(1);
      expect(screen.getByRole('button', { name: /Rabbit/ })).toHaveAttribute('aria-pressed', 'true');
      expect(requests.filter((entry) => entry === 'PATCH /api/v1/me')).toHaveLength(2);
    });
  });

  describe('this device', () => {
    // Verifies: NFR-SEC-008 (the setup page is a page of the server, reached by a plain link)
    it('links to the setup page that removes the browser warning', async () => {
      server.use(
        http.head('*/trust/motif.crt', () => new HttpResponse(null, { headers: { 'Content-Type': 'application/x-x509-ca-cert' } })),
      );
      await openProfile('profile-rights');
      const pane = await screen.findByRole('region', { name: 'This device' });
      expect(within(pane).getByRole('link', { name: 'Show the steps' })).toHaveAttribute('href', '/trust');
    });
  });

  describe('change password', () => {

    // Verifies: FR-AUTH-010, NFR-APP-001 (E1: nothing is sent, focus on the first invalid field)
    it('checks the policy and the repeat before sending and focuses the first problem', async () => {
      const user = setupUser();
      await openProfile('profile-rights');
      const password = await openPasswordDialog(user);
      await typeInto(user, /^New password/, 'short');
      await typeInto(user, /^Confirm new password/, 'different');
      requests = [];
      await user.click(within(password).getByRole('button', { name: 'Change password' }));

      expect(await screen.findByText('3 problems need attention.')).toBeInTheDocument();
      expect(screen.getByText('Enter your current password.')).toBeInTheDocument();
      expect(
        screen.getAllByText('The password must have at least 8 characters and no spaces.')[0],
      ).toBeInTheDocument();
      expect(screen.getByText('The passwords do not match.')).toBeInTheDocument();
      expect(screen.getByLabelText(/^Current password/)).toHaveFocus();
      expect(requests.filter((entry) => entry.endsWith('/me/password'))).toEqual([]);
    });

    // Verifies: FR-APP-011, FR-AUTH-007 (E2: wrong_password is not a sign-out)
    it('shows wrong_password at Current password, clears the fields and stays signed in', async () => {
      const user = setupUser();
      await openProfile('profile-rights');
      const password = await openPasswordDialog(user);
      await typeInto(user, /^Current password/, 'not-the-password');
      await typeInto(user, /^New password/, NEW_PASSWORD);
      await typeInto(user, /^Confirm new password/, NEW_PASSWORD);
      await user.click(within(password).getByRole('button', { name: 'Change password' }));

      expect(await screen.findByText('The current password is not correct.')).toBeInTheDocument();
      expect(screen.getByText('Enter your current password again.')).toBeInTheDocument();
      expect(screen.getByLabelText(/^Current password/)).toHaveFocus();
      expect(screen.getByLabelText(/^Current password/)).toHaveValue('');
      expect(screen.getByLabelText(/^New password/)).toHaveValue('');
      expect(latestLocation().pathname).toBe('/profile');
      expect(password).toBeInTheDocument();

      // Verifies: NFR-AUTH-005 (the sixth attempt after five failures is paused for the password card and the delete dialog)
      for (let attempt = 2; attempt <= 6; attempt += 1) {
        await typeInto(user, /^Current password/, 'not-the-password');
        await typeInto(user, /^New password/, NEW_PASSWORD);
        await typeInto(user, /^Confirm new password/, NEW_PASSWORD);
        await user.click(within(password).getByRole('button', { name: 'Change password' }));
        await waitFor(() => expect(requests.filter((r) => r.startsWith('POST') && r.endsWith('/me/password'))).toHaveLength(attempt));
      }
      expect(await screen.findByText(/Too many failed attempts\. Try again in \d+ seconds?\./)).toBeInTheDocument();
      expect(within(password).getByRole('button', { name: 'Change password' })).toBeDisabled();
      await user.click(within(password).getByRole('button', { name: 'Cancel' }));
      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());

      await user.click(screen.getByRole('button', { name: 'Delete my account' }));
      const dialog = await screen.findByRole('alertdialog');
      // The dialog learns of the shared pause from its own first answer.
      await user.type(within(dialog).getByLabelText(/^Current password/), 'not-the-password');
      // Only the countdown clock is faked, so the pause can run out without waiting.
      vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
      try {
        await user.click(within(dialog).getByRole('button', { name: 'Delete my account' }));
        expect(await within(dialog).findByText(/Too many failed attempts\./)).toBeInTheDocument();
        const confirmButton = within(dialog).getByRole('button', { name: 'Delete my account' });
        expect(confirmButton).toBeDisabled();
        const pauseAlert = within(dialog).getByText(/Too many failed attempts\./).closest('[id]');
        expect(confirmButton).toHaveAttribute('aria-describedby', pauseAlert?.id);
        expect(within(dialog).getByText(/\d+ seconds? left\./)).toBeInTheDocument();
        await act(async () => {
          await vi.advanceTimersByTimeAsync(300_000);
        });
        expect(within(dialog).getByTestId('retry-announcement')).toHaveTextContent('You can try again now.');
        expect(within(dialog).getByRole('button', { name: 'Delete my account' })).toBeEnabled();
        expect(within(dialog).getByRole('button', { name: 'Delete my account' })).not.toHaveAttribute('aria-describedby');
      } finally {
        vi.useRealTimers();
      }
    });
  });

  describe('a pause after too many wrong passwords', () => {

    // Verifies: NFR-AUTH-005 (E19: disabled until zero, also in a dialog closed and opened again)
    it.each([
      { row: 'Change password', path: '/me/password', role: 'dialog' },
      { row: 'Delete my account', path: '/me/delete', role: 'alertdialog' },
    ])('outlives closing the dialog "$row"', async ({ row, path, role }) => {
      const user = setupUser();
      await openProfile('profile-rights');
      store.setFault(path, { kind: 'error', code: 'throttled', details: { retryAfterSeconds: 60 }, once: true });
      await user.click(await screen.findByRole('button', { name: row }));
      let dialog = await screen.findByRole(role);
      await typeInto(user, /^Current password/, 'not-the-password');
      if (role === 'dialog') {
        await typeInto(user, /^New password/, NEW_PASSWORD);
        await typeInto(user, /^Confirm new password/, NEW_PASSWORD);
      }
      vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
      await user.click(within(dialog).getByRole('button', { name: row }));
      expect(await within(dialog).findByText(/Too many failed attempts\./)).toBeInTheDocument();
      await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
      await waitFor(() => expect(screen.queryByRole(role)).not.toBeInTheDocument());

      await user.click(screen.getByRole('button', { name: row }));
      dialog = await screen.findByRole(role);
      expect(within(dialog).getByRole('button', { name: row })).toBeDisabled();
      expect(within(dialog).getByText(/Too many failed attempts\./)).toBeInTheDocument();
      await act(async () => {
        await vi.advanceTimersByTimeAsync(61_000);
      });
      expect(within(dialog).getByRole('button', { name: row })).toBeEnabled();
      expect(within(dialog).queryByText(/Too many failed attempts\./)).not.toBeInTheDocument();
    });
  });

  describe('self-deletion', () => {

    // Verifies: FR-APP-003 (E5: promoted to administrator after the page loaded)
    it('explains administrator_self_delete and removes the section', async () => {
      const user = setupUser();
      // The shell's navigation gains Administration: this case renders the whole app.
      renderMotifApp('/profile', { scenario: 'profile-rights', track: true });
      await screen.findByRole('heading', { level: 2, name: /^(Anna|Lena)$/ });
      await user.click(await screen.findByRole('button', { name: 'Delete my account' }));
      const dialog = await screen.findByRole('alertdialog');
      store.getWorld().accountById(MOCK_IDS.annaUser)!.isAdmin = true;
      await user.type(within(dialog).getByLabelText(/^Current password/), MOCK_TEST_PASSWORDS.anna);
      await user.click(within(dialog).getByRole('button', { name: 'Delete my account' }));
      expect(
        await screen.findByText('Administrators cannot delete their own account here.'),
      ).toBeInTheDocument();
      await waitFor(() =>
        expect(screen.queryByRole('button', { name: 'Delete my account' })).not.toBeInTheDocument(),
      );
      // D-1: the session-level Me is re-read, so the shell shows the Administration entry now.
      await waitFor(() =>
        expect(screen.getAllByRole('link', { name: /^Administration/ }).length).toBeGreaterThan(0),
      );
    });

    // Verifies: FR-APP-006, FR-AUTH-013 (E18: the answer was lost; the account may or may not exist)
    it('keeps the dialog with the error and re-reads getMe after a network failure', async () => {
      const user = setupUser();
      await openProfile('profile-rights');
      await user.click(await screen.findByRole('button', { name: 'Delete my account' }));
      const dialog = await screen.findByRole('alertdialog');
      store.setFault('/me/delete', { kind: 'network', once: true });
      await user.type(within(dialog).getByLabelText(/^Current password/), MOCK_TEST_PASSWORDS.anna);
      requests = [];
      await user.click(within(dialog).getByRole('button', { name: 'Delete my account' }));
      expect(await within(dialog).findByText("Can't reach the motif server.")).toBeInTheDocument();
      expect(within(dialog).getByLabelText(/^Current password/)).toHaveValue('');
      await waitFor(() => expect(requests).toContain('GET /api/v1/me'));
      expect(latestLocation().pathname).toBe('/profile');
      expect(store.getWorld().accountById(MOCK_IDS.annaUser)).toBeDefined();
    });
  });
});
