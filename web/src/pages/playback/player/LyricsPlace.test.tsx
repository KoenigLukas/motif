import { screen, waitFor } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import type { MusicLyrics } from '../../../api';
import { createErrorResponse } from '../../../mock/routes/common';
import { MOCK_IDS } from '../../../mock/scenarios';
import { mockServerLifecycle, renderPage, setupUser, WAIT } from '../../../test/mockApp';
import { PlaybackSessionPage } from '../PlaybackSessionPage';

const { server, store, controls } = mockServerLifecycle('queue');

async function open(lyrics: MusicLyrics) {
  store.reset('queue');
  // Only a song whose length is known can be moved.
  controls.setMediaDuration(MOCK_IDS.patioFileSession, store.playback.sessions.find(({ id }) => id === MOCK_IDS.patioFileSession)!.file!.currentPosition!, 3_600_000);
  const sought: unknown[] = [];
  let asked = 0;
  server.use(
    http.get('*/api/v1/music/lyrics', () => {
      asked += 1;
      return HttpResponse.json(lyrics);
    }),
    http.post('*/api/v1/playback/sessions/:id/seek', async ({ request }) => {
      sought.push(await request.json());
      return new HttpResponse(null, { status: 503 });
    }),
  );
  renderPage(`/playback/${MOCK_IDS.patioFileSession}`, { '/playback/:sessionId': <PlaybackSessionPage /> });
  await waitFor(() => expect(asked).toBeGreaterThan(0), WAIT);
  return { user: setupUser(), sought };
}

describe('the words of a song on Playing', { timeout: 30_000 }, () => {
  // Verifies: FR-APP-016
  it('marks the line sung now and plays from a pressed line', async () => {
    const { user, sought } = await open({ timed: true, lines: [{ atMs: 0, text: 'First' }, { atMs: 3_500_000, text: 'Last' }] });
    await user.click(await screen.findByRole('button', { name: 'Show lyrics' }, WAIT));
    await waitFor(() => expect(screen.getByText('First').closest('li')).toHaveAttribute('aria-current', 'true'), WAIT);
    await user.click(screen.getByText('Last'));
    await waitFor(() => expect(sought).toEqual([expect.objectContaining({ positionMs: 3_500_000 })]), WAIT);
    await user.click(screen.getByRole('button', { name: 'Show cover' }));
    expect(screen.queryByText('First')).toBeNull();
  });

  // Verifies: FR-APP-016
  it('names the service the words come from', async () => {
    const { user } = await open({ timed: false, lines: [{ text: 'First' }], source: 'lrclib' });
    await user.click(await screen.findByRole('button', { name: 'Show lyrics' }, WAIT));
    expect(await screen.findByText('Lyrics from LRCLIB', undefined, WAIT)).toBeVisible();
  });

  // Verifies: FR-APP-016
  it('has no key for them when the song has none', async () => {
    await open({ timed: false, lines: [] });
    await screen.findByRole('button', { name: /^Pause/ }, WAIT);
    expect(screen.queryByRole('button', { name: 'Show lyrics' })).toBeNull();
  });

  // Verifies: FR-APP-016
  it('asks once more with the newer playback when a pressed line met an older one', async () => {
    const { user } = await open({ timed: true, lines: [{ atMs: 0, text: 'First' }, { atMs: 60_000, text: 'Next' }] });
    const asked: number[] = [];
    server.use(
      http.post('*/api/v1/playback/sessions/:id/seek', async ({ request }) => {
        asked.push(((await request.clone().json()) as { incarnation: number }).incarnation);
        if (asked.length > 1) return undefined;
        store.playback.sessions.find(({ id }) => id === MOCK_IDS.patioFileSession)!.incarnation += 1;
        return createErrorResponse('stale_incarnation');
      }),
    );
    await user.click(await screen.findByRole('button', { name: 'Show lyrics' }, WAIT));
    await user.click(await screen.findByText('Next', undefined, WAIT));
    await waitFor(() => expect(asked).toHaveLength(2), WAIT);
    expect(asked[1]).toBe(asked[0]! + 1);
  });
});
