import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { RoomDetailPage } from './RoomDetailPage';

const { store, controls } = mockServerLifecycle('rooms');

const live = createStreamEmitter(store);
const PATIO = MOCK_IDS.patioRoom;
const STUDY = MOCK_IDS.studyRoom;
const ATTIC = MOCK_IDS.atticRoom;
const DECK = MOCK_IDS.deckSpeaker;
const LAMP = MOCK_IDS.atticLampSpeaker;

function renderDetail(scenario: MockScenarioName, path: string) {
  store.reset(scenario);
  return renderPage(path, { '/rooms/:roomId/play?': <RoomDetailPage /> });
}

async function heading(name: string, hidden = false) {
  return screen.findByRole('heading', { level: 1, name, hidden });
}

/** Opens "Add speakers" and waits for the offered list. */
async function openPicker() {
  const user = userEvent.setup();
  await user.click(await screen.findByRole('button', { name: 'Add speakers' }));
  const dialog = await screen.findByRole('dialog');
  return { user, dialog };
}

/** Remove stands in the menu of the speaker's row. */
async function openMenu(speaker: string) {
  const user = userEvent.setup();
  await user.click(await screen.findByRole('button', { name: `More actions for ${speaker}` }));
  return { user, remove: await screen.findByRole('menuitem', { name: new RegExp(`^Remove ${speaker} from`) }) };
}

