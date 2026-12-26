import { cleanup, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { AdminUserGroupsPage } from './AdminUserGroupsPage';

const { server, store } = mockServerLifecycle('user-groups-admin');

function renderList(scenario: MockScenarioName = 'user-groups-admin', path = '/admin/user-groups') {
  store.reset(scenario);
  return renderPage(path, { '/admin/user-groups': <AdminUserGroupsPage /> });
}

async function list() {
  return screen.findByRole('list', { name: 'User groups' });
}

function rows(groups: HTMLElement): HTMLElement[] {
  return within(groups).getAllByRole('listitem');
}

async function openCreate(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole('button', { name: 'New group' }));
  return screen.findByRole('alertdialog', { name: 'New user group' });
}

describe('C4.13 user group list (UL)', { timeout: 20_000 }, () => {

  // Verifies: FR-PERM-008 (members of every group from one read of the users)
  it('UL-2 shows the members of each group by name and face without a request per group', async () => {
    const seen: string[] = [];
    server.events.on('request:start', ({ request }) => {
      seen.push(new URL(request.url).pathname);
    });
    renderList();
    const kids = (await within(await list()).findByText('Anna, Bert')).closest('li')!;
    expect(within(kids).getByRole('link', { name: /^Kids/ })).toHaveAttribute('href', `/admin/user-groups/${MOCK_IDS.kidsUserGroup}`);
    expect(kids.querySelectorAll('[data-avatar-key]')).toHaveLength(2);
    expect(within(await list()).getByText('Guests').closest('li')).toHaveTextContent('No members');
    expect(seen.filter((path) => path.endsWith('/users'))).toHaveLength(1);
    expect(seen.filter((path) => path.includes('/user-groups/'))).toEqual([]);
    server.events.removeAllListeners();
  });

  // UL-3: no scenario title.
  it('UL-3 filters by name, shows the count and keeps the text over a no-match state', async () => {
    const user = userEvent.setup();
    renderList();
    // Few groups are seen at once; the search comes with the sixth.
    await list();
    expect(screen.queryByRole('searchbox')).toBeNull();
    ['Cellar', 'Neighbours', 'Office'].forEach((name, index) => {
      store.permissions.addUserGroup(`0193a5f2-7c1e-7000-8000-00000000020${index}`, name);
    });
    cleanup();
    renderPage('/admin/user-groups', { '/admin/user-groups': <AdminUserGroupsPage /> });
    await list();
    const search = screen.getByRole('searchbox', { name: 'Search user groups' });
    await user.type(search, 'KID');
    expect(rows(await list())).toHaveLength(1);
    expect(await screen.findByText('1 of 6 user groups shown.')).toBeInTheDocument();
    await user.clear(search);
    await user.type(search, 'xyz');
    expect(await screen.findByText("No user group matches 'xyz'.")).toBeInTheDocument();
    expect(search).toHaveValue('xyz');
    await user.click(screen.getAllByRole('button', { name: 'Clear search' }).at(-1)!);
    expect(search).toHaveValue('');
    expect(rows(await list())).toHaveLength(6);
  });

  // UL-5, E1: no scenario title.
  it('UL-5 refuses a blank or too long name in the browser and keeps the text', async () => {
    const user = userEvent.setup();
    renderList();
    await list();
    const dialog = await openCreate(user);
    const field = within(dialog).getByRole('textbox', { name: 'Name' });
    await user.type(field, '   ');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await within(dialog).findByText('Enter a name.')).toBeInTheDocument();
    expect(field).toHaveFocus();
    await user.clear(field);
    await user.type(field, 'x'.repeat(101));
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await within(dialog).findByText('Use at most 100 characters.')).toBeInTheDocument();
    expect(field).toHaveValue('x'.repeat(101));
  });
});
