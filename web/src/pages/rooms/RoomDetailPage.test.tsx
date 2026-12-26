import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { components } from '../../api';
import { createAppIntl } from '../../i18n';
import { deletionDescription } from './RoomDelete';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { latestLocation, mockServerLifecycle, renderPage } from '../../test/mockApp';
import { RoomDetailPage } from './RoomDetailPage';

type Room = components['schemas']['Room'];

const { store, controls } = mockServerLifecycle('rooms');

const live = createStreamEmitter(store);

const KITCHEN = MOCK_IDS.kitchenRoom;
const PATIO = MOCK_IDS.patioRoom;
const STUDY = MOCK_IDS.studyRoom;
const ATTIC = MOCK_IDS.atticRoom;
const DECK = MOCK_IDS.deckSpeaker;

function renderDetail(scenario: MockScenarioName, path: string) {
  store.reset(scenario);
  return renderPage(path, { '/rooms/:roomId/play?': <RoomDetailPage /> }, { track: true });
}

async function heading(name: string, hidden = false) {
  return screen.findByRole('heading', { level: 1, name, hidden });
}

async function openDialog(buttonName: string) {
  const user = userEvent.setup();
  await user.click(screen.getByRole('button', { name: buttonName }));
  return { user, dialog: await screen.findByRole('alertdialog') };
}

/** Delete stands in the foot of Edit details: that dialog goes, the confirmation comes. */
async function openDelete(name: string) {
  const { user, dialog } = await openDialog('Edit details');
  await user.click(within(dialog).getByRole('button', { name: 'Delete room' }));
  return { user, dialog: await screen.findByRole('alertdialog', { name: `Delete room ${name}?` }) };
}

