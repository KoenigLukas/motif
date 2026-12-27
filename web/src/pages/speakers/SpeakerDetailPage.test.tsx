import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http } from 'msw';
import { describe, expect, it } from 'vitest';
import { createErrorResponse } from '../../mock/routes/common';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { SpeakerDetailPage } from './SpeakerDetailPage';
import { SpeakersPage } from './SpeakersPage';

const { server, store, controls } = mockServerLifecycle('speakers');

const live = createStreamEmitter(store);

const DECK = MOCK_IDS.deckSpeaker;
const KITCHEN = MOCK_IDS.kitchenSpeaker;

function renderDetail(scenario: MockScenarioName, id: string) {
  store.reset(scenario);
  return renderPage(`/speakers/${id}`, { '/speakers/:speakerId/play?': <SpeakerDetailPage /> });
}

async function heading(name: string, hidden = false) {
  return screen.findByRole('heading', { level: 1, name, hidden });
}

describe('C3.5 speaker details', { timeout: 20_000 }, () => {

  // Verifies: FR-APP-002 (without a room it was opened from, the way back is the list of the speakers)
  it('leads back to Speakers', async () => {
    renderDetail('speakers', DECK);
    await heading('Deck');
    expect(screen.getByRole('link', { name: 'Back to Speakers' })).toHaveAttribute('href', '/speakers');
  });

  // Verifies: FR-APP-001 (the speaker is drawn once in the head: the large cabinet, none beside the name)
  it('draws one cabinet in the head and none beside the name', async () => {
    renderDetail('speakers', DECK);
    const name = await heading('Deck');
    expect(name.querySelector('[data-speaker-cabinet]')).toBeNull();
    expect(name.closest('section')!.querySelectorAll('[data-speaker-cabinet]')).toHaveLength(1);
  });

  // Verifies: FR-SPKR-008 (name_taken shown on the field, text kept)
  it('shows name_taken on the Name field and keeps the text', async () => {
    const user = userEvent.setup();
    renderDetail('speakers', DECK);
    await heading('Deck');
    // Verifies: FR-DISC-003 (the identity conflict is reported to administrators only)
    expect(screen.queryByText('Identity conflict')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Edit details' }));
    const dialog = await screen.findByRole('alertdialog');
    const name = within(dialog).getByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'kitchen');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(
      await within(dialog).findByText("A speaker called 'kitchen' already exists. Choose a different name."),
    ).toBeInTheDocument();
    expect(name).toHaveValue('kitchen');
    expect(screen.getByRole('heading', { level: 1, name: 'Deck', hidden: true })).toBeInTheDocument();

    // An administrator sees the warning for the seeded conflict, and the marker on the list.
    cleanup();
    renderDetail('speakers-admin', DECK);
    await heading('Deck');
    expect(await screen.findByText(/Another device used this speaker's identity/)).toHaveTextContent(
      'from 192.168.1.57',
    );
    // Right under the hero, never folded away.
    const hero = screen.getByRole('heading', { level: 1, name: 'Deck' }).closest('section')!;
    expect(hero.nextElementSibling).toHaveTextContent('Identity conflict');
    cleanup();
    renderPage('/speakers', { '/speakers': <SpeakersPage /> });
    await screen.findByRole('heading', { level: 1, name: 'Speakers' });
    expect(await screen.findByText('Identity conflict')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-005 (Out of range: the slider returns to the confirmed value, message under it)
  it('returns the slider to the saved value and explains a refused volume', async () => {
    renderDetail('speakers', DECK);
    await heading('Deck');
    store.setFault(`/speakers/${DECK}`, {
      kind: 'error',
      code: 'validation_failed',
      details: { fields: [{ field: '/savedVolume', problem: 'out_of_range' }] },
      once: true,
    });
    const slider = screen.getByRole('slider', { name: /^Volume at the start/ });
    slider.focus();
    fireEvent.keyDown(slider, { key: 'ArrowLeft' });
    fireEvent.keyUp(slider, { key: 'ArrowLeft' });
    expect(await screen.findByText('Volume must be 0 to 100.')).toBeInTheDocument();
    expect(screen.getByRole('slider', { name: /^Volume at the start/ })).toHaveValue('65');
  });

  /** Holds each saved volume until `release` lets it through or refuses it. */
  function holdSavedVolumes() {
    const asked: number[] = [];
    const answers: ((isRefused: boolean) => void)[] = [];
    server.use(
      http.patch('*/speakers/:speakerId', async ({ request }) => {
        const { savedVolume } = (await request.clone().json()) as { savedVolume: number };
        asked.push(savedVolume);
        const isRefused = await new Promise<boolean>((resolve) => answers.push(resolve));
        return isRefused ? createErrorResponse('validation_failed') : undefined;
      }),
    );
    return { asked, release: (index: number, isRefused = false) => answers[index]!(isRefused) };
  }

  function stepVolume(key: 'ArrowLeft' | 'ArrowRight') {
    const slider = screen.getByRole('slider', { name: /^Volume at the start/ });
    slider.focus();
    fireEvent.keyDown(slider, { key });
    fireEvent.keyUp(slider, { key });
    return slider;
  }

  // Verifies: FR-APP-006, FR-AUDIO-005 (D-262: the released volume shows at once, nothing says that it is being saved)
  it('shows a released volume at once and sends only the last of several', async () => {
    renderDetail('speakers', DECK);
    await heading('Deck');
    const { asked, release } = holdSavedVolumes();
    const slider = stepVolume('ArrowLeft');
    expect(slider).toHaveValue('64');
    expect(slider).toBeEnabled();
    await waitFor(() => expect(asked).toEqual([64]));
    expect(slider.closest('li')).not.toHaveTextContent('Saving');
    stepVolume('ArrowLeft');
    stepVolume('ArrowLeft');
    expect(slider).toHaveValue('62');
    release(0);
    await waitFor(() => expect(asked).toEqual([64, 62]));
    expect(slider).toHaveValue('62');
    release(1);
    await waitFor(() => expect(store.findSpeaker(DECK)?.savedVolume).toBe(62));
    expect(slider).toHaveValue('62');
    expect(slider).toHaveFocus();
  });

  // Verifies: FR-APP-006, FR-AUDIO-005 (the way back is the value the server took last)
  it('returns to the last saved volume when the second of two saves fails', async () => {
    renderDetail('speakers', DECK);
    await heading('Deck');
    const { asked, release } = holdSavedVolumes();
    const slider = stepVolume('ArrowLeft');
    await waitFor(() => expect(asked).toEqual([64]));
    stepVolume('ArrowLeft');
    release(0);
    await waitFor(() => expect(asked).toEqual([64, 63]));
    release(1, true);
    expect(await screen.findByText('Volume must be 0 to 100.')).toBeInTheDocument();
    await waitFor(() => expect(slider).toHaveValue('64'));
  });

  // Verifies: FR-APP-006, FR-AUDIO-005 (a refused volume takes no later one with it)
  it('keeps and saves a second volume when the first one fails', async () => {
    renderDetail('speakers', DECK);
    await heading('Deck');
    const { asked, release } = holdSavedVolumes();
    const slider = stepVolume('ArrowLeft');
    await waitFor(() => expect(asked).toEqual([64]));
    stepVolume('ArrowLeft');
    release(0, true);
    await waitFor(() => expect(asked).toEqual([64, 63]));
    expect(slider).toHaveValue('63');
    release(1);
    await waitFor(() => expect(store.findSpeaker(DECK)?.savedVolume).toBe(63));
    expect(slider).toHaveValue('63');
    expect(screen.queryByText('Volume must be 0 to 100.')).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-003, FR-DISC-007 (Live: a speaker event re-reads; the open dialog keeps its text)
  it('re-reads on speaker events while the open dialog keeps what was typed', async () => {
    const user = userEvent.setup();
    renderDetail('speakers', DECK);
    await heading('Deck');
    await live.whenOpen();
    await user.click(screen.getByRole('button', { name: 'Edit details' }));
    const dialog = await screen.findByRole('alertdialog');
    const name = within(dialog).getByRole('textbox', { name: 'Name' });
    await user.type(name, '2');
    controls.setSpeakerOnline(DECK, false);
    await waitFor(() => expect(screen.getAllByText('Offline')[0]).toBeInTheDocument());
    expect(name).toHaveValue('Deck2');
    await act(async () => {
      await Promise.resolve();
    });
  });

  // Verifies: FR-APP-003 (Rights change while the page is open)
  it('shows the manage controls when a rights event grants Manage', async () => {
    renderDetail('speakers', KITCHEN);
    await heading('Kitchen');
    await live.whenOpen();
    expect(screen.queryByRole('button', { name: 'Edit details' })).not.toBeInTheDocument();
    store.permissions.replaceDirectGrants(MOCK_IDS.annaUser, 'speakers', [
      { itemId: KITCHEN, manage: true },
    ]);
    live.changed('rights');
    expect(await screen.findByRole('button', { name: 'Edit details' })).toBeInTheDocument();
  });
  // Verifies: FR-SPKR-001 (User with Use sees details without administrator-only data)
  // Verifies: FR-SPKR-006 (Controls follow Manage: Use alone gets every row as text and no log)
  it('gives Use alone every row as text, no pencil, no log and no connection check', async () => {
    renderDetail('speakers', KITCHEN);
    await heading('Kitchen');
    const rows = await screen.findByRole('list');
    expect(within(rows).getByText('Room').closest('li')).toHaveTextContent('Kitchen');
    await waitFor(() => expect(within(rows).getByText('Output').closest('li')).toHaveTextContent('Analog'));
    expect(within(rows).getByText('Volume at the start').closest('li')).toHaveTextContent('40');
    expect(screen.queryByRole('button', { name: 'Edit details' })).not.toBeInTheDocument();
    expect(screen.queryByRole('slider')).not.toBeInTheDocument();
    expect(screen.queryByRole('radio')).not.toBeInTheDocument();
    expect(screen.queryByText('Check the connection')).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'All entries' })).not.toBeInTheDocument();
  });

  // Verifies: FR-SPKR-001 (Administrator sees the last heartbeat of an offline speaker)
  // Verifies: FR-DISC-007 (User sees offline state)
  it('says Offline to everybody and adds when it was last seen for an administrator only', async () => {
    renderDetail('speakers', MOCK_IDS.livingRoomLeftSpeaker);
    await heading('Living room left');
    expect(await screen.findByText('Offline')).toBeInTheDocument();
    expect(screen.queryByText(/last seen/)).not.toBeInTheDocument();
    cleanup();
    renderDetail('speakers-admin', MOCK_IDS.livingRoomLeftSpeaker);
    await heading('Living room left');
    expect(await screen.findByText(/^Offline, last seen /)).toBeInTheDocument();
    expect(screen.queryByText(/^Last heartbeat /)).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-015 (Log lines are for administrators: the pane shows the newest and leads to all of them)
  it('shows the last log lines of the speaker to an administrator, with the way to all entries', async () => {
    renderDetail('speakers-admin', KITCHEN);
    await heading('Kitchen');
    const pane = (await screen.findByRole('heading', { level: 2, name: 'Log' })).closest('section')!;
    expect(await within(pane).findByRole('list', { name: 'Log lines of Kitchen' })).toHaveTextContent('underrun');
    expect(within(pane).getByRole('link', { name: 'All entries' })).toHaveAttribute('href', `/speakers/${KITCHEN}/logs`);
    expect(
      within(screen.getByText('Check the connection').closest('li')!).getByText(/^Last heartbeat /),
    ).toBeInTheDocument();
  });

  // Verifies: FR-SPKR-004 (Removal needs Manage and is asked for in the edit dialog)
  // Verifies: FR-APP-007 (Destructive action confirms)
  it('offers Remove speaker only in the edit dialog, then asks before removing', async () => {
    const user = userEvent.setup();
    renderDetail('speakers-manage', KITCHEN);
    await heading('Kitchen');
    expect(screen.queryByRole('button', { name: 'Remove speaker' })).not.toBeInTheDocument();
    await user.click(await screen.findByRole('button', { name: 'Edit details' }));
    const edit = await screen.findByRole('alertdialog');
    await user.click(within(edit).getByRole('button', { name: 'Remove speaker' }));
    const confirm = await screen.findByRole('alertdialog', { name: /^Remove speaker Kitchen/ });
    expect(confirm).toHaveTextContent('Kitchen will be removed from motif');
  });
});
