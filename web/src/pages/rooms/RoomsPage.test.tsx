import { screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { latestLocation, mockServerLifecycle, renderMotifApp, renderPage, WAIT } from '../../test/mockApp';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { SpeakerGroupDetailPage } from '../speaker-groups/SpeakerGroupDetailPage';
import { RoomsPage } from './RoomsPage';

const HOME = {
  '/rooms': <RoomsPage />,
  '/speaker-groups/:speakerGroupId/play?': <SpeakerGroupDetailPage />,
};

const { server, store } = mockServerLifecycle('rooms');
const live = createStreamEmitter(store);
beforeEach(() => window.localStorage.clear());

function renderHome(scenario: MockScenarioName) {
  store.reset(scenario);
  return renderPage('/rooms', HOME);
}

const list = () => screen.findByRole('list', { name: 'Places' }, WAIT);
const card = (name: string) => screen.findByRole('article', { name }, WAIT);
const names = () => screen.getAllByRole('article').map((item) => item.getAttribute('aria-label'));
const kinds = () => screen.getAllByRole('article').map((item) => item.getAttribute('data-place-card'));

async function openCreate(user: UserEvent) {
  await user.click(await screen.findByRole('button', { name: 'Create' }, WAIT));
  return (await screen.findAllByRole('menuitem')).map((item) => item.textContent);
}

/** Takes Anna's Manage on every speaker. */
function useOnlySpeakers() {
  store.permissions.replaceDirectGrants(
    MOCK_IDS.annaUser,
    'speakers',
    store.permissions.directGrantsOf(MOCK_IDS.annaUser).speakers.map(({ itemId }) => ({ itemId, manage: false })),
  );
}

describe('Home', { timeout: 20_000 }, () => {
  // Verifies: FR-APP-002, FR-ROOM-004, FR-PLAY-010
  it('lists what plays first, newest first, then rooms, speaker groups and speakers without a room', async () => {
    store.reset('speaker-groups-admin');
    const deck = store.findSpeaker(MOCK_IDS.deckSpeaker)!;
    deck.roomId = null;
    renderPage('/rooms', HOME);
    await card('Deck');
    await card('Evening');
    await card('Study');
    const playing = [...store.getPlaybackSessions()]
      .sort((a, b) => Date.parse(b.startedAt) - Date.parse(a.startedAt))
      .map(({ originName }) => originName);
    expect(playing.length).toBeGreaterThan(0);
    expect(names().slice(0, playing.length)).toEqual(playing);
    const order = ['room', 'speakerGroup', 'speaker'];
    const rest = kinds().slice(playing.length).map((kind) => order.indexOf(kind!));
    expect(new Set(rest).size).toBe(3);
    expect(rest).toEqual([...rest].sort());
    expect(within(await card('Deck')).getByRole('link', { name: 'Deck' })).toHaveAttribute('href', `/speakers/${MOCK_IDS.deckSpeaker}`);
    expect(await list()).toHaveAccessibleDescription(/^\d+ places$/);
  });

  // Verifies: FR-PLAY-001, FR-PLAY-010
  it.each([
    ['speaker group', 'Evening', `/speaker-groups/${MOCK_IDS.eveningSpeakerGroup}/play`],
    ['speaker without a room', 'Deck', `/speakers/${MOCK_IDS.deckSpeaker}/play`],
  ])('opens the play sheet of a %s', async (_kind, name, path) => {
    const user = userEvent.setup();
    store.reset('speaker-groups-admin');
    store.findSpeaker(MOCK_IDS.deckSpeaker)!.roomId = null;
    renderMotifApp('/rooms', { track: true });
    await user.click(await within(await card(name)).findByRole('button', { name: `Play here: ${name}` }, WAIT));
    expect(await screen.findByRole('dialog', undefined, WAIT)).toBeInTheDocument();
    expect(latestLocation().pathname).toBe(path);
  });

  // Verifies: FR-APP-002
  it('finds all three kinds with the one search and says when nothing matches', async () => {
    const user = userEvent.setup();
    store.reset('speaker-groups-admin');
    store.findSpeaker(MOCK_IDS.deckSpeaker)!.roomId = null;
    renderPage('/rooms', HOME);
    await card('Deck');
    await card('Party');
    const search = screen.getByRole('searchbox', { name: 'Search' });
    for (const [query, name] of [['stud', 'Study'], ['PARTY', 'Party'], ['deck', 'Deck']] as const) {
      await user.clear(search);
      await user.type(search, query);
      expect(names()).toEqual([name]);
    }
    await user.clear(search);
    await user.type(search, 'nowhere');
    expect(screen.getByRole('heading', { name: "Nothing matches 'nowhere'." })).toBeInTheDocument();
    // The field has its own small Clear; this is the one of the empty state.
    await user.click(screen.getByText('Clear search'));
    expect(names()).toContain('Study');
  });

  // Verifies: FR-APP-006
  it('shows the other places when one list fails, and that list after a retry', async () => {
    const user = userEvent.setup();
    store.reset('speaker-groups');
    // Not once: the live updates read the list again as soon as they are there.
    store.setFault('/speaker-groups', { kind: 'error', code: 'internal_error' });
    renderPage('/rooms', HOME);
    expect(await screen.findByText('The speaker groups could not be loaded.', undefined, WAIT)).toBeInTheDocument();
    await waitFor(() => expect(kinds()).toContain('room'), WAIT);
    expect(kinds()).not.toContain('speakerGroup');
    store.setFault('/speaker-groups', null);
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await card('Evening')).toBeInTheDocument();
    expect(kinds()).toContain('room');
    expect(screen.queryByText('The speaker groups could not be loaded.')).toBeNull();
  });

  // Verifies: FR-APP-002, FR-APP-006
  it('tells one failure once when no list arrives', async () => {
    store.reset('rooms');
    for (const path of ['/rooms', '/speaker-groups', '/speakers']) store.setFault(path, { kind: 'error', code: 'internal_error' });
    renderPage('/rooms', HOME);
    expect(await screen.findAllByRole('button', { name: 'Retry' }, WAIT)).toHaveLength(1);
    expect(screen.queryByRole('list', { name: 'Places' })).toBeNull();
    expect(screen.queryByText('No rooms yet.')).toBeNull();
  });

  // Verifies: FR-APP-002, FR-ROOM-001
  it('is empty with a way to the first room for an administrator', async () => {
    const user = userEvent.setup();
    store.reset('rooms-admin-empty');
    server.use(
      ...['speaker-groups', 'speakers'].map((path) => http.get(`*/api/v1/${path}`, () => HttpResponse.json({ items: [] }))),
    );
    renderPage('/rooms', HOME);
    expect(await screen.findByRole('heading', { name: 'No rooms yet.' }, WAIT)).toBeInTheDocument();
    expect(screen.queryByRole('searchbox')).toBeNull();
    expect(await openCreate(user)).toEqual(['Room', 'Speaker group']);
  });

  // Verifies: FR-APP-003 (Rights change while the page is open), FR-ROOM-005
  it('drops a room when a rights event removes its Use right', async () => {
    renderHome('rooms');
    await card('Attic');
    await live.whenOpen();
    // Not an administrator: no waiting-speaker line.
    expect(screen.queryByText(/waiting for approval/)).toBeNull();
    store.permissions.replaceDirectGrants(MOCK_IDS.annaUser, 'rooms', []);
    live.changed('rights');
    await waitFor(() => expect(screen.queryByRole('article', { name: 'Attic' })).toBeNull(), WAIT);
  });

  // Verifies: FR-APP-003 (AF-1, access gained)
  it('AF-1 adds a room when a rights event gives its Use right', async () => {
    renderHome('rooms');
    await card('Attic');
    await live.whenOpen();
    expect(screen.queryByRole('article', { name: 'Living room' })).toBeNull();
    const { rooms } = store.permissions.directGrantsOf(MOCK_IDS.annaUser);
    store.permissions.replaceDirectGrants(MOCK_IDS.annaUser, 'rooms', [...rooms, { itemId: MOCK_IDS.livingRoom, manage: false }]);
    live.changed('rights');
    expect(await card('Living room')).toBeInTheDocument();
  });

  // Verifies: FR-APP-016, FR-ROOM-004 (colour means music: it goes with the playback)
  it('puts the light of a card out when its playback ends', async () => {
    store.reset('admin');
    renderPage('/rooms', HOME, { shellLiveViews: true });
    const lit = () => screen.getAllByRole('article').filter((item) => item.hasAttribute('data-lit')).map((item) => item.getAttribute('aria-label'));
    await card('Kitchen');
    await waitFor(() => expect(lit()).toContain('Kitchen'), WAIT);
    expect(lit().length).toBeLessThan(names().length);
    await live.whenOpen();
    store.getPlaybackSessions().length = 0;
    live.changed('playbackSession');
    await waitFor(() => expect(lit()).toEqual([]), WAIT);
  });

  // Verifies: FR-DISC-002
  it('tells an administrator about speakers that wait for approval', async () => {
    renderHome('admin');
    await card('Kitchen');
    expect(await screen.findByText(/speakers? (is|are) waiting for approval/, undefined, WAIT)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Review' })).toHaveAttribute('href', '/admin/pending-speakers');
  });

  // Verifies: FR-PLAY-003, FR-GRP-006 (the warning of a group deletion arrives in the navigation state, SG-8)
  it('shows the warning of a deleted speaker group until it is dismissed', async () => {
    const user = userEvent.setup();
    store.reset('speaker-groups');
    renderPage('/rooms', HOME, {
      entries: [{
        pathname: '/rooms',
        state: { speakerGroupDeletedWarning: { title: 'Speaker group Garden was deleted.', lines: ['Deck did not confirm the stop.'] } },
      }],
    });
    expect(await screen.findByText('Speaker group Garden was deleted.', undefined, WAIT)).toBeInTheDocument();
    expect(screen.getByText('Deck did not confirm the stop.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Dismiss alert' }));
    expect(screen.queryByText('Speaker group Garden was deleted.')).toBeNull();
  });
});

