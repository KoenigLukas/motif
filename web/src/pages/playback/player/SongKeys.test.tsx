import { screen, waitFor, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS } from '../../../mock/scenarios';
import { mockServerLifecycle, renderPage, setupUser, WAIT } from '../../../test/mockApp';
import { PlaybackSessionPage } from '../PlaybackSessionPage';

const { server, store } = mockServerLifecycle('queue');

function open() {
  store.reset('queue');
  renderPage(`/playback/${MOCK_IDS.patioFileSession}`, { '/playback/:sessionId': <PlaybackSessionPage /> });
  return setupUser();
}

describe('the keys of the song on Playing', { timeout: 30_000 }, () => {
  // Verifies: FR-APP-016
  it('makes the playing song a favourite, and takes it back when the server refuses', async () => {
    const user = open();
    const heart = await screen.findByRole('button', { name: /^Favourite: / }, WAIT);
    await user.click(heart);
    expect(heart).toHaveAttribute('aria-pressed', 'true');
    server.use(http.put('*/api/v1/music/favourites', () => HttpResponse.json({ code: 'internal_error', message: 'x' }, { status: 500 })));
    await user.click(heart);
    await waitFor(() => expect(heart).toHaveAttribute('aria-pressed', 'true'), WAIT);
  });

  // Verifies: FR-AUDIO-003 (the format, the size and the place of the file of the playing song)
  it('says what is known of the playing song', async () => {
    const user = open();
    await user.click(await screen.findByRole('button', { name: /^More actions for / }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: 'About this song' }, WAIT));
    const dialog = within(await screen.findByRole('dialog', undefined, WAIT));
    expect(await dialog.findByText(/^FLAC · .*MB$/, undefined, WAIT)).toBeInTheDocument();
    expect(dialog.getByText(/ \/ .*\.flac$/)).toBeInTheDocument();
  });

  // Verifies: FR-APP-016
  it('keeps the whole queue as a new playlist', async () => {
    const user = open();
    const bodies: { name?: string; selection?: { songs?: unknown[] } }[] = [];
    server.events.on('request:start', ({ request }) => {
      if (request.method === 'POST' && request.url.endsWith('/music/playlists')) void request.clone().json().then((body) => bodies.push(body as object));
    });
    await user.click(await screen.findByRole('button', { name: /^More actions for / }, WAIT));
    await user.click(await screen.findByRole('menuitem', { name: 'Keep queue as playlist…' }, WAIT));
    const dialog = within(await screen.findByRole('dialog', undefined, WAIT));
    await user.type(dialog.getByRole('textbox'), 'Tonight');
    await user.click(dialog.getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(bodies).toHaveLength(1), WAIT);
    expect(bodies[0]?.name).toBe('Tonight');
    expect(bodies[0]?.selection?.songs).toHaveLength(6);
  });
});
