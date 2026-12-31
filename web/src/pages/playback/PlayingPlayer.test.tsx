import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { PlaybackSessionPage } from './PlaybackSessionPage';
import { markUnconfirmed } from './SessionVolumeWarnings';

const { store, controls } = mockServerLifecycle('playback');

async function open(scenario: MockScenarioName, sessionId: string, heading: string) {
  store.reset(scenario);
  renderPage(`/playback/${sessionId}`, { '/playback/:sessionId': <PlaybackSessionPage /> });
  await screen.findByRole('heading', { level: 1, name: heading }, WAIT);
}

const main = () => screen.getByRole('main');

/** True when `a` comes before `b` in the document. */
function before(a: Element, b: Element): boolean {
  return Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
}

describe('the player of one playback on Playing', { timeout: 30_000 }, () => {
  // Verifies: FR-PLAY-007, NFR-APP-002
  it('puts Stop of a playback without a queue behind its keys and outside the place', async () => {
    await open('playback', MOCK_IDS.kitchenSession, 'Playback on Kitchen');
    const stop = await within(main()).findByRole('button', { name: 'Stop playback on Kitchen' }, WAIT);
    const master = await within(main()).findByRole('slider', { name: /^All speakers/ }, WAIT);
    expect(before(stop, master)).toBe(true);
    expect(screen.getByRole('heading', { level: 1 })).not.toContainElement(stop);
  });

  // Verifies: FR-AUDIO-017, FR-APP-016
  it('puts Stop behind the keys of a file playback and the volume after both', async () => {
    await open('queue', MOCK_IDS.patioFileSession, 'Playback on Patio');
    const pause = await within(main()).findByRole('button', { name: /^Pause/ }, WAIT);
    const stop = await within(main()).findByRole('button', { name: 'Stop playback on Patio' }, WAIT);
    const master = await within(main()).findByRole('slider', { name: /^All speakers/ }, WAIT);
    expect(before(pause, stop)).toBe(true);
    expect(before(stop, master)).toBe(true);
  });

  // Verifies: FR-PLAY-002, FR-APP-016
  it('takes a sleep timer, says how long it still runs, and takes it away', async () => {
    await open('queue', MOCK_IDS.patioFileSession, 'Playback on Patio');
    const user = userEvent.setup();
    await user.click(await within(main()).findByRole('button', { name: 'Sleep timer' }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: 'Stop in 30 minutes' }));
    await user.click(await within(main()).findByRole('button', { name: 'Sleep timer: 30 minutes left' }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: 'No sleep timer' }));
    expect(await within(main()).findByRole('button', { name: 'Sleep timer' }, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-APP-016, FR-PLAY-007
  it('shows a sounding playback by moving hills, no bars beside them, and says "Playing" to a screen reader', async () => {
    await open('playback', MOCK_IDS.kitchenSession, 'Playback on Kitchen');
    await waitFor(() => expect(main().querySelector('[data-session-cover] [data-place-hills]')).toHaveAttribute('data-active'), WAIT);
    expect(screen.getByRole('heading', { level: 1 }).querySelector('[data-icon="playing"]')).toBeNull();
    const player = within(main()).getByRole('region', { name: 'Playback on Kitchen' });
    expect(within(player).getByText('Playing')).toBeInTheDocument();
    expect(player.querySelector('[data-tone]')).toBeNull();
  });

  // Verifies: FR-PLAY-013 (the phone connects to the capture speaker, not to whichever member comes first)
  it('names the capture speaker to a waiting phone when an added speaker comes first', async () => {
    store.reset('playback');
    const session = store.playback.find(MOCK_IDS.kitchenSession)!;
    const speaker = { id: MOCK_IDS.deckSpeaker, name: 'Deck', online: true };
    session.members.unshift({ speaker, canSetVolume: true, status: 'playing', individualVolume: 65, outputVolume: 65 });
    controls.setSessionState(MOCK_IDS.kitchenSession, { sourceStatus: 'waiting' });
    renderPage(`/playback/${MOCK_IDS.kitchenSession}`, { '/playback/:sessionId': <PlaybackSessionPage /> });
    const waiting = () => document.querySelector('[data-region="waiting"]');
    await waitFor(() => expect(waiting()).toHaveTextContent('Kitchen'), WAIT);
    expect(waiting()).not.toHaveTextContent('Deck');
  });

  // Verifies: FR-PLAY-007 (Song of a phone), FR-APP-016
  it('PB-9 shows the song of the phone as plain text, in place of the word Bluetooth, and announces nothing', async () => {
    await open('playback', MOCK_IDS.kitchenSession, 'Playback on Kitchen');
    const player = within(main()).getByRole('region', { name: 'Playback on Kitchen' });
    const lines = () => [...player.querySelectorAll('p')].map((line) => line.textContent);
    const hidden = ['Playing', 'A phone is connected.'];
    expect(lines()).toEqual(['Bluetooth', ...hidden]);
    const play = (song: { title?: string; artist?: string }) =>
      act(() => controls.setBluetoothTrack(MOCK_IDS.kitchenSession, song));

    play({ title: '<b>Glass Harbour</b>', artist: 'Mock Duo' });
    await waitFor(() => expect(lines()).toEqual(['<b>Glass Harbour</b>', 'Mock Duo', ...hidden]), WAIT);
    play({ artist: 'Test Ensemble' });
    await waitFor(() => expect(lines()).toEqual(['Test Ensemble', ...hidden]), WAIT);
    for (const region of document.querySelectorAll('[aria-live]')) {
      expect(region).not.toHaveTextContent(/Harbour|Ensemble/);
    }
    play({});
    await waitFor(() => expect(lines()).toEqual(['Bluetooth', ...hidden]), WAIT);
  });

  // Verifies: FR-PLAY-007, FR-AUDIO-010
  it('P9 describes the member slider by the output when it differs, with no "Volume 80" line', async () => {
    await open('playback', MOCK_IDS.kitchenSession, 'Playback on Kitchen');
    const slider = await within(main()).findByRole('slider', { name: /Kitchen/ }, WAIT);
    await waitFor(() => expect(slider).toHaveAccessibleDescription(/Volume 44 \(All speakers at 55\)/));
    expect(screen.queryByText('Volume 80')).not.toBeInTheDocument();
  });

  // Verifies: FR-PLAY-007, FR-AUDIO-010
  it('P9 shows no output line when the output equals the slider', async () => {
    await open('speakers', MOCK_IDS.deckSession, 'Playback on Deck');
    const slider = await within(main()).findByRole('slider', { name: /Deck/ }, WAIT);
    expect(slider).not.toHaveAccessibleDescription(/Volume/);
    expect(screen.queryByText(/^Volume 65/)).not.toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-010, FR-PLAY-007
  it('P9 keeps the output note for an unconfirmed member even when the output equals the slider', async () => {
    markUnconfirmed(MOCK_IDS.deckSession, 1, [MOCK_IDS.deckSpeaker]);
    await open('speakers', MOCK_IDS.deckSession, 'Playback on Deck');
    const slider = await within(main()).findByRole('slider', { name: /Deck/ }, WAIT);
    await waitFor(() => expect(slider).toHaveAccessibleDescription(/Volume 65, not confirmed/));
  });

  // Verifies: FR-PLAY-007
  it('draws a state in a speaker row only when the speaker does not do what the playback does', async () => {
    await open('queue', MOCK_IDS.patioFileSession, 'Playback on Patio');
    const list = await within(main()).findByRole('list', { name: 'Speakers' }, WAIT);
    expect(within(list).getAllByText('Playing').length).toBeGreaterThan(0);
    expect(list.querySelector('[data-tone]')).toBeNull();
  });

  // Verifies: FR-PLAY-013, FR-AUDIO-010
  it('keeps the level chosen for a speaker that is still joining', async () => {
    store.reset('queue');
    store.playback.find(MOCK_IDS.patioFileSession)!.members[0]!.status = 'starting';
    renderPage(`/playback/${MOCK_IDS.patioFileSession}`, { '/playback/:sessionId': <PlaybackSessionPage /> });
    const slider = await screen.findByRole('slider', { name: /Session volume of Deck/ }, WAIT);
    expect(slider).not.toHaveAttribute('aria-disabled');
    const before = Number((slider as HTMLInputElement).value);
    slider.focus();
    await userEvent.keyboard('{ArrowLeft}');
    const member = () => store.playback.find(MOCK_IDS.patioFileSession)!.members[0]!;
    await waitFor(() => expect(member().individualVolume).toBe(before - 1), WAIT);
    await waitFor(() => expect(slider).toHaveValue(String(before - 1)), WAIT);
    expect(screen.queryByText(/didn't confirm the new volume/)).toBeNull();
  });

  // Verifies: FR-PLAY-007, FR-PLAY-004
  it('says in its row that a speaker which dropped out is reconnecting', async () => {
    store.reset('queue');
    const [member] = store.playback.find(MOCK_IDS.patioFileSession)!.members;
    controls.setSpeakerOnline(member!.speaker.id, false);
    renderPage(`/playback/${MOCK_IDS.patioFileSession}`, { '/playback/:sessionId': <PlaybackSessionPage /> });
    const list = await screen.findByRole('list', { name: 'Speakers' }, WAIT);
    const row = within(list).getByRole('link', { name: 'Patio' }).closest('li')!;
    expect(within(row).getByText('Reconnecting')).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-004, NFR-APP-002
  it('PB-10 makes the member name a link to the speaker page', async () => {
    await open('playback', MOCK_IDS.kitchenSession, 'Playback on Kitchen');
    const list = await within(main()).findByRole('list', { name: 'Speakers' }, WAIT);
    const link = await within(list).findByRole('link', { name: /Kitchen/ }, WAIT);
    expect(link.getAttribute('href')).toMatch(/^\/speakers\/[^/]+$/);
  });

  // Verifies: FR-APP-016, FR-PLAY-007 (the speakers of a playback share its light)
  it('lights the stage, the queue and the member rows by the same playback', async () => {
    await open('queue', MOCK_IDS.patioFileSession, 'Playback on Patio');
    const row = within(await within(main()).findByRole('list', { name: 'Speakers' }, WAIT)).getAllByRole('listitem')[0]!;
    const queue = () => within(main()).getByRole('heading', { name: /^Queue/ });
    const lightOf = (element: Element | null) =>
      element?.closest<HTMLElement>('[data-lit]')?.style.getPropertyValue('--motif-ground') ?? null;
    await waitFor(() => expect(lightOf(row)).toBeTruthy(), WAIT);
    await waitFor(() => expect(lightOf(queue())).toBe(lightOf(row)), WAIT);
    expect(lightOf(main().querySelector('[data-surface="pane"]'))).toBe(lightOf(row));
  });
});
