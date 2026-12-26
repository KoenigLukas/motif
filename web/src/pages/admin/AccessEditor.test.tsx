import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { MOCK_IDS } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { AdminUserDetailPage } from './AdminUserDetailPage';
import { AdminUserGroupDetailPage } from './AdminUserGroupDetailPage';

const { server, store } = mockServerLifecycle('user-groups-admin', {
  afterEach: () => {
    server.events.removeAllListeners();
  },
});

const live = createStreamEmitter(store);

const KIDS = MOCK_IDS.kidsUserGroup;
const ANNA = MOCK_IDS.annaUser;

let requests: string[] = [];
let bodies: { path: string; body: unknown }[] = [];

function renderAt(path: string, prepare?: () => void) {
  store.reset('user-groups-admin');
  prepare?.();
  return renderPage(path, {
    '/admin/user-groups/:userGroupId': <AdminUserGroupDetailPage />,
    '/admin/users/:userId': <AdminUserDetailPage />,
  });
}

async function heading(name: string) {
  return screen.findByRole('heading', { level: 1, name });
}

/** One access section by the start of its heading ("Speakers (1 of 6)"), after a press on its segment. */
async function section(name: 'Speakers' | 'Rooms' | 'Speaker groups' | 'Libraries') {
  const segment = await screen.findByRole('radio', { name: new RegExp(`^${name}(,|$)`) });
  if (!(segment as HTMLInputElement).checked) await userEvent.click(segment);
  const region = await screen.findByRole('region', { name: new RegExp(`^${name} \\(`) });
  return within(region);
}

async function checkbox(name: 'Speakers' | 'Rooms' | 'Speaker groups' | 'Libraries', label: string) {
  return (await section(name)).findByRole('checkbox', { name: label });
}

/** The section's own polite status (the last one; the search field has its own before it). */
function sectionStatus(scope: ReturnType<typeof within>) {
  return scope.getAllByRole('status').at(-1);
}

function putBodies(path: string) {
  return bodies.filter((entry) => entry.path === path).map((entry) => entry.body);
}

const GROUP_SPEAKERS_PUT = `/api/v1/user-groups/${KIDS}/grants/speakers`;
const GROUP_ROOMS_PUT = `/api/v1/user-groups/${KIDS}/grants/rooms`;
const GROUP_SPEAKER_GROUPS_PUT = `/api/v1/user-groups/${KIDS}/grants/speaker-groups`;
const ANNA_LIBRARIES_PUT = `/api/v1/users/${ANNA}/grants/libraries`;