describe('C4.6 room details', { timeout: 20_000 }, () => {

  // Verifies: FR-ROOM-002 (Only the changed fields are sent; a rename made elsewhere is not undone)
  it('RM-8 sends only the description when the name changed elsewhere while Edit was open', async () => {
    renderDetail('rooms-manage', `/rooms/${ATTIC}`);
    await heading('Attic');
    await live.whenOpen();
    const { user, dialog } = await openDialog('Edit details');
    store.permissions.findRoom(ATTIC)!.name = 'Loft';
    live.changed('room', ATTIC);
    await heading('Loft', true);
    const description = within(dialog).getByRole('textbox', { name: 'Description' });
    await user.clear(description);
    await user.type(description, 'Cosy');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Details of Loft saved.')).toBeInTheDocument();
    expect(store.permissions.findRoom(ATTIC)?.name).toBe('Loft');
    expect(store.permissions.findRoom(ATTIC)?.description).toBe('Cosy');
  });

  // Verifies: FR-ROOM-002, DR-ROOM-001 (Edit details changes the symbol and goes back to the name's suggestion with null)
  it('changes the symbol in Edit details and goes back to the suggestion', async () => {
    renderDetail('rooms-manage', `/rooms/${ATTIC}`);
    await heading('Attic');
    const kicker = () => document.querySelector('[data-symbol]')?.getAttribute('data-symbol');
    await waitFor(() => expect(kicker()).toBe('stairs_up'));
    let { user, dialog } = await openDialog('Edit details');
    await user.click(within(dialog).getByRole('radio', { name: 'Book' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Details of Attic saved.')).toBeInTheDocument();
    expect(store.permissions.findRoom(ATTIC)?.symbol).toBe('book');
    await waitFor(() => expect(kicker()).toBe('book'));

    ({ user, dialog } = await openDialog('Edit details'));
    expect(within(dialog).getByRole('radio', { name: 'Book' })).toBeChecked();
    await user.click(within(dialog).getByRole('button', { name: 'Use the suggestion' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(store.permissions.findRoom(ATTIC)?.symbol).toBeNull());
    await waitFor(() => expect(kicker()).toBe('stairs_up'));
  });

  // Verifies: FR-ROOM-009 (Deleting a playing room says its playback stops)
  it('RM-10 words the text for the room playing and lists offline members', async () => {
    renderDetail('rooms-manage', `/rooms/${KITCHEN}`);
    await heading('Kitchen');
    const { dialog } = await openDelete('Kitchen');
    expect(
      within(dialog).getByText(
        /^Kitchen is playing\. Its playback will be stopped for all its speakers, then the room will be deleted\. 1 speaker will have no room\./,
      ),
    ).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-013 (deleting the origin of a playback on several places names the other places)
  it('names the places a playback was added to before it is stopped everywhere', async () => {
    store.reset('rooms-manage');
    const session = store.playback.sessions.find(({ id }) => id === MOCK_IDS.kitchenSession)!;
    session.members.push({ ...session.members[0]!, speaker: { id: DECK, name: 'Deck', online: true } });
    renderPage(`/rooms/${KITCHEN}`, { '/rooms/:roomId/play?': <RoomDetailPage /> }, { track: true });
    await heading('Kitchen');
    const { dialog } = await openDelete('Kitchen');
    await waitFor(() =>
      expect(dialog).toHaveAccessibleDescription(
        /^Kitchen is playing together with Patio\. The playback will be stopped everywhere, then the room will be deleted\./,
      ),
    );
  });

  // Verifies: FR-ROOM-009 (A separate speaker-group session continues)
  it('RM-10 says that a playback of another origin is not stopped, naming the group when known', () => {
    const base: Room = {
      id: PATIO,
      name: 'Patio',
      description: null,
      members: [{ id: DECK, name: 'Deck', online: true }],
      hasPlan: false,
      rights: { use: true, manage: true },
      playback: { state: 'playing', origin: { kind: 'speakerGroup', id: MOCK_IDS.eveningSpeakerGroup } },
    };
    expect(deletionDescription(createAppIntl('en'), base, 'Party')).toMatch(
      /Playback that was started on speaker group Party is not stopped\.$/,
    );
    expect(deletionDescription(createAppIntl('en'), base, null)).toMatch(
      /Playback that was started on a speaker or speaker group is not stopped\.$/,
    );
    expect(deletionDescription(createAppIntl('en'), { ...base, playback: { state: 'busy' } }, null)).toMatch(
      /Playback that was started elsewhere on its speakers is not stopped\.$/,
    );
    expect(
      deletionDescription(
        createAppIntl('en'),
        { ...base, playback: { state: 'playing', origin: { kind: 'room', id: KITCHEN } } },
        null,
      ),
    ).toMatch(/Playback that was started on another room is not stopped\.$/);
    const own: Room = {
      ...base,
      members: [{ id: DECK, name: 'Deck', online: false }],
      playback: { state: 'playing', origin: { kind: 'room', id: PATIO } },
    };
    expect(deletionDescription(createAppIntl('en'), own, null)).toMatch(
      /Deck is offline, so motif can't confirm that it stopped\.$/,
    );
  });

  // Verifies: FR-ROOM-009, NFR-ROOM-001 (A stop failure preserves the room)
  it('E10 keeps the room and the dialog when the stop fails', async () => {
    renderDetail('rooms-manage', `/rooms/${KITCHEN}`);
    await heading('Kitchen');
    controls.setRoomStopFailure(KITCHEN, true);
    const { user, dialog } = await openDelete('Kitchen');
    await user.click(within(dialog).getByRole('button', { name: 'Delete room' }));
    expect(
      await within(dialog).findByText(
        'Kitchen was not deleted. Its playback could not be stopped, so it is kept as it is. Try again.',
      ),
    ).toBeInTheDocument();
    expect(store.permissions.findRoom(KITCHEN)).toBeDefined();
    expect(screen.getByRole('heading', { level: 1, name: 'Kitchen', hidden: true })).toBeInTheDocument();
    // Retry works once the fault is gone.
    controls.setRoomStopFailure(KITCHEN, false);
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Delete room' }));
    await waitFor(() => expect(latestLocation().pathname).toBe('/rooms'));
  });

  // Verifies: FR-ROOM-002 (An open Edit dialog keeps its text over a live re-read)
  it('keeps what was typed in Edit details over a room event', async () => {
    renderDetail('rooms-manage', `/rooms/${STUDY}`);
    await heading('Study');
    await live.whenOpen();
    const { user, dialog } = await openDialog('Edit details');
    const name = within(dialog).getByRole('textbox', { name: 'Name' });
    await user.type(name, '2');
    controls.startRoomPlayback(STUDY);
    await waitFor(() => expect(screen.getByText('Playing')).toBeInTheDocument());
    expect(name).toHaveValue('Study2');
  });

  // Verifies: FR-ROOM-009, FR-APP-006 (typed changes are not lost by surprise; Cancel leads back to the pencil)
  it('asks before Delete drops what was typed in Edit details', async () => {
    renderDetail('rooms-manage', `/rooms/${STUDY}`);
    await heading('Study');
    const { user, dialog } = await openDialog('Edit details');
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), ' 2');
    await user.click(within(dialog).getByRole('button', { name: 'Delete room' }));
    const question = await screen.findByRole('alertdialog', { name: 'Leave without saving?' });
    expect(question).toHaveTextContent('Your changes to Study are not saved.');
    await user.click(within(question).getByRole('button', { name: 'Stay' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog', { name: 'Leave without saving?' })).toBeNull());
    expect(within(dialog).getByRole('textbox', { name: 'Name' })).toHaveValue('Study 2');

    await user.click(within(dialog).getByRole('button', { name: 'Delete room' }));
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Leave without saving?' })).getByRole('button', { name: 'Leave' }));
    const confirmation = await screen.findByRole('alertdialog', { name: 'Delete room Study?' });
    expect(screen.queryByRole('alertdialog', { name: 'Edit details' })).toBeNull();
    await user.click(within(confirmation).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Edit details' })).toHaveFocus());
    expect(store.permissions.findRoom(STUDY)?.name).toBe('Study');
  });

  // Verifies: FR-ROOM-010, NFR-APP-001 (the plan is read only when there is one; its failure stays in its pane)
  it('shows the plan of a room that has one, and keeps the page when it does not come', async () => {
    const planReads = () => controls.getRequestLog().filter(({ operationId }) => operationId === 'getRoomPlan').length;
    const first = renderDetail('room-plan', `/rooms/${PATIO}`);
    await heading('Patio');
    expect(await screen.findByRole('link', { name: 'Draw the plan' })).toHaveAttribute('href', `/rooms/${PATIO}/plan`);
    expect(planReads()).toBe(0);
    first.unmount();

    renderDetail('room-plan', `/rooms/${ATTIC}`);
    store.setFault(`/rooms/${ATTIC}/plan`, { kind: 'error', code: 'internal_error', once: true });
    await heading('Attic');
    const pane = await screen.findByRole('region', { name: 'Room plan' });
    expect(await within(pane).findByText('The room plan could not be loaded.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Attic lamp' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Play here: Attic' })).toBeEnabled();
    await userEvent.setup().click(within(pane).getByRole('button', { name: 'Retry' }));
    expect(await within(pane).findByRole('link', { name: 'Room plan' })).toHaveAccessibleDescription(/^Plan of Attic/);
  });

  // Verifies: FR-ROOM-010, FR-APP-006 (a plan drawn or deleted on another device; only a roomPlan event tells it)
  it('follows a plan that is created and deleted elsewhere', async () => {
    renderDetail('room-plan', `/rooms/${PATIO}`);
    await heading('Patio');
    await screen.findByRole('link', { name: 'Draw the plan' });
    await live.whenOpen();
    controls.putRoomPlanExternally(PATIO, { width: 500, height: 300 });
    expect(await screen.findByRole('link', { name: 'Room plan' })).toHaveAccessibleDescription(
      /^Plan of Patio, 5 m wide and 3 m deep/,
    );
    store.deleteRoomPlanAndEmit(PATIO);
    expect(await screen.findByRole('link', { name: 'Draw the plan' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Room plan' })).not.toBeInTheDocument();
  });
});
