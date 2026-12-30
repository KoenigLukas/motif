import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { AdminUserGroupDetailPage } from './AdminUserGroupDetailPage';

const { server, store, controls } = mockServerLifecycle('user-groups-admin', {
  afterEach: () => {
    server.events.removeAllListeners();
  },
});

const live = createStreamEmitter(store);

const KIDS = MOCK_IDS.kidsUserGroup;
const GUESTS = MOCK_IDS.guestsUserGroup;

let requests: string[] = [];

function renderDetail(id: string, scenario: MockScenarioName = 'user-groups-admin') {
  store.reset(scenario);
  return renderPage(`/admin/user-groups/${id}`, {
    '/admin/user-groups/:userGroupId': <AdminUserGroupDetailPage />,
  });
}

async function heading(name: string) {
  return screen.findByRole('heading', { level: 1, name });
}

function main() {
  return within(screen.getByRole('main'));
}

function members() {
  return within(screen.getByRole('list', { name: /^Members/ }));
}

/** Opens a dialog or sheet by the button that opens it. */
async function openDialog(user: ReturnType<typeof userEvent.setup>, button: string, name: string) {
  await user.click(await main().findByRole('button', { name: button }));
  return screen.findByRole('alertdialog', { name });
}

async function openPicker(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await main().findByRole('button', { name: 'Add members' }));
  return screen.findByRole('dialog', { name: /^Add members to/ });
}

async function addViaPicker(user: ReturnType<typeof userEvent.setup>, ...names: RegExp[]) {
  const picker = await openPicker(user);
  for (const name of names) {
    await user.click(await within(picker).findByRole('checkbox', { name }));
  }
  await user.click(within(picker).getByRole('button', { name: /^Add (\d+ members|\w+)$/ }));
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
}

