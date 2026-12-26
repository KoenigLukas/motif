import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import type { MockStore } from '../../mock/store';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage, type PageRoutes } from '../../test/mockApp';
import { ProfilePage } from '../profile/ProfilePage';
import { AdminUserDetailPage } from './AdminUserDetailPage';

const { server, store } = mockServerLifecycle('user-groups-admin', {
  afterEach: () => {
    server.events.removeAllListeners();
  },
});

const live = createStreamEmitter(store);

const ANNA = MOCK_IDS.annaUser;
const KIDS = MOCK_IDS.kidsUserGroup;
const DEFAULT = MOCK_IDS.defaultUserGroup;

const ROUTES: PageRoutes = {
  '/admin/users/:userId': <AdminUserDetailPage />,
  '/profile': <ProfilePage />,
};

/** Resets the store, applies `prepare` to it, then renders `path`. */
function renderAt(path: string, prepare?: (mock: MockStore) => void, scenario: MockScenarioName = 'user-groups-admin') {
  store.reset(scenario);
  prepare?.(store);
  return renderPage(path, ROUTES);
}

async function heading(name: string) {
  return screen.findByRole('heading', { level: 1, name });
}

function region(name: string) {
  return within(screen.getByRole('region', { name }));
}

/** What the user may use of one kind: its segment, and only the items with access where the list has that filter. */
async function effectiveList(kind: 'Speakers' | 'Rooms' | 'Speaker groups') {
  const segment = await screen.findByRole('radio', { name: kind });
  if (!(segment as HTMLInputElement).checked) await userEvent.click(segment);
  const table = await screen.findByRole('table', { name: `Access to ${kind.toLowerCase()}` });
  const filter = screen.queryByRole('checkbox', { name: 'Show only items with access' });
  if (filter) {
    // Off and on again: the filter keeps the rows it began with (GE-4).
    if ((filter as HTMLInputElement).checked) await userEvent.click(filter);
    await userEvent.click(filter);
  }
  return within(table);
}

/** The row icon of an item, by its link (ADR 0118: a room or group draws its own symbol). */
function rowIcon(name: string) {
  return screen.getByRole('link', { name }).closest('tbody')?.querySelector('[data-entity]');
}

/** One row of an effective-rights list, by the item's link. */
async function effectiveRow(kind: 'Speakers' | 'Rooms' | 'Speaker groups', name: string) {
  const link = (await effectiveList(kind)).getByRole('link', { name });
  const row = link.closest('tbody');
  if (!row) {
    throw new Error(`No row for ${name}`);
  }
  return within(row);
}

