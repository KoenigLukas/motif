import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { useParams } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { SpeakersPage } from './SpeakersPage';

const { server, store, controls } = mockServerLifecycle('speakers');

async function renderList(scenario: MockScenarioName = 'speakers') {
  store.reset(scenario);
  renderPage('/speakers', { '/speakers': <SpeakersPage /> });
  return screen.findByRole('list', { name: 'Speakers' });
}

/** A room and its speaker may share a name: the address tells them apart. */
const linkTo = (area: 'rooms' | 'speakers', name: string) =>
  screen.queryAllByRole('link', { name }).find((link) => link.getAttribute('href')?.startsWith(`/${area}/`)) ?? null;
const speaker = (name: string) => linkTo('speakers', name);
const row = async (name: string) => {
  await waitFor(() => expect(speaker(name)).not.toBeNull());
  return speaker(name)!.closest('li')!;
};
const paneOf = (name: string) => linkTo('rooms', name)!.closest('section')!;

describe('speakers page room panes', { timeout: 20_000 }, () => {
  // Verifies: FR-APP-002 (every speaker is in the pane of its room, no pane folds, the head opens the room)
  it('shows one pane per room with a head that opens the room and no folding', async () => {
    await renderList();
    expect(linkTo('rooms', 'Patio')).toHaveAttribute('href', `/rooms/${MOCK_IDS.patioRoom}`);
    expect(within(paneOf('Patio')).getByRole('link', { name: 'Deck' })).toHaveAttribute('href', `/speakers/${MOCK_IDS.deckSpeaker}`);
    expect(screen.queryByRole('button', { name: /^(Hide|Show) / })).toBeNull();
  });

  // Verifies: FR-SPKR-001 (Room hidden from the user is not disclosed)
  it('does not call a hidden room "Without a room"', async () => {
    await renderList();
    expect(screen.getByRole('heading', { name: 'Other speakers' })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Without a room' })).toBeNull();
    expect(screen.queryByText(/Living room/, { selector: 'h2 *' })).toBeNull();
  });

  // Verifies: FR-APP-016, FR-PLAY-007 (two rooms with different songs glow differently and name their songs)
  it('lights two rooms that play different songs differently', async () => {
    await renderList('queue-covers');
    const kitchen = paneOf('Kitchen');
    const patio = paneOf('Patio');
    await waitFor(() => expect(patio).toHaveAttribute('data-lit'));
    await waitFor(() => expect(kitchen).toHaveAttribute('data-lit'));
    await waitFor(() => expect(patio.getAttribute('style')).not.toBe(kitchen.getAttribute('style')));
    expect(within(patio).getByText('Morning Light')).toBeInTheDocument();
    expect(within(patio).getByRole('link', { name: /Open playback on Patio/ })).toHaveAttribute('href', expect.stringMatching(/^\/playback\//));
    expect(within(kitchen).queryByText('Morning Light')).toBeNull();
  });

  // Verifies: FR-APP-016, FR-PLAY-007 (a speaker's own song lights neither its room nor hides its playback)
  it('leaves a room clear while one of its speakers plays on its own', async () => {
    // Garden plays on Attic lamp; Attic radio is in the same room. Kitchen's one speaker plays with its room.
    store.reset('playback-several');
    controls.setSpeakerOnline(MOCK_IDS.atticRadioSpeaker, true);
    renderPage('/speakers', { '/speakers': <SpeakersPage /> });
    const lamp = await row('Attic lamp');
    await waitFor(() => expect(paneOf('Kitchen')).toHaveAttribute('data-lit'));
    expect(lamp.closest('section')).not.toHaveAttribute('data-lit');
    expect(within(lamp).getByRole('link', { name: 'Open playback on Attic lamp' })).toHaveAttribute('href', expect.stringMatching(/^\/playback\//));
    const radio = await row('Attic radio');
    expect(within(radio).getByRole('button', { name: 'Play on Attic radio' })).toBeInTheDocument();
    // A speaker of the lit room says that it plays, with no second way to the same playback.
    const kitchen = await row('Kitchen');
    expect(within(kitchen).getByText('Playing')).toBeInTheDocument();
  });
});

describe('speakers page rows', { timeout: 20_000 }, () => {
  // Verifies: FR-DISC-005, FR-DISC-007 (offline in words, the last heartbeat for administrators only)
  it('words only the exceptions and gives the time to administrators alone', async () => {
    await renderList('speakers-admin');
    const left = await row('Living room left');
    expect(left).toHaveTextContent(/Offline, last seen \d\d:\d\d/);
    expect(within(left).queryByRole('button')).toBeNull();
    const kitchen = await row('Kitchen');
    expect(within(kitchen).getByText('Online')).toBeInTheDocument();
    expect(within(kitchen).getByRole('button', { name: 'Play on Kitchen' })).toBeInTheDocument();
  });

  // Verifies: FR-DISC-007 (User sees offline state), FR-SPKR-001
  it('says only "Offline" to a user and leaves the description to the speaker page', async () => {
    await renderList();
    const left = await row('Living room left');
    expect(left).toHaveTextContent('Offline');
    expect(left).not.toHaveTextContent('last seen');
    expect(screen.queryByText('Above the stove')).toBeNull();
  });

  // Verifies: FR-APP-002, NFR-APP-002 (search hit and miss; Clear search brings the panes back)
  it('filters the loaded rows and clears a search without a hit', async () => {
    const user = userEvent.setup();
    await renderList();
    const search = screen.getByRole('searchbox', { name: 'Search speakers' });
    await user.type(search, 'stove');
    expect(speaker('Kitchen')).toBeInTheDocument();
    expect(speaker('Deck')).toBeNull();
    await user.type(search, 'zzz');
    expect(screen.getByRole('heading', { name: "No speaker matches 'stovezzz'." })).toBeInTheDocument();
    // The field has its own clear button; the scene's comes after it.
    await user.click(screen.getAllByRole('button', { name: 'Clear search' }).at(-1)!);
    expect(speaker('Deck')).toBeInTheDocument();
  });

  // Verifies: FR-APP-002 (All, On and Off choose by connection)
  it('shows only the speakers that are off', async () => {
    const user = userEvent.setup();
    await renderList();
    const group = screen.getByRole('radiogroup', { name: 'Connection status' });
    expect(within(group).getByRole('radio', { name: 'All' })).toBeChecked();
    await user.click(within(group).getByRole('radio', { name: 'Off' }));
    expect(speaker('Living room left')).toBeInTheDocument();
    expect(speaker('Deck')).toBeNull();
  });

  // Verifies: FR-APP-009 (no speakers at all: what is missing, and for an administrator the way on)
  it('shows an empty scene, with a way to new speakers for administrators only', async () => {
    server.use(http.get('*/api/v1/speakers', () => HttpResponse.json({ items: [] })));
    store.reset('speakers');
    renderPage('/speakers', { '/speakers': <SpeakersPage /> });
    expect(await screen.findByRole('heading', { name: 'No speakers yet.' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Go to Pending speakers' })).toBeNull();
    expect(screen.queryByRole('searchbox')).toBeNull();
  });

  // Verifies: FR-APP-009, FR-SPKR-003 (new speakers are offered to those who may add them)
  it('tells administrators, and only them, about new speakers', async () => {
    await renderList('pending-several');
    expect(await screen.findByRole('link', { name: '4 new speakers found' })).toHaveAttribute('href', '/admin/pending-speakers');
  });

  // Verifies: FR-SPKR-003 (a user without the right is not offered new speakers)
  it('offers no new speakers to a user', async () => {
    await renderList();
    expect(screen.queryByRole('link', { name: /new speakers? found/ })).toBeNull();
  });
});

describe('speakers list beside the chosen speaker', { timeout: 20_000 }, () => {
  const Beside = () => {
    const { speakerId } = useParams();
    return <SpeakersPage beside={{ speakerId }} />;
  };
  /** Opens the path with the list on the left, and records the rows that scroll themselves into view. */
  async function openBeside(path: string): Promise<readonly string[]> {
    const scrolled: string[] = [];
    Element.prototype.scrollIntoView = vi.fn(function (this: Element) {
      scrolled.push(within(this as HTMLElement).getAllByRole('link')[0]!.textContent);
    });
    store.reset('speakers');
    renderPage(path, { '/speakers': <Beside />, '/speakers/:speakerId': <Beside /> });
    await waitFor(() => expect(document.querySelector('[aria-current="page"]')).not.toBeNull());
    return scrolled;
  }
  const original = Element.prototype.scrollIntoView;
  afterEach(() => {
    Element.prototype.scrollIntoView = original;
  });

  // Verifies: FR-APP-002 (BUG-104: a list the user already scrolls stays put when its first speaker opens by itself)
  it('does not move the list when it opens the first speaker on arrival', async () => {
    expect(await openBeside('/speakers')).toEqual([]);
  });

  // Verifies: FR-APP-002 (a speaker opened from elsewhere is brought into view in the list)
  it('scrolls to the row of a speaker that was opened by its address', async () => {
    expect(await openBeside(`/speakers/${MOCK_IDS.deckSpeaker}`)).toEqual(['Deck']);
  });
});