describe('C4.13 user group details (UD)', { timeout: 20_000 }, () => {
  beforeEach(() => {
    requests = [];
    server.events.on('request:start', ({ request }) => {
      requests.push(`${request.method} ${new URL(request.url).pathname}`);
    });
  });

  // Verifies: FR-APP-002
  it('names the group in the title of the tab, and says when it is gone', async () => {
    renderDetail(KIDS);
    await heading('Kids');
    await waitFor(() => expect(document.title).toBe('Kids - User groups - motif'));
    cleanup();
    renderDetail('00000000-0000-4000-8000-00000000dead');
    await heading('Page not found');
    await waitFor(() => expect(document.title).toBe('Page not found - motif'));
  });

  // UD-2: no scenario title.
  it('UD-2 sends nothing when the name is unchanged and compares with the values it opened with', async () => {
    const user = userEvent.setup();
    renderDetail(KIDS);
    await heading('Kids');
    await live.whenOpen();
    const dialog = await openDialog(user, 'Rename', 'Rename user group');
    // Another administrator renames the group while the dialog is open: the draft stays "Kids".
    store.permissions.findUserGroup(KIDS)!.name = 'Children';
    live.changed('userGroup', KIDS);
    await waitFor(() => expect(requests.filter((r) => r === `GET /api/v1/user-groups/${KIDS}`).length).toBe(2));
    expect(within(dialog).getByRole('textbox', { name: 'Name' })).toHaveValue('Kids');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    expect(requests.filter((entry) => entry.startsWith('PATCH'))).toEqual([]);
  });

  // UD-3: no scenario title.
  it('UD-3 names the members in the delete confirmation: many, one and none', async () => {
    const user = userEvent.setup();
    renderDetail(KIDS);
    await heading('Kids');
    let dialog = await openDialog(user, 'Delete user group', 'Delete user group Kids?');
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus();
    expect(
      within(dialog).getByText(
        'Kids will be deleted. Its 2 members stay as users. Access they have only through Kids ends. The access given to Kids is deleted.',
      ),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(requests.filter((entry) => entry.startsWith('DELETE'))).toEqual([]);

    await live.whenOpen();
    controls.deleteAccount(MOCK_IDS.bertUser);
    await waitFor(() => expect(main().getByRole('heading', { name: 'Members (1)' })).toBeInTheDocument());
    dialog = await openDialog(user, 'Delete user group', 'Delete user group Kids?');
    expect(
      within(dialog).getByText(
        'Kids will be deleted. Its 1 member stays as a user. Access they have only through Kids ends. The access given to Kids is deleted.',
      ),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    cleanup();

    renderDetail(GUESTS);
    await heading('Guests');
    dialog = await openDialog(user, 'Delete user group', 'Delete user group Guests?');
    expect(
      within(dialog).getByText(
        'Guests will be deleted. Guests has no members. The access given to Guests is deleted.',
      ),
    ).toBeInTheDocument();
  });

  describe('members editor (UD-5 to UD-8)', () => {

    // Verifies: FR-PERM-008 (Replace members)
    it('UD-6, UD-7 removes with Undo, confirms who is removed and saves the exact set', async () => {
      const user = userEvent.setup();
      renderDetail(KIDS);
      await heading('Kids');
      await user.click(members().getByRole('button', { name: 'Remove Bert from Kids' }));
      const bertRow = members().getByText('Bert').closest('li')!;
      expect(within(bertRow).getByText('Will be removed, not saved')).toBeInTheDocument();
      expect(screen.getByText('Unsaved changes: 1 removed.')).toBeInTheDocument();
      await user.click(within(bertRow).getByRole('button', { name: /^Undo/ }));
      expect(screen.queryByText('Will be removed, not saved')).not.toBeInTheDocument();
      expect(main().queryByRole('button', { name: 'Save members' })).not.toBeInTheDocument();

      await user.click(members().getByRole('button', { name: 'Remove Bert from Kids' }));
      await user.click(main().getByRole('button', { name: 'Save members' }));
      const dialog = await screen.findByRole('alertdialog', { name: 'Save members of Kids?' });
      expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus();
      expect(
        within(dialog).getByText(
          'Bert will be removed. He keeps his account and loses access he has only through Kids.',
        ),
      ).toBeInTheDocument();
      await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
      expect(screen.getByText('Unsaved changes: 1 removed.')).toBeInTheDocument();
      expect(requests.filter((entry) => entry.startsWith('PUT'))).toEqual([]);

      await user.click(main().getByRole('button', { name: 'Save members' }));
      await user.click(
        within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Save members' }),
      );
      expect(await screen.findByText('Members of Kids saved.')).toBeInTheDocument();
      expect(store.permissions.findUserGroup(KIDS)!.memberIds).toEqual([MOCK_IDS.annaUser]);
      expect(screen.getByRole('heading', { level: 2, name: 'Members (1)' })).toBeInTheDocument();
    });

    // UD-6: no scenario title.
    it('UD-6 drops an added row that is removed again and counts added and removed together', async () => {
      const user = userEvent.setup();
      renderDetail(KIDS);
      await heading('Kids');
      await addViaPicker(user, /Lena/);
      await user.click(members().getByRole('button', { name: 'Remove Anna from Kids' }));
      expect(screen.getByText('Unsaved changes: 1 added, 1 removed.')).toBeInTheDocument();
      await user.click(members().getByRole('button', { name: 'Remove Lena from Kids' }));
      expect(members().queryByText('Lena')).not.toBeInTheDocument();
      expect(screen.getByText('Unsaved changes: 1 removed.')).toBeInTheDocument();
    });

    // Verifies: FR-PERM-008 (Replace members)
    it('UD-7 reads the group again and keeps what someone else changed, naming it in the confirmation', async () => {
      const user = userEvent.setup();
      renderDetail(KIDS);
      await heading('Kids');
      await user.click(members().getByRole('button', { name: 'Remove Bert from Kids' }));
      // Another administrator adds Lena meanwhile (no event reached this screen).
      store.permissions.setUserGroupMembers(KIDS, [MOCK_IDS.annaUser, MOCK_IDS.bertUser, MOCK_IDS.lenaUser]);
      await user.click(main().getByRole('button', { name: 'Save members' }));
      const dialog = await screen.findByRole('alertdialog', { name: 'Save members of Kids?' });
      expect(within(dialog).getByText(/^Bert will be removed\./)).toBeInTheDocument();
      expect(
        within(dialog).getByText(
          'Since you opened this, Lena was added by someone else. Your changes are applied on top of that.',
        ),
      ).toBeInTheDocument();
      await user.click(within(dialog).getByRole('button', { name: 'Save members' }));
      expect(await screen.findByText('Members of Kids saved.')).toBeInTheDocument();
      expect(store.permissions.findUserGroup(KIDS)!.memberIds.sort()).toEqual(
        [MOCK_IDS.annaUser, MOCK_IDS.lenaUser].sort(),
      );
    });

    // UD-8: no scenario title.
    it('UD-8 refuses an unknown user, re-reads the users, drops it from the edits and keeps the rest', async () => {
      const user = userEvent.setup();
      renderDetail(GUESTS);
      await heading('Guests');
      await addViaPicker(user, /Anna/, /Bert/);
      store.getWorld().accountById(MOCK_IDS.bertUser); // exists now
      controls.deleteAccount(MOCK_IDS.bertUser);
      await user.click(main().getByRole('button', { name: 'Save members' }));
      const alert = await main().findByRole('alert');
      expect(alert).toHaveTextContent('A user you chose no longer exists. The list was updated.');
      expect(alert).toHaveTextContent('1 user no longer exists and was left out.');
      expect(screen.getByText('Unsaved changes: 1 added.')).toBeInTheDocument();
      expect(members().queryByText('Bert')).not.toBeInTheDocument();
      expect(members().getByText('Anna')).toBeInTheDocument();
      expect(store.permissions.findUserGroup(GUESTS)!.memberIds).toEqual([]);
    });
  });
});
