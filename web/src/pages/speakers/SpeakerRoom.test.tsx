import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { http, HttpResponse } from 'msw';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { canChangeRoom } from './SpeakerRoom';
import type { components } from '../../api';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { SpeakerDetailPage } from './SpeakerDetailPage';

type Speaker = components['schemas']['Speaker'];
type Room = components['schemas']['Room'];

const { server, store } = mockServerLifecycle('rooms');

const live = createStreamEmitter(store);

const DECK = MOCK_IDS.deckSpeaker;

function renderDetail(scenario: MockScenarioName, id: string) {
  store.reset(scenario);
  return renderPage(`/speakers/${id}`, { '/speakers/:speakerId/play?': <SpeakerDetailPage /> });
}

async function heading(name: string, hidden = false) {
  return screen.findByRole('heading', { level: 1, name, hidden });
}

async function openDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole('button', { name: /^Room/ }));
  return screen.findByRole('alertdialog');
}

async function choose(
  user: ReturnType<typeof userEvent.setup>,
  dialog: HTMLElement,
  label: string,
) {
  await user.click(within(dialog).getByRole('radio', { name: label }));
}

describe('C4.8 room assignment on the speaker screen', { timeout: 20_000 }, () => {

  // Verifies: FR-ROOM-008 (Both views refuse a move during room playback)
  it('disables the whole control while the current room plays, with the reason as text', async () => {
    const user = userEvent.setup();
    renderDetail('rooms-manage', DECK);
    await heading('Deck');
    await live.whenOpen();
    const opened = await openDialog(user);
    expect(within(opened).getByRole('radio', { name: 'Study' })).toBeEnabled();
    store.startRoomPlayback(MOCK_IDS.patioRoom);
    live.changed('room', MOCK_IDS.patioRoom);
    expect(
      await screen.findByText('Patio is playing. Stop its playback first.', {}, { timeout: 6000 }),
    ).toBeInTheDocument();
    const dialog = screen.getByRole('alertdialog');
    expect(within(dialog).getByRole('radio', { name: 'Study' })).toBeDisabled();
    // Plain text, not a danger alert; Save is disabled (speaker-room.html f3, second dialog), Close stays.
    expect(within(dialog).queryByRole('alert')).not.toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled();
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
  });

  // Verifies: FR-ROOM-008 (Both views refuse a move during room playback)
  it('shows a refused move during playback and keeps the selection', async () => {
    const user = userEvent.setup();
    renderDetail('rooms-manage', DECK);
    await heading('Deck');
    const dialog = await openDialog(user);
    await choose(user, dialog, 'Study');
    store.setFault(`/speakers/${DECK}`, { kind: 'error', code: 'target_playing', once: true });
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    const alert = await within(dialog).findByRole('alert');
    expect(alert).toHaveTextContent('This cannot change while playback is running on it.');
    expect(within(dialog).getByRole('radio', { name: 'Study' })).toBeChecked();
    expect(within(screen.getByRole('button', { name: /^Room/, hidden: true })).getByText('Patio')).toBeInTheDocument();
  });

  // Verifies: FR-SPKR-003 (Unknown room is rejected)
  it('reports a room that is gone and re-reads the room list', async () => {
    const user = userEvent.setup();
    renderDetail('rooms', DECK);
    await heading('Deck');
    const dialog = await openDialog(user);
    await choose(user, dialog, 'Study');
    store.deleteRoomRecord(MOCK_IDS.studyRoom);
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    const alert = await within(dialog).findByRole('alert');
    expect(alert).toHaveTextContent('That room no longer exists. Choose another room.');
    await waitFor(() => expect(within(dialog).queryByRole('radio', { name: 'Study' })).not.toBeInTheDocument());
  });

  // Verifies: FR-SPKR-003 (Moving a speaker requires Manage on all affected items), FR-ROOM-008 (Both views enforce the same Manage rule)
  it('offers no move when the assigned room has no Manage right', () => {
    const speaker = {
      rights: { use: true, manage: true },
      roomAssignment: { state: 'assigned', room: { id: 'r1', name: 'Hall' } },
    } as unknown as Speaker;
    const rooms = [
      { id: 'r1', name: 'Hall', rights: { use: true, manage: false } },
      { id: 'r2', name: 'Study', rights: { use: true, manage: true } },
    ] as unknown as Room[];
    expect(canChangeRoom(speaker, rooms)).toBe(false);
    const manageable = [{ ...rooms[0]!, rights: { use: true, manage: true } }] as Room[];
    expect(canChangeRoom(speaker, manageable)).toBe(true);
  });

  // Verifies: FR-SPKR-003 (Move a speaker between rooms and clear the room)
  it('says the old position on the plan is cleared when the old room has a plan', async () => {
    const room = (id: string, name: string, hasPlan: boolean) => ({
      id,
      name,
      description: null,
      members: [],
      hasPlan,
      playback: { state: 'idle' },
      rights: { use: true, manage: true },
    });
    server.use(
      http.get('*/rooms', () =>
        HttpResponse.json({
          items: [
            room(MOCK_IDS.patioRoom, 'Patio', true),
            room(MOCK_IDS.studyRoom, 'Study', false),
          ],
        }),
      ),
    );
    const user = userEvent.setup();
    renderDetail('rooms', DECK);
    await heading('Deck');
    const dialog = await openDialog(user);
    await choose(user, dialog, 'Study');
    expect(
      within(dialog).getByText(
        'Deck will leave Patio and join Study. Its position on the plan of Patio is cleared.',
      ),
    ).toBeInTheDocument();
  });
});