describe('C4.15 effective rights (ER)', { timeout: 30_000 }, () => {

  // Verifies: FR-PERM-003 (A group can add Manage to a direct Use grant)
  it('ER-2 lists a direct grant and a user-group source of one item, the group as a link', async () => {
    renderAt(`/admin/users/${ANNA}`);
    await heading('Anna');
    const left = await effectiveRow('Speakers', 'Living room left');
    // Anna's direct grant is Use only; Manage comes from the Kids group.
    expect(left.getByText('Can manage')).toBeInTheDocument();
    expect(await screen.findByRole('checkbox', { name: 'Can manage Living room left' })).not.toBeChecked();
    expect(left.getByText('Direct grant')).toBeInTheDocument();
    expect(left.getByRole('link', { name: 'Through user group Kids' })).toHaveAttribute(
      'href',
      `/admin/user-groups/${KIDS}`,
    );
    // The sources are joined with "and" (ER-2).
    expect(left.getByText('and')).toBeInTheDocument();
    // Each source says which right it gives, in words (D-206 `via[].use`, `via[].manage`; Q1).
    const sources = left.getAllByRole('listitem').map((entry) => entry.textContent);
    expect(sources).toContain('Direct grant (can play)');
    expect(sources).toContain('andThrough user group Kids (can play and manage)');
    const patio = await effectiveRow('Rooms', 'Patio');
    expect(patio.getByText('Direct grant')).toBeInTheDocument();
    // The row draws the room's own symbol, the one its name suggests (ADR 0118).
    expect(rowIcon('Patio')).toHaveAttribute('data-symbol', 'sun');
    // NFR-APP-001: never a raw ID.
    expect(screen.queryByText(new RegExp(KIDS))).not.toBeInTheDocument();
  });

  // Verifies: FR-PERM-008 (ER-5: the groups stand under the name; without one there is nothing)
  it('ER-5 shows no text and no empty part for a user in no group', async () => {
    renderAt(`/admin/users/${ANNA}`, (mock) => {
      for (const group of mock.permissions.userGroups) group.memberIds = group.memberIds.filter((id) => id !== ANNA);
    });
    await heading('Anna');
    expect(screen.queryByRole('region', { name: 'User groups' })).not.toBeInTheDocument();
    const line = screen.getByText(/^since /).parentElement!;
    expect(line.childElementCount).toBe(1);
    expect(line.textContent).toMatch(/^since [^.]+$/);
  });

  // Verifies: FR-PERM-003 (Grants from two groups add up)
  it('ER-2 shows the items of two user groups, each with its group as the source', async () => {
    renderAt(`/admin/users/${ANNA}`);
    await heading('Anna');
    await effectiveList('Speakers');
    await live.whenOpen();
    store.permissions.replaceDirectGrants(ANNA, 'speakers', []);
    store.permissions.replaceDirectGrants(ANNA, 'rooms', []);
    for (const group of [KIDS, DEFAULT]) {
      store.permissions.replaceUserGroupGrants(group, 'rooms', []);
      store.permissions.replaceUserGroupGrants(group, 'speakerGroups', []);
    }
    store.permissions.replaceDirectGrants(ANNA, 'speakerGroups', []);
    store.permissions.replaceUserGroupGrants(KIDS, 'speakers', [{ itemId: MOCK_IDS.kitchenSpeaker, manage: false }]);
    store.permissions.replaceUserGroupGrants(DEFAULT, 'speakers', [{ itemId: MOCK_IDS.deckSpeaker, manage: false }]);
    act(() => live.changed('rights', ANNA));
    await waitFor(async () => {
      const links = (await effectiveList('Speakers')).getAllByRole('link');
      expect(links.filter((a) => a.getAttribute('href')?.startsWith('/speakers/')).map((a) => a.textContent)).toEqual(['Deck', 'Kitchen']);
    });
    const kitchen = await effectiveRow('Speakers', 'Kitchen');
    expect(kitchen.getByRole('link', { name: 'Through user group Kids' })).toBeInTheDocument();
    const deck = await effectiveRow('Speakers', 'Deck');
    expect(deck.getByRole('link', { name: 'Through user group Default' })).toBeInTheDocument();
  });

  // Verifies: FR-PERM-003 (Overlapping grants from two groups), DR-GRP-001 (the row shows the group's chosen symbol)
  it('ER-2 shows an item granted by two user groups once, with both groups as sources', async () => {
    renderAt(`/admin/users/${ANNA}`, (mock) => {
      mock.speakerGroups.find((group) => group.id === MOCK_IDS.eveningSpeakerGroup)!.symbol = 'music';
    });
    await heading('Anna');
    const list = await effectiveList('Speaker groups');
    expect(list.getAllByRole('link', { name: 'Evening' })).toHaveLength(1);
    await waitFor(() => expect(rowIcon('Evening')).toHaveAttribute('data-symbol', 'music'));
    const evening = await effectiveRow('Speaker groups', 'Evening');
    expect(evening.getByRole('link', { name: 'Through user group Default' })).toBeInTheDocument();
    expect(evening.getByRole('link', { name: 'Through user group Kids' })).toBeInTheDocument();
    expect(evening.getByText('Can play')).toBeInTheDocument();
    expect(evening.queryByText('Can manage')).not.toBeInTheDocument();
  });

  // No scenario title: E11 (a user group source whose name the screen does not hold).
  it('E11 shows "Through a user group" for a group source that is not among the user groups shown', async () => {
    renderAt(`/admin/users/${ANNA}`, (mock) =>
      mock.permissions.setGroupsOfUser(ANNA, [{ id: DEFAULT, name: 'Default' }]),
    );
    await heading('Anna');
    await effectiveRow('Speakers', 'Living room left');
    // Anna joins Kids; only getUserRights is re-read (an event on a listed room), not getUser.
    store.permissions.setGroupsOfUser(ANNA, [
      { id: DEFAULT, name: 'Default' },
      { id: KIDS, name: 'Kids' },
    ]);
    await live.whenOpen();
    act(() => live.changed('room', MOCK_IDS.patioRoom));
    const row = await effectiveRow('Speaker groups', 'Party');
    expect(await row.findByText('Through a user group')).toBeInTheDocument();
    expect(row.queryByRole('link', { name: /Through/ })).not.toBeInTheDocument();
    expect(region('User groups').queryByRole('link', { name: 'Kids' })).not.toBeInTheDocument();
  });

  // Verifies: FR-PERM-010 (A standard user can read only their own permissions)
  it('ER-4 shows a standard user the same sources and what each gives on the profile, without user group names', async () => {
    renderAt('/profile', undefined, 'user-groups');
    const speakers = within(await screen.findByRole('list', { name: 'Speakers' }));
    // D-206: with several sources each says which right it gives; a single one has them all, so it only names itself.
    await speakers.findByText(/^Through room Kitchen$/);
    expect(speakers.getByText(/^Through room Patio \(can play\) · /)).toBeInTheDocument();
    // The names of the user's own groups stand in the head of the page; no source names one.
    const noSourceNamesAGroup = () => expect(screen.queryByText(/Through user group/)).not.toBeInTheDocument();
    expect(speakers.getAllByText(/Through a user group/).length).toBeGreaterThan(0);
    noSourceNamesAGroup();
    await userEvent.click(screen.getByRole('radio', { name: 'Rooms' }));
    // The profile's rows draw each room's own symbol too (ADR 0118).
    const patio = within(await screen.findByRole('list', { name: 'Rooms' })).getByText('Patio').closest('li');
    expect(patio?.querySelector('[data-entity="room"]')).toHaveAttribute('data-symbol', 'sun');
    noSourceNamesAGroup();
  });
});