describe('C4.7 members of a room', { timeout: 20_000 }, () => {

  // Verifies: FR-ROOM-008 (Both views enforce the same Manage rule)
  it('MB-3 does not offer a speaker whose current room the user cannot manage or see', async () => {
    renderDetail('rooms', `/rooms/${STUDY}`);
    await heading('Study');
    // Use only on Patio: Deck (Manage) stays in Patio and is not offered.
    store.permissions.replaceDirectGrants(MOCK_IDS.annaUser, 'rooms', [
      { itemId: STUDY, manage: true },
      { itemId: ATTIC, manage: true },
      { itemId: PATIO, manage: false },
    ]);
    const first = await openPicker();
    const group = await within(first.dialog).findByRole('group', { name: 'Speakers you can manage' });
    expect(within(group).getByRole('checkbox', { name: /Attic lamp/ })).toBeInTheDocument();
    expect(within(group).queryByRole('checkbox', { name: /Deck/ })).not.toBeInTheDocument();
    cleanup();
    // Hidden room: the assignment is never offered either.
    renderDetail('rooms', `/rooms/${STUDY}`);
    await heading('Study');
    store.permissions.replaceDirectGrants(MOCK_IDS.annaUser, 'rooms', [
      { itemId: STUDY, manage: true },
      { itemId: ATTIC, manage: true },
    ]);
    const second = await openPicker();
    const hiddenGroup = await within(second.dialog).findByRole('group', { name: 'Speakers you can manage' });
    expect(within(hiddenGroup).getByRole('checkbox', { name: /Attic lamp/ })).toBeInTheDocument();
    expect(within(hiddenGroup).queryByRole('checkbox', { name: /Deck/ })).not.toBeInTheDocument();
  });

  // Verifies: FR-SPKR-003 (Membership changes after room playback stops), FR-ROOM-008 (Both views refuse a move during room playback)
  it('MB-5 holds back Add speakers and Remove while the room plays, and offers them again', async () => {
    renderDetail('rooms', `/rooms/${PATIO}`);
    await heading('Patio');
    await live.whenOpen();
    expect(await screen.findByRole('button', { name: 'Add speakers' })).not.toHaveAttribute('aria-disabled');
    controls.startRoomPlayback(PATIO);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add speakers' })).toHaveAttribute('aria-disabled', 'true'));
    const reason = "Speakers can't change while Patio is playing.";
    expect(screen.getByRole('button', { name: 'Add speakers' })).toHaveAccessibleDescription(reason);
    // Pressed all the same, it says why instead of opening the picker.
    await userEvent.setup().click(screen.getByRole('button', { name: 'Add speakers' }));
    expect(screen.getByText(reason)).not.toHaveClass(/visuallyHidden/);
    expect(screen.queryByRole('dialog')).toBeNull();
    const { user, remove } = await openMenu('Deck');
    expect(remove).toHaveAttribute('aria-disabled', 'true');
    expect(remove).toHaveTextContent(reason);
    await user.keyboard('{Escape}');
    controls.stopRoomPlayback(PATIO);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add speakers' })).not.toHaveAttribute('aria-disabled'));
    expect((await openMenu('Deck')).remove).not.toHaveAttribute('aria-disabled');
  });

  // Verifies: FR-ROOM-008 (Both views refuse a move during room playback)
  it('E6 keeps the picker with the selection when the room plays, and changes nothing', async () => {
    renderDetail('rooms', `/rooms/${STUDY}`);
    await heading('Study');
    const { user, dialog } = await openPicker();
    await user.click(await within(dialog).findByRole('checkbox', { name: /Attic lamp/ }));
    controls.startRoomPlayback(STUDY);
    await user.click(within(dialog).getByRole('button', { name: 'Add Attic lamp' }));
    const alert = await within(dialog).findByRole('alert');
    expect(alert).toHaveTextContent(
      "Speakers can't change while Study is playing.",
    );
    expect(alert).toHaveTextContent('Stop the playback first.');
    expect(within(dialog).getByRole('checkbox', { name: /Attic lamp/ })).toBeChecked();
    expect(store.findSpeaker(LAMP)?.roomId).toBe(ATTIC);
    // The room is re-read: the controls behind the dialog now carry the reason.
    expect(screen.getAllByText(/can't change while Study is playing\./).length).toBeGreaterThan(1);
  });

  // Verifies: FR-GRP-005 (Missing right on one speaker refuses the whole change)
  it('E4 and E7 show the refusal and move none of the chosen speakers', async () => {
    renderDetail('rooms', `/rooms/${STUDY}`);
    await heading('Study');
    const { user, dialog } = await openPicker();
    await user.click(await within(dialog).findByRole('checkbox', { name: /Deck/ }));
    await user.click(within(dialog).getByRole('checkbox', { name: /Attic lamp/ }));
    store.permissions.replaceDirectGrants(MOCK_IDS.annaUser, 'speakers', [
      { itemId: LAMP, manage: true },
    ]);
    await user.click(within(dialog).getByRole('button', { name: 'Add 2 speakers' }));
    const alert = await within(dialog).findByRole('alert');
    expect(alert).toHaveTextContent("You can't change this.");
    expect(alert).toHaveTextContent('Ask an administrator.');
    expect(store.findSpeaker(DECK)?.roomId).toBe(PATIO);
    expect(store.findSpeaker(LAMP)?.roomId).toBe(ATTIC);
    // E14: the speaker that is no longer manageable drops out with the polite note.
    expect(await within(dialog).findByText('1 speaker is no longer offered.')).toBeInTheDocument();
    expect(within(dialog).getByText('1 selected.')).toBeInTheDocument();
  });

  // Verifies: FR-SPKR-003 (Room playback prevents membership changes)
  it('E6 refuses a removal while the room plays, inside the confirmation', async () => {
    renderDetail('rooms', `/rooms/${PATIO}`);
    await heading('Patio');
    const { user, remove } = await openMenu('Deck');
    await user.click(remove);
    const dialog = await screen.findByRole('alertdialog');
    controls.startRoomPlayback(PATIO);
    await user.click(within(dialog).getByRole('button', { name: 'Remove from room' }));
    expect(
      await within(screen.getByRole('alertdialog')).findByText(/Speakers can't change while Patio is playing/),
    ).toBeInTheDocument();
    expect(store.findSpeaker(DECK)?.roomId).toBe(PATIO);
    expect(screen.getByRole('link', { name: 'Deck', hidden: true })).toBeInTheDocument();
  });
});