describe('C4.14 access editor (GE)', { timeout: 30_000 }, () => {
  beforeEach(() => {
    requests = [];
    bodies = [];
    server.events.on('request:start', ({ request }) => {
      const path = new URL(request.url).pathname;
      requests.push(`${request.method} ${path}`);
      if (request.method === 'PUT') {
        void request
          .clone()
          .json()
          .then((body: unknown) => bodies.push({ path, body }));
      }
    });
  });

  describe('on a user group', () => {

    // Verifies: FR-PERM-006 (Use without manage)
    it('GE-6, GE-7 grants Use: Unsaved mark, status, Save without confirmation sends the full set', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/user-groups/${KIDS}`);
      await heading('Kids');
      await user.click(await checkbox('Speakers', 'Can play Deck'));
      const speakers = await section('Speakers');
      expect(speakers.getByText('Unsaved')).toBeInTheDocument();
      expect(sectionStatus(speakers)).toHaveTextContent('Unsaved changes: 1 added.');
      expect(await checkbox('Speakers', 'Can manage Deck')).not.toBeChecked();

      await user.click(speakers.getByRole('button', { name: 'Save speaker access' }));
      expect(await screen.findByText('Access to speakers saved for user group Kids.')).toBeInTheDocument();
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
      await waitFor(() => expect(putBodies(GROUP_SPEAKERS_PUT)).toHaveLength(1));
      const body = putBodies(GROUP_SPEAKERS_PUT)[0] as { grants: { itemId: string; manage: boolean }[] };
      expect(body.grants).toHaveLength(2);
      expect(body.grants).toEqual(
        expect.arrayContaining([
          { itemId: MOCK_IDS.livingRoomLeftSpeaker, manage: true },
          { itemId: MOCK_IDS.deckSpeaker, manage: false },
        ]),
      );
      // A fresh read of the group comes before the replace (GE-7).
      const put = requests.indexOf(`PUT ${GROUP_SPEAKERS_PUT}`);
      expect(requests.slice(0, put)).toContain(`GET /api/v1/user-groups/${KIDS}`);
      await waitFor(() => expect(speakers.queryByText('Unsaved')).not.toBeInTheDocument());
      expect(await checkbox('Speakers', 'Can play Deck')).toBeChecked();
      expect(store.permissions.userGroupGrantsOf(KIDS).speakers).toHaveLength(2);
    });

    // Verifies: FR-APP-014 (Grant Manage)
    it('GE-3 checks Can play with Can manage, says when Can manage goes too, and saves Manage', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/user-groups/${KIDS}`);
      await heading('Kids');
      await user.click(await checkbox('Speakers', 'Can manage Deck'));
      expect(await checkbox('Speakers', 'Can play Deck')).toBeChecked();
      await user.click(await checkbox('Speakers', 'Can play Deck'));
      expect(await checkbox('Speakers', 'Can manage Deck')).not.toBeChecked();
      expect(sectionStatus(await section('Speakers'))).toHaveTextContent('Can manage Deck removed too.');

      await user.click(await checkbox('Rooms', 'Can manage Kitchen'));
      expect(await checkbox('Rooms', 'Can play Kitchen')).toBeChecked();
      const rooms = await section('Rooms');
      expect(sectionStatus(rooms)).toHaveTextContent('Unsaved changes: 1 changed.');
      await user.click(rooms.getByRole('button', { name: 'Save room access' }));
      expect(await screen.findByText('Access to rooms saved for user group Kids.')).toBeInTheDocument();
      await waitFor(() =>
        expect(putBodies(GROUP_ROOMS_PUT)).toEqual([{ grants: [{ itemId: MOCK_IDS.kitchenRoom, manage: true }] }]),
      );
    });

    // Verifies: FR-PERM-002 (Revoking Manage preserves Use)
    // Verifies: FR-PERM-002 (Revoking one grant)
    it('GE-7 confirms a removed and a lowered grant; Cancel sends nothing, Save sends the rest', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/user-groups/${KIDS}`);
      await heading('Kids');
      await user.click(await checkbox('Speaker groups', 'Can manage Party'));
      await user.click(await checkbox('Speaker groups', 'Can play Evening'));
      const groups = await section('Speaker groups');
      expect(sectionStatus(groups)).toHaveTextContent('Unsaved changes: 1 changed, 1 removed.');

      await user.click(groups.getByRole('button', { name: 'Save speaker group access' }));
      let dialog = await screen.findByRole('alertdialog', {
        name: 'Save access to speaker groups for user group Kids?',
      });
      expect(within(dialog).getByText(/^The members of Kids lose access to: /)).toHaveTextContent(
        /Evening \(play\)/,
      );
      expect(within(dialog).getByText(/^The members of Kids lose access to: /)).toHaveTextContent(
        /Party \(manage\)/,
      );
      expect(within(dialog).getByText('They keep access they have another way.')).toBeInTheDocument();
      expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus();

      // Verifies: FR-APP-007 (Cancel)
      await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
      expect(requests).not.toContain(`PUT ${GROUP_SPEAKER_GROUPS_PUT}`);

      await user.click(groups.getByRole('button', { name: 'Save speaker group access' }));
      dialog = await screen.findByRole('alertdialog', { name: /^Save access to speaker groups/ });
      await user.click(within(dialog).getByRole('button', { name: 'Save speaker group access' }));
      expect(await screen.findByText('Access to speaker groups saved for user group Kids.')).toBeInTheDocument();
      await waitFor(() =>
        expect(putBodies(GROUP_SPEAKER_GROUPS_PUT)).toEqual([
          { grants: [{ itemId: MOCK_IDS.partySpeakerGroup, manage: false }] },
        ]),
      );
      // Evening is revoked; the other grant stays, exactly as sent.
      expect(store.permissions.userGroupGrantsOf(KIDS).speakerGroups).toEqual([
        { itemId: MOCK_IDS.partySpeakerGroup, manage: false },
      ]);
    });

    // GE-7 (stored set moved): no scenario title.
    it('GE-7 confirms when the stored set moved meanwhile and applies the edits on top', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/user-groups/${KIDS}`);
      await heading('Kids');
      await user.click(await checkbox('Speakers', 'Can play Deck'));
      // Another administrator grants the Kitchen speaker, without an event reaching this screen.
      store.permissions.replaceUserGroupGrants(KIDS, 'speakers', [
        { itemId: MOCK_IDS.livingRoomLeftSpeaker, manage: true },
        { itemId: MOCK_IDS.kitchenSpeaker, manage: false },
      ]);
      await user.click((await section('Speakers')).getByRole('button', { name: 'Save speaker access' }));
      const dialog = await screen.findByRole('alertdialog', { name: 'Save access to speakers for user group Kids?' });
      expect(
        within(dialog).getByText(
          'Since you opened this, Kitchen was added by someone else. Your changes are applied on top of that.',
        ),
      ).toBeInTheDocument();
      await user.click(within(dialog).getByRole('button', { name: 'Save speaker access' }));
      await waitFor(() => expect(putBodies(GROUP_SPEAKERS_PUT)).toHaveLength(1));
      const body = putBodies(GROUP_SPEAKERS_PUT)[0] as { grants: unknown[] };
      expect(body.grants).toEqual(
        expect.arrayContaining([
          { itemId: MOCK_IDS.livingRoomLeftSpeaker, manage: true },
          { itemId: MOCK_IDS.kitchenSpeaker, manage: false },
          { itemId: MOCK_IDS.deckSpeaker, manage: false },
        ]),
      );
      expect(body.grants).toHaveLength(3);
    });

    // Verifies: FR-APP-003 (Rights change while the page is open)
    it('E12 keeps the edits on a live re-read and shows the changed-by-someone-else line', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/user-groups/${KIDS}`);
      await heading('Kids');
      await live.whenOpen();
      await user.click(await checkbox('Speakers', 'Can play Deck'));
      store.permissions.replaceUserGroupGrants(KIDS, 'speakers', []);
      live.changed('userGroup', KIDS);
      const speakers = await section('Speakers');
      expect(
        await speakers.findByText('This item was changed by someone else. Your changes are not saved yet.'),
      ).toBeInTheDocument();
      expect(await checkbox('Speakers', 'Can play Deck')).toBeChecked();
      expect(await checkbox('Speakers', 'Can play Living room left')).not.toBeChecked();
      expect(speakers.getByText('Unsaved')).toBeInTheDocument();
      await user.click(speakers.getByRole('button', { name: 'Show new values' }));
      await waitFor(() => expect(speakers.queryByText('Unsaved')).not.toBeInTheDocument());
      expect(await checkbox('Speakers', 'Can play Deck')).not.toBeChecked();
    });

    // E9: no scenario title.
    it('E9 shows the unknown-item refusal in the section, re-reads all three lists and the group, keeps the edits', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/user-groups/${KIDS}`);
      await heading('Kids');
      store.setFault(`/user-groups/${KIDS}/grants/speakers`, {
        kind: 'error',
        code: 'validation_failed',
        details: { fields: [{ field: '/grants/1/itemId', problem: 'unknown_item' }] },
        once: true,
      });
      await user.click(await checkbox('Speakers', 'Can play Deck'));
      requests = [];
      await user.click((await section('Speakers')).getByRole('button', { name: 'Save speaker access' }));
      const speakers = await section('Speakers');
      expect(
        await speakers.findByText(
          'An item you chose no longer exists. The list was updated. Check your changes and save again.',
        ),
      ).toBeInTheDocument();
      await waitFor(() =>
        expect(requests.slice(requests.indexOf(`PUT ${GROUP_SPEAKERS_PUT}`))).toEqual(
          expect.arrayContaining([
            'GET /api/v1/speakers',
            'GET /api/v1/rooms',
            'GET /api/v1/speaker-groups',
            `GET /api/v1/user-groups/${KIDS}`,
          ]),
        ),
      );
      expect(speakers.getByText('Unsaved')).toBeInTheDocument();
      expect(store.permissions.userGroupGrantsOf(KIDS).speakers).toHaveLength(1);
    });
  });

  describe('two kinds at once', () => {

    // Verifies: FR-APP-006, FR-PERM-002 (a failed save is never silent)
    it('names the kind in a message when its save fails while another kind is shown', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/user-groups/${KIDS}`);
      await heading('Kids');
      await user.click(await checkbox('Speakers', 'Can play Deck'));
      let answer = () => {};
      const held = new Promise<void>((resolve) => (answer = resolve));
      // Holds the save, then leaves the answer to the mock.
      server.use(http.put(`*${GROUP_SPEAKERS_PUT}`, () => held));
      store.setFault(`/user-groups/${KIDS}/grants/speakers`, { kind: 'error', code: 'internal_error', once: true });
      await user.click((await section('Speakers')).getByRole('button', { name: 'Save speaker access' }));
      await waitFor(() => expect(requests).toContain(`PUT ${GROUP_SPEAKERS_PUT}`));
      const patio = await checkbox('Rooms', 'Can play Patio');
      patio.focus();
      answer();

      const message = await screen.findByText('Access to speakers for user group Kids could not be saved.');
      expect(message.closest('[role="alert"]')).toHaveTextContent('Something went wrong on the server.');
      // The person stays where they are.
      expect(screen.getByRole('radio', { name: /^Rooms/ })).toBeChecked();
      expect(patio).toHaveFocus();

      // Back at the speakers the edit and the reason are still there; a new try takes the message away.
      const speakers = await section('Speakers');
      expect(speakers.getByRole('alert')).toHaveTextContent('Something went wrong on the server.');
      expect(speakers.getByRole('checkbox', { name: 'Can play Deck' })).toBeChecked();
      await user.click(speakers.getByRole('button', { name: 'Save speaker access' }));
      expect(await screen.findByText('Access to speakers saved for user group Kids.')).toBeInTheDocument();
      expect(screen.queryByText('Access to speakers for user group Kids could not be saved.')).not.toBeInTheDocument();
    });

    // Verifies: FR-APP-014 (each kind has its own edits and its own Save)
    it('marks every segment with edits and saves one kind without touching the other', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/user-groups/${KIDS}`);
      await heading('Kids');
      await user.click(await checkbox('Speakers', 'Can play Deck'));
      await user.click(await checkbox('Rooms', 'Can play Patio'));
      expect(screen.getByRole('radio', { name: 'Speakers, unsaved changes' })).toBeInTheDocument();
      expect(screen.getByRole('radio', { name: 'Rooms, unsaved changes' })).toBeChecked();

      await user.click((await section('Rooms')).getByRole('button', { name: 'Save room access' }));
      expect(await screen.findByText('Access to rooms saved for user group Kids.')).toBeInTheDocument();
      await waitFor(() => expect(screen.getByRole('radio', { name: 'Rooms' })).toBeChecked());
      expect(screen.getByRole('radio', { name: 'Speakers, unsaved changes' })).toBeInTheDocument();
      expect(await checkbox('Speakers', 'Can play Deck')).toBeChecked();
      expect(requests).not.toContain(`PUT ${GROUP_SPEAKERS_PUT}`);
      expect(store.permissions.userGroupGrantsOf(KIDS).speakers).toHaveLength(1);
    });
  });

  describe('on a user (direct access)', () => {

    // Verifies: FR-PERM-002 (Revoking Manage preserves Use)
    it('GE-7 confirms lowering a direct grant for the user and saves with replaceUserGrants', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/users/${ANNA}`);
      await heading('Anna');
      await user.click(await checkbox('Rooms', 'Can manage Patio'));
      expect(await checkbox('Rooms', 'Can play Patio')).toBeChecked();
      await user.click((await section('Rooms')).getByRole('button', { name: 'Save room access' }));
      const dialog = await screen.findByRole('alertdialog', { name: 'Save access to rooms for Anna?' });
      expect(within(dialog).getByText('Anna will lose access to: Patio (manage).')).toBeInTheDocument();
      expect(
        within(dialog).getByText('Access Anna has through rooms, speaker groups, libraries or user groups stays.'),
      ).toBeInTheDocument();
      await user.click(within(dialog).getByRole('button', { name: 'Save room access' }));
      expect(await screen.findByText('Access to rooms saved for Anna.')).toBeInTheDocument();
      await waitFor(() =>
        expect(putBodies(`/api/v1/users/${ANNA}/grants/rooms`)).toEqual([
          { grants: [{ itemId: MOCK_IDS.patioRoom, manage: false }] },
        ]),
      );
      const put = requests.indexOf(`PUT /api/v1/users/${ANNA}/grants/rooms`);
      expect(requests.slice(0, put)).toContain(`GET /api/v1/users/${ANNA}/rights`);
      expect(store.permissions.directGrantsOf(ANNA).rooms).toEqual([{ itemId: MOCK_IDS.patioRoom, manage: false }]);
    });

    // Verifies: FR-PERM-012 (Granting a second administrator)
    it('GE-9 swaps the editor for the administrator text and says the edits were discarded', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/users/${ANNA}`);
      await heading('Anna');
      await user.click(await checkbox('Speakers', 'Can play Deck'));
      await user.click(screen.getByRole('switch', { name: 'Administrator' }));
      expect(
        await screen.findByText(
          'Anna is an administrator and can play and manage every speaker, room, speaker group and library. There is no access to set.',
        ),
      ).toBeInTheDocument();
      expect(
        screen.getByText('Anna also has stored direct access to 2 items. It applies again if the administrator status is removed.'),
      ).toBeInTheDocument();
      expect(
        screen.getByText('Unsaved access changes were discarded because Anna is now an administrator.'),
      ).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', { name: 'Can play Deck' })).not.toBeInTheDocument();
    });
  });

  // Verifies: NFR-APP-001 (German text of the access editor)
  /** A published Music and an unpublished Podcasts library next to the world's other items. */
  let musicId = '';
  function seedLibraries() {
    const music = store.libraries.create({ name: 'Music', kind: 'server_folder', rootPath: '/srv/music', expectedMountSource: null, enabled: true });
    store.libraries.publish(music);
    store.libraries.create({ name: 'Podcasts', kind: 'server_folder', rootPath: '/srv/podcasts', expectedMountSource: null, enabled: true });
    musicId = music.id;
  }

  describe('Libraries section (GE-10)', () => {

    // Verifies: FR-PERM-002, FR-PERM-006
    it('GE-10 saves a direct Use grant of a user, and removing Can play removes Can manage', async () => {
      const user = userEvent.setup();
      renderAt(`/admin/users/${ANNA}`, seedLibraries);
      await heading('Anna');
      await user.click(await checkbox('Libraries', 'Can play Music'));
      const libraries = await section('Libraries');
      await user.click(libraries.getByRole('button', { name: 'Save library access' }));
      expect(await screen.findByText('Access to libraries saved for Anna.')).toBeInTheDocument();
      await waitFor(() => expect(putBodies(ANNA_LIBRARIES_PUT)).toEqual([{ grants: [{ itemId: musicId, manage: false }] }]));
      await user.click(await checkbox('Libraries', 'Can manage Music'));
      await user.click(await checkbox('Libraries', 'Can play Music'));
      expect(await checkbox('Libraries', 'Can manage Music')).not.toBeChecked();
      expect(sectionStatus(libraries)).toHaveTextContent('Can manage Music removed too.');
    });
  });
});