describe('Create on Home', { timeout: 20_000 }, () => {
  // Verifies: FR-APP-003, FR-ROOM-005, FR-GRP-007
  it('offers an administrator both, a manager of a speaker the group, and nobody else anything', async () => {
    const user = userEvent.setup();
    const { unmount } = renderHome('admin');
    expect(await openCreate(user)).toEqual(['Room', 'Speaker group']);
    unmount();

    renderHome('speaker-groups');
    await card('Evening');
    expect(await openCreate(user)).toEqual(['Speaker group']);
    await user.keyboard('{Escape}');
    await live.whenOpen();
    useOnlySpeakers();
    live.changed('rights');
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Create' })).toBeNull(), WAIT);
  });

  // Verifies: FR-ROOM-001, DR-ROOM-001 (previews the suggested symbol and sends a chosen one)
  it('creates a room with a chosen symbol, and Cancel gives the focus back to Create', async () => {
    const user = userEvent.setup();
    renderHome('admin');
    await card('Kitchen');
    await openCreate(user);
    await user.click(screen.getByRole('menuitem', { name: 'Room' }));
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Create' })).toHaveFocus(), WAIT);

    await openCreate(user);
    await user.click(screen.getByRole('menuitem', { name: 'Room' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Create room' });
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Garage');
    expect(within(dialog).getByRole('radiogroup', { name: 'Symbol' })).toHaveAccessibleDescription('Suggested from the name: Car.');
    await user.click(within(dialog).getByRole('radio', { name: 'Tools' }));
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(store.rooms.find((room) => room.name === 'Garage')?.symbol).toBe('tools'), WAIT);
  });

  async function openGroup(user: UserEvent) {
    await card('Evening');
    await openCreate(user);
    await user.click(screen.getByRole('menuitem', { name: 'Speaker group' }));
    return screen.findByRole('alertdialog', { name: 'Create speaker group' });
  }

  // Verifies: FR-GRP-001 (A standard user creates a group from managed speakers)
  it('SG-4 offers a standard user only manageable speakers and creates with the chosen ones', async () => {
    const user = userEvent.setup();
    renderHome('speaker-groups');
    const dialog = await openGroup(user);
    const group = await within(dialog).findByRole('group', { name: 'Speakers you can manage' }, WAIT);
    // Kitchen and Living room right are Use only for Anna: not offered at all.
    expect(within(group).queryByRole('checkbox', { name: /Kitchen/ })).toBeNull();
    expect(within(group).queryByRole('checkbox', { name: /Living room right/ })).toBeNull();
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Terrace');
    await user.click(within(group).getByRole('checkbox', { name: /Deck/ }));
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'Terrace' }, WAIT)).toBeInTheDocument();
    expect(await screen.findByText('Speaker group Terrace created.')).toBeInTheDocument();
    // The response's rights show Use and Manage: the members section offers its controls.
    expect(await screen.findByRole('button', { name: 'Add speakers' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Deck' })).toBeInTheDocument();
    // The way back leads to Home.
    expect(screen.getByRole('link', { name: 'Back to Home' })).toHaveAttribute('href', '/rooms');
  });

  // Verifies: FR-GRP-001 (Missing Manage on one initial member prevents creation; nothing left to offer)
  it('SG-4 blocks the dialog only when no manageable speaker is left for a standard user', async () => {
    const user = userEvent.setup();
    renderHome('speaker-groups');
    const dialog = await openGroup(user);
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Terrace');
    await user.click(await within(dialog).findByRole('checkbox', { name: /Deck/ }, WAIT));
    useOnlySpeakers();
    store.setFault('/speaker-groups', { kind: 'error', code: 'forbidden', once: true });
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(within(dialog).queryByRole('button', { name: 'Create' })).toBeNull(), WAIT);
    expect(within(dialog).getByRole('button', { name: 'Close' })).toBeInTheDocument();
  });
});
