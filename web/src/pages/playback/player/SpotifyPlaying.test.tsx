import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS } from '../../../mock/scenarios';
import { mockServerLifecycle, renderMotifApp, setupUser, WAIT } from '../../../test/mockApp';

const { store } = mockServerLifecycle('spotify-key');

const DECK = MOCK_IDS.deckSpotifySession;
const ATTIC = MOCK_IDS.atticSpotifySession;
const NO_TRACK = MOCK_IDS.livingRoomRightSpotifySession;
const SONG_URL = 'https://open.spotify.com/track/mockTrack0000000000001';

async function playing(sessionId: string, place: string) {
  renderMotifApp(`/playback/${sessionId}`);
  await screen.findByRole('heading', { level: 1, name: `Playback on ${place}` }, WAIT);
  return screen.getByRole('main');
}

const links = (inside: HTMLElement) =>
  [...inside.querySelectorAll<HTMLAnchorElement>('a[href^="https://open.spotify.com/"]')];

describe('A Spotify playback', { timeout: 30_000 }, () => {
  // Verifies: FR-AUDIO-004, FR-APP-016
  it('shows the song as a link to Spotify, the artist, the cover whole and the logo', async () => {
    const main = await playing(DECK, 'Deck');
    const title = await within(main).findByRole('link', { name: 'Paper Lanterns' }, WAIT);
    const region = within(main).getByRole('region', { name: 'Playback on Deck' });
    expect(within(region).getByText('The Invented Tides')).toBeInTheDocument();
    expect(within(region).getByRole('img', { name: 'Spotify' })).toBeInTheDocument();
    const listen = within(region).getByRole('link', { name: 'Listen on Spotify' });
    for (const link of [title, listen]) {
      expect(link).toHaveAttribute('href', SONG_URL);
      expect(link).toHaveAttribute('target', '_blank');
      expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    }
    const covers = [...main.querySelectorAll('[data-session-cover][data-spotify-cover] img')];
    expect(covers.map((cover) => cover.getAttribute('src'))).toContain(
      `/api/v1/playback/sessions/${DECK}/covers/${MOCK_IDS.deckSpotifyCover}`,
    );
  });

  // Verifies: FR-AUDIO-004, FR-PLAY-007
  it('offers Stop but no shuffle or repeat, no other place and no starter', async () => {
    const user = setupUser();
    const main = await playing(DECK, 'Deck');
    await within(main).findByRole('link', { name: 'Paper Lanterns' }, WAIT);
    const player = within(main).getByRole('region', { name: 'Playback on Deck' });
    expect(within(player).queryByRole('button', { name: /shuffle|repeat/i })).toBeNull();
    const speakers = within(main).getByRole('region', { name: 'Speakers' });
    await within(speakers).findByRole('list', { name: 'Speakers' }, WAIT);
    expect(within(speakers).queryByRole('button', { name: /^(Add|Take) / })).toBeNull();
    expect(main).toHaveTextContent(/Since \d\d:\d\d/);
    expect(main).not.toHaveTextContent(/started by|, since/i);
    expect(within(main).getByRole('slider')).toBeInTheDocument();
    await user.click(within(main).getByRole('button', { name: /^Stop/ }));
    await waitFor(() => expect(store.playback.find(DECK)).toBeUndefined(), WAIT);
  });

  // Verifies: FR-AUDIO-004
  it('shows as paused and says when the place becomes free', async () => {
    const main = await playing(ATTIC, 'Attic');
    const region = await within(main).findByRole('region', { name: 'Playback on Attic' }, WAIT);
    expect(await within(region).findByText('Paused', undefined, WAIT)).toBeInTheDocument();
    expect(region).toHaveTextContent(/If it stays paused, the place becomes free by itself at \d\d:\d\d\./);
    expect(within(region).getByRole('button', { name: /^Resume/ })).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-004, FR-APP-016
  it('pauses, resumes and skips in Spotify with the keys of the player', async () => {
    const user = setupUser();
    const main = await playing(DECK, 'Deck');
    const region = await within(main).findByRole('region', { name: 'Playback on Deck' }, WAIT);
    await user.click(await within(region).findByRole('button', { name: /^Pause/ }, WAIT));
    expect(await within(region).findByText('Paused', undefined, WAIT)).toBeInTheDocument();
    await user.click(await within(region).findByRole('button', { name: /^Resume/ }, WAIT));
    await within(region).findByRole('button', { name: /^Pause/ }, WAIT);
    expect(within(region).getByRole('button', { name: /^Previous/ })).toBeInTheDocument();
    await user.click(within(region).getByRole('button', { name: /^Next/ }));
    expect(await within(region).findByRole('link', { name: 'Mock song 2' }, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-004
  it('says that it plays from Spotify, without a link, while no song is named', async () => {
    const main = await playing(NO_TRACK, 'Living room right');
    const region = await within(main).findByRole('region', { name: 'Playback on Living room right' }, WAIT);
    expect(await within(region).findByText('Plays from Spotify', undefined, WAIT)).toBeInTheDocument();
    expect(within(region).getByRole('img', { name: 'Spotify' })).toBeInTheDocument();
    expect(links(region)).toEqual([]);
    // Spotify takes no control here, so none is offered.
    expect(within(region).queryByRole('button', { name: /pause|resume|next|previous/i })).toBeNull();
  });

  // Verifies: FR-PLAY-007
  it('puts the icon with its own link beside the song in the player bar', async () => {
    const user = setupUser();
    renderMotifApp('/speakers');
    const bar = await screen.findByRole('region', { name: 'Now playing' }, WAIT);
    await user.click(await within(bar).findByRole('button', { name: /^Deck: Paper Lanterns/ }, WAIT));
    const link = await within(bar).findByRole('link', { name: 'Listen on Spotify: Paper Lanterns' }, WAIT);
    expect(link).toHaveAttribute('href', SONG_URL);
    expect(link.closest(`a[href="/playback/${DECK}"]`)).toBeNull();
    expect(within(bar).getByRole('button', { name: /^Stop/ })).toBeInTheDocument();
  });
});
