import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import type { PlaybackSession } from '../../api';
import { useSession, useWishedPlayback } from '../../session/SessionContext';
import { FileSession, SKIPPED_SHOWN_MS } from './FileSession';
import { PlaybackSessionPage } from './PlaybackSessionPage';

/** Unsubscribes the request listeners of `recordNextBodies`, run after each test. */
const removeBodyListeners: Array<() => void> = [];

const { server, store, controls } = mockServerLifecycle('queue', {
  afterEach: () => {
    vi.restoreAllMocks();
    removeBodyListeners.splice(0).forEach((remove) => remove());
  },
});

const live = createStreamEmitter(store);

const PATIO = MOCK_IDS.patioFileSession;
const SESSION_PATH = `/playback/sessions/${PATIO}`;

function renderAt(scenario: MockScenarioName, sessionId: string = PATIO) {
  store.reset(scenario);
  // The position stands still unless a test moves the clock.
  const start = Date.now();
  controls.setMediaClock(() => start);
  return renderPage(`/playback/${sessionId}`, { '/playback/:sessionId': <PlaybackSessionPage /> });
}

const nothing = () => undefined;

/** The file view on a playback as it was first drawn: the page never draws what the server answers later. */
function FileSessionNeverDrawnAgain({ drawn }: { readonly drawn: PlaybackSession }) {
  const [first] = useState(drawn);
  const session = useWishedPlayback(first);
  return (
    <FileSession
      context={{
        session, originName: 'Patio', headingId: 'patio', isStarter: false, refresh: nothing, setSession: nothing, endAfterStop: nothing,
        markGone: nothing, markEnded: nothing, markFinishing: nothing, markStopRefused: nothing, markUnconfirmed: nothing, announce: nothing,
      }}
    />
  );
}

function PatioNeverDrawnAgain() {
  const { sessions, wishes } = useSession();
  const drawn = sessions.find((session) => session.id === PATIO);
  return drawn ? <FileSessionNeverDrawnAgain drawn={wishes.confirmed(drawn)} /> : null;
}

async function openPatio(scenario: MockScenarioName = 'queue') {
  renderAt(scenario);
  await screen.findByRole('heading', { level: 1, name: 'Playback on Patio' }, WAIT);
  await screen.findByText(/^Song \d of \d$/, undefined, WAIT);
}

const main = () => screen.getByRole('main');
const nowPlaying = () => within(main()).getByRole('region', { name: 'Playback on Patio' });
const button = (name: string | RegExp) => within(main()).findByRole('button', { name }, WAIT);

function liveRegionText(): string {
  return Array.from(document.querySelectorAll('main [aria-live="polite"]'))
    .map((node) => node.textContent ?? '')
    .join(' ');
}

function posts(operationId: string): number {
  return controls.getRequestLog().filter((entry) => entry.operationId === operationId).length;
}

/** Sets the repeat mode of the Patio session through the App API, as another client would. */
async function setRepeatElsewhere(mode: 'off' | 'all' | 'one') {
  const { incarnation } = (await (await globalThis.fetch(`http://localhost:3000/api/v1${SESSION_PATH}`)).json()) as {
    incarnation: number;
  };
  await setRepeatElsewhereHeld(mode, () => incarnation);
}

async function setRepeatElsewhereHeld(mode: 'off' | 'all' | 'one', incarnationNow: () => number) {
  const base = `http://localhost:3000/api/v1/playback/sessions/${PATIO}`;
  const response = await globalThis.fetch(`${base}/repeat`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ incarnation: incarnationNow(), mode }),
  });
  expect(response.status).toBe(200);
}

const errorBody = (code: string, message: string, details?: Record<string, unknown>) => ({
  error: { code, message, ...(details ? { details } : {}) },
});

describe('C6.9 file session controls (CD6 queue QU-1 to QU-6, QU-13, QU-14, E1 to E9)', { timeout: 30_000 }, () => {

  // Verifies: IR-AUDIO-003 (Stale next cannot skip a later session)
  it('E2 re-reads and retries a stale pause once while it still applies', async () => {
    const user = userEvent.setup();
    await openPatio();
    server.use(
      http.post(
        `*${SESSION_PATH}/pause`,
        () => HttpResponse.json(errorBody('stale_incarnation', 'Changed.', { currentIncarnation: 9 }), { status: 409 }),
        { once: true },
      ),
    );
    await user.click(await button('Pause playback on Patio'));
    await button('Resume playback on Patio');
    await waitFor(() => expect(liveRegionText()).toContain('Paused.'));
    expect(posts('pausePlayback')).toBe(1); // the second, real one reached the mock
    expect(screen.queryByText('The playback changed while you were looking at it.')).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-006, FR-APP-016, FR-AUDIO-017 (ADR 0145: Pause shows at once, a refusal takes it back)
  it('QU-3 Pause shows before the answer and goes back with the reason when it is refused', async () => {
    const user = userEvent.setup();
    await openPatio();
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.post(
        `*${SESSION_PATH}/pause`,
        async () => {
          await held;
          return HttpResponse.json(errorBody('internal_error', 'Broken.'), { status: 500 });
        },
        { once: true },
      ),
    );
    const toggle = await button('Pause playback on Patio');
    await user.click(toggle);
    expect(toggle).toHaveAccessibleName('Resume playback on Patio');
    expect(toggle).not.toHaveAttribute('data-pending');
    expect(liveRegionText()).not.toContain('Paused.');
    release();
    await within(main()).findByText(/Something went wrong on the server/, undefined, WAIT);
    expect(toggle).toHaveAccessibleName('Pause playback on Patio');
    expect(toggle).toHaveFocus();
  });

  // Verifies: FR-APP-006, FR-APP-016
  it('E9 gives the keys back by itself once the server answers again', async () => {
    const user = userEvent.setup();
    await openPatio();
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'], now: Date.now() });
    try {
      store.setFault(SESSION_PATH, { kind: 'network' });
      store.setFault(`${SESSION_PATH}/pause`, { kind: 'network' });
      await user.click(await button('Pause playback on Patio'));
      await within(main()).findAllByText('Available again once the server answers.', undefined, WAIT);
      store.setFault(SESSION_PATH, null);
      store.setFault(`${SESSION_PATH}/pause`, null);
      await act(() => vi.advanceTimersByTimeAsync(5000));
      await waitFor(() => expect(within(main()).queryByText('Available again once the server answers.')).toBeNull(), WAIT);
      expect(within(main()).queryByText("Can't reach the motif server.")).toBeNull();
      expect(await button('Pause playback on Patio')).not.toHaveAttribute('aria-disabled', 'true');
    } finally {
      vi.useRealTimers();
    }
  });

  // Verifies: IR-AUDIO-003 (Stale next cannot skip a later session)
  it('E2 never repeats a stale Next when the position moved: "The playback moved on to ..."', async () => {
    const user = userEvent.setup();
    await openPatio();
    server.use(
      http.post(
        `*${SESSION_PATH}/next`,
        () => {
          controls.advanceQueue(PATIO);
          return HttpResponse.json(errorBody('stale_incarnation', 'Changed.'), { status: 409 });
        },
        { once: true },
      ),
    );
    await user.click(await button('Play next song on Patio'));
    await waitFor(() => expect(liveRegionText()).toContain('The playback moved on to A Night in Tunisia.flac.'), WAIT);
    expect(posts('nextQueueItem')).toBe(0);
    expect(within(nowPlaying()).getByText('Song 4 of 6')).toBeInTheDocument();
  });

  /** The page has been open for `ms` since its last read; `played`: the server's position moved as far. */
  function elapse(ms: number, played: number) {
    const now = Date.now.bind(Date);
    const start = now();
    vi.spyOn(Date, 'now').mockImplementation(() => now() + ms);
    let clock = start;
    controls.setMediaClock(() => clock);
    clock += played;
  }

  /** The bodies of the Next requests that reach the network, in order. */
  function recordNextBodies(): unknown[] {
    const bodies: unknown[] = [];
    const listener = async ({ request }: { request: Request }) => {
      if (request.method === 'POST' && request.url.endsWith(`${SESSION_PATH}/next`)) {
        bodies.push(await request.clone().json());
      }
    };
    server.events.on('request:start', listener);
    removeBodyListeners.push(() => server.events.removeListener('request:start', listener));
    return bodies;
  }

  /** The first request of `path` is refused as stale after `change`. */
  function staleOnce(path: string, change: () => void | Promise<void>, code = 'stale_incarnation') {
    server.use(
      http.post(
        `*${SESSION_PATH}/${path}`,
        async () => {
          await change();
          return HttpResponse.json(errorBody(code, 'Changed.'), { status: 409 });
        },
        { once: true },
      ),
    );
  }

  // Verifies: IR-AUDIO-003: the file played on, so the action still applies
  it('E2 repeats a stale Next once when the file just played on, or only the repeat mode changed', async () => {
    const user = userEvent.setup();
    await openPatio();
    staleOnce('next', () => setRepeatElsewhere('all'));
    await user.click(await button('Play next song on Patio'));
    await within(nowPlaying()).findByText('Song 4 of 6', undefined, WAIT);
    elapse(60_000, 60_000);
    staleOnce('next', () => controls.bumpIncarnation(PATIO));
    await user.click(await button('Play next song on Patio'));
    await within(nowPlaying()).findByText('Song 5 of 6', undefined, WAIT);
    expect(posts('nextQueueItem')).toBe(2);
  });

  // Verifies: IR-AUDIO-003, FR-AUDIO-017: Next carries the queue revision and a stale one is re-read
  it('sends the queue revision with Next and retries once when a stale revision still applies', async () => {
    const user = userEvent.setup();
    await openPatio();
    const bodies = recordNextBodies();
    // Another user reorders (same count): Next still applies, so it is sent again with the new revision.
    staleOnce('next', () => controls.editQueueElsewhere(PATIO, { op: 'move', fromPosition: 4, toPosition: 5 }), 'stale_queue_revision');
    await user.click(await button('Play next song on Patio'));
    await within(nowPlaying()).findByText('Song 4 of 6', undefined, WAIT);
    await waitFor(() => expect(bodies).toHaveLength(2));
    const [first, second] = bodies as [{ queueRevision?: number }, { queueRevision?: number }];
    expect(typeof first.queueRevision).toBe('number');
    expect(second.queueRevision).toBeGreaterThan(first.queueRevision as number);
  });

  // Verifies: IR-AUDIO-003, FR-AUDIO-017: Next refused as stale never ends the playback unannounced
  it('does not retry a Next refused for a stale revision when the queue now ends at this file', async () => {
    const user = userEvent.setup();
    await openPatio();
    staleOnce(
      'next',
      () => {
        for (let i = 0; i < 3; i += 1) {
          controls.editQueueElsewhere(PATIO, { op: 'remove', position: 3 });
        }
      },
      'stale_queue_revision',
    );
    const bodies = recordNextBodies();
    await user.click(await button('Play next song on Patio'));
    await screen.findByText('The playback changed while you were looking at it.', undefined, WAIT);
    expect(bodies).toHaveLength(1);
    expect(screen.queryByText('Playback finished.')).not.toBeInTheDocument();
    expect(screen.queryByText(/while you were editing/)).not.toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-017 (Repeat), FR-APP-006
  it('Repeat cycles off, all, one, off; each mode shows at once and is announced with the answer', async () => {
    const user = userEvent.setup();
    await openPatio();
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.put(
        `*${SESSION_PATH}/repeat`,
        async () => {
          await gate;
        },
        { once: true },
      ),
    );
    const repeat = await button('Repeat is off on Patio. Switch to repeat all');
    expect(repeat).toHaveAttribute('aria-pressed', 'false');
    await user.click(repeat);
    expect(repeat).toHaveAccessibleName('Repeat all is on for Patio. Switch to repeat one');
    expect(repeat).toHaveAttribute('aria-pressed', 'true');
    expect(repeat).toHaveAttribute('data-repeat', 'all');
    expect(liveRegionText()).not.toContain('Repeat');
    // Nothing waits: no control is inert and none spins.
    for (const other of within(nowPlaying()).getAllByRole('button', { name: /on Patio/ })) {
      expect(other).not.toHaveAttribute('aria-disabled', 'true');
      expect(other).not.toHaveAttribute('data-pending');
    }
    release();
    await waitFor(() => expect(liveRegionText()).toContain('Repeat all is on.'));
    await user.click(repeat);
    await button('Repeat one is on for Patio. Switch repeat off');
    expect(repeat).toHaveAttribute('data-repeat', 'one');
    await waitFor(() => expect(liveRegionText()).toContain('Repeat one is on.'));
    await user.click(repeat);
    await button('Repeat is off on Patio. Switch to repeat all');
    await waitFor(() => expect(liveRegionText()).toContain('Repeat is off.'));
    expect(repeat).toHaveFocus();
    expect(posts('setRepeatMode')).toBe(3);
    // No track change: the same file at the same place, nothing said about it.
    expect(within(nowPlaying()).getByText('Song 3 of 6')).toBeInTheDocument();
    expect(liveRegionText()).not.toContain('Now playing');
  });

  // Verifies: FR-AUDIO-017, FR-APP-016 (ADR 0145: of quick presses on Repeat the last one wins)
  it('sends the last of two quick presses on Repeat with the state of the first answer', async () => {
    const user = userEvent.setup();
    await openPatio();
    const modes: string[] = [];
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.put(`*${SESSION_PATH}/repeat`, async ({ request }) => {
        modes.push(((await request.clone().json()) as { mode: string }).mode);
        if (modes.length === 1) await held;
        return undefined;
      }),
    );
    const repeat = await button('Repeat is off on Patio. Switch to repeat all');
    await user.click(repeat);
    await user.click(repeat);
    release();
    await waitFor(() => expect(liveRegionText()).toContain('Repeat one is on.'), WAIT);
    // No third request: the second one was not refused as stale.
    expect(modes).toEqual(['all', 'one']);
    expect(repeat).toHaveAttribute('data-repeat', 'one');
  });

  // Verifies: FR-AUDIO-017, FR-APP-016 (BUG-118: an answer counts for the next press before it is drawn)
  it('sends a second Repeat with the first answer while the page still draws the old state', async () => {
    renderPage('/rooms', { '/rooms': <PatioNeverDrawnAgain /> }, { scenario: 'queue' });
    const modes: string[] = [];
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.put(`*${SESSION_PATH}/repeat`, async ({ request }) => {
        modes.push(((await request.clone().json()) as { mode: string }).mode);
        if (modes.length === 1) await held;
        return undefined;
      }),
    );
    const repeat = await screen.findByRole('button', { name: /^Repeat is off/ }, WAIT);
    await userEvent.click(repeat);
    await userEvent.click(repeat);
    release();
    await waitFor(() => expect(store.getPlaybackSessions().find((s) => s.id === PATIO)?.file?.repeatMode).toBe('one'), WAIT);
    expect(modes).toEqual(['all', 'one']);
  });

  // Verifies: FR-AUDIO-017, FR-APP-006 (QU-5: Next ends the playback only when its key said so)
  it('does not end the playback with a Next pressed under a Repeat that is refused', async () => {
    const user = userEvent.setup();
    await openPatio('queue-last-item');
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.put(`*${SESSION_PATH}/repeat`, async () => {
        await held;
        return HttpResponse.json(errorBody('internal_error', 'Broken.'), { status: 500 });
      }),
    );
    await user.click(await button('Repeat is off on Patio. Switch to repeat all'));
    await user.click(await button('Play next song on Patio'));
    release();
    await within(main()).findByText(/Something went wrong on the server/, undefined, WAIT);
    await button('Finish playback on Patio: there is no next song');
    expect(posts('nextQueueItem')).toBe(0);
  });

  // Verifies: FR-AUDIO-017 (Next at end)
  it('QU-5 Next at the last song reads "Finish playback", ends the playback and says "Playback finished."', async () => {
    const user = userEvent.setup();
    await openPatio('queue-last-item');
    await live.whenOpen();
    const finish = await button('Finish playback on Patio: there is no next song');
    expect(within(nowPlaying()).queryByText(/This is the last song/)).not.toBeInTheDocument();
    await user.click(finish);
    await screen.findByText('Playback finished.', undefined, WAIT);
    expect(screen.getByRole('heading', { level: 1, name: 'Playback on Patio' })).toBeInTheDocument();
    expect(within(main()).queryByRole('region', { name: 'Playback on Patio' })).not.toBeInTheDocument();
    expect(within(main()).getByRole('link', { name: 'Go to Home' })).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-017 (Natural end)
  describe('QU-6 the last song ends by itself', () => {
    const FINISHED = 'Playback finished.';
    const GONE = 'This playback has ended or is no longer available to you.';
    const LENGTH = 60_000;

    /** The last file, known to last a minute, `left` ms before its end as this tab last read it. */
    async function openAt(left: number) {
      await openPatio('queue-last-item');
      await live.whenOpen();
      controls.setMediaDuration(PATIO, 5, LENGTH);
      controls.setPausePosition(PATIO, LENGTH - left);
      // D-231: the playing file of known length can be moved, so its progress is a slider.
      const bar = await within(nowPlaying()).findByRole('slider', { name: /^Position in / }, WAIT);
      const seconds = String((LENGTH - left) / 1000).padStart(2, '0');
      const shown = left === 0 ? '1:00' : `0:${seconds}`;
      await waitFor(() => expect(bar).toHaveAttribute('aria-valuetext', `${shown} of 1:00`), WAIT);
    }

    it('reads finished after a 404, announced once', async () => {
      await openAt(0);
      controls.endCurrentFile(PATIO);
      await screen.findByText(FINISHED, undefined, WAIT);
      expect(screen.queryByText(GONE)).not.toBeInTheDocument();
      await waitFor(() => expect(liveRegionText()).toContain('Playback has ended.'));
    });
  });

  // Verifies: FR-AUDIO-014 (Later item fails), FR-APP-016 (D-207: trail and item error)
  it('QU-7 each row names where its file comes from; a skipped item stays with its own error', async () => {
    await openPatio();
    const queue = within(main()).getByRole('region', { name: 'Queue' });
    expect(await within(queue).findAllByText('Music / Jazz / Live', undefined, WAIT)).toHaveLength(3);
    const skipped = within(queue).getByRole('row', {
      name: 'Skipped: it could not be read, Night Drive.ogg, song 2 of 6',
    });
    expect(within(skipped).getByText('Skipped: it could not be read')).toBeInTheDocument();
    expect(within(skipped).getByText('Music / Rock')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-014 (Later item fails)
  it('QU-13 the notice of a skipped song goes by itself, its row stays', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      await openPatio();
      await screen.findByText('Skipped Night Drive.ogg: it could not be read.', undefined, WAIT);
      await act(() => vi.advanceTimersByTimeAsync(SKIPPED_SHOWN_MS));
      expect(screen.queryByText('Skipped Night Drive.ogg: it could not be read.')).toBeNull();
      expect(within(main()).getByText('Skipped: it could not be read')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  /** A song's row by its place: the list draws one unnamed placeholder row for a moment before its rows. */
  const queueRow = (queue: HTMLElement, position: number) =>
    waitFor(() => {
      const row = queue.querySelector<HTMLElement>(`[role="row"][data-key="${position}"]`);
      expect(row).not.toBeNull();
      return row!;
    }, WAIT);

  /** The bodies of the presses on a song that reach the network; `change` happens before the first is refused as stale. */
  async function pressStale(change: () => void, position: number) {
    const user = userEvent.setup();
    await openPatio();
    const bodies: unknown[] = [];
    server.use(
      http.post(
        `*${SESSION_PATH}/play-item`,
        async ({ request }) => {
          bodies.push(await request.clone().json());
          if (bodies.length > 1) return undefined;
          change();
          return HttpResponse.json(errorBody('stale_incarnation', 'Changed.'), { status: 409 });
        },
      ),
    );
    const queue = within(main()).getByRole('region', { name: 'Queue' });
    await user.click(await queueRow(queue, position));
    return bodies;
  }

  // Verifies: IR-AUDIO-003, FR-AUDIO-017 (a chosen song, queue unchanged)
  it('a press on a song is sent once more after a stale incarnation when the queue is the same', async () => {
    const bodies = await pressStale(() => controls.bumpIncarnation(PATIO), 0);
    await within(nowPlaying()).findByText('Song 1 of 6', undefined, WAIT);
    expect(bodies).toHaveLength(2);
    const [first, second] = bodies as [{ queueRevision: number; incarnation: number }, { queueRevision: number; incarnation: number }];
    expect(second.queueRevision).toBe(first.queueRevision);
    expect(second.incarnation).toBeGreaterThan(first.incarnation);
    await waitFor(() => expect(liveRegionText()).toContain('Now playing Highway Song.mp3.'));
  });

  // Verifies: IR-AUDIO-003 (an old position never plays a song of a newer queue)
  it('a press on a song is not repeated when the queue changed, which is shown with a notice', async () => {
    const bodies = await pressStale(() => controls.editQueueElsewhere(PATIO, { op: 'remove', position: 3 }), 4);
    await screen.findByText('The queue below is the current one. Nothing was played.', undefined, WAIT);
    expect(bodies).toHaveLength(1);
    expect(within(nowPlaying()).getByText('Song 3 of 5')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-017 (a chosen song that cannot be opened changes nothing)
  it('says that a chosen file cannot be played and leaves the current one marked', async () => {
    const user = userEvent.setup();
    await openPatio();
    controls.failQueueItem(PATIO, 3, 'corrupt');
    const queue = within(main()).getByRole('region', { name: 'Queue' });
    await user.click(await queueRow(queue, 3));
    expect(await within(queue).findByText("This song can't be played.", undefined, WAIT)).toBeInTheDocument();
    expect(within(queue).getByText('Nothing was changed.')).toBeInTheDocument();
    expect(await queueRow(queue, 2)).toHaveAttribute('aria-current', 'true');
  });

  // Verifies: FR-PLAY-007 (D-207, D-224: the view words the end by the last endReason it read)
  it('PB-16 the ended state follows the endReason read while the session was ending', async () => {
    renderAt('queue', MOCK_IDS.kitchenSession);
    await screen.findByRole('heading', { level: 1, name: 'Playback on Kitchen' }, WAIT);
    await live.whenOpen();
    controls.setSessionState(MOCK_IDS.kitchenSession, { sourceStatus: 'reconnect_wait' });
    await within(main()).findByText(/^Phone disconnected\. It can reconnect/, undefined, WAIT);
    controls.setSessionState(MOCK_IDS.kitchenSession, { lifecycle: 'ending' });
    await screen.findByText('The phone did not come back, so playback ended.', undefined, WAIT);
    expect(screen.queryByText('This playback has already ended.')).not.toBeInTheDocument();
  });

  // Verifies: FR-PLAY-007
  it('D-270 names the folder of the current song beside its library', async () => {
    const user = userEvent.setup();
    await openPatio();
    const queue = within(main()).getByRole('region', { name: 'Queue' });
    await user.click(await queueRow(queue, 0));
    expect(await within(main()).findByText('Music · Rock', undefined, WAIT)).toBeInTheDocument();
    await user.click(await queueRow(queue, 3));
    expect(await within(main()).findByText('Music · Live', undefined, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-017 (D-282: a playback whose library is away says that it waits, never "Phone disconnected")
  it('QU-13 says that the music is not reachable, how long it waits, and why it ended', async () => {
    await openPatio();
    await live.whenOpen();
    controls.setSessionState(PATIO, { sourceStatus: 'reconnect_wait' });
    await within(main()).findByText(/^The music is not reachable right now\..* and waits (10:00|9:5\d) longer\.$/, undefined, WAIT);
    expect(within(main()).getByRole('button', { name: 'Stop playback on Patio' })).toBeInTheDocument();
    expect(within(main()).getAllByText('Available once the music is reachable again.')[0]).toBeInTheDocument();
    expect(screen.queryByText(/Phone disconnected/)).not.toBeInTheDocument();
    controls.setSessionState(PATIO, { lifecycle: 'ending' });
    await screen.findByText('The music was not reachable for too long, so playback ended.', undefined, WAIT);
  });

  it('QU-13 a failing source: "Source failed", no transport, Stop stays', async () => {
    await openPatio();
    await live.whenOpen();
    controls.setSessionState(PATIO, { sourceStatus: 'source_error' });
    await screen.findByText('Playback ended because a song could not be read.', undefined, WAIT);
    expect(within(main()).queryByRole('button', { name: /Pause playback|Play next song/ })).not.toBeInTheDocument();
    expect(within(main()).getByRole('button', { name: 'Stop playback on Patio' })).toBeInTheDocument();
    expect(within(main()).getByText('Source failed')).toBeInTheDocument();
  });

  // Verifies: FR-APP-003 (Rights change while the page is open)
  it('QU-14 no right: the session answers 404 and the page is "Page not found" with no file control', async () => {
    server.use(
      http.get(`*${SESSION_PATH}`, () => HttpResponse.json(errorBody('not_found', 'Not found.'), { status: 404 })),
      // Nor does the list hold it: a playback that was listed before its read answers 404 has ended (PB-16).
      http.get('*/playback/sessions', () => HttpResponse.json({ items: [] })),
    );
    renderAt('queue');
    await screen.findByRole('heading', { level: 1, name: 'Page not found' }, WAIT);
    expect(within(main()).queryByRole('button', { name: /Pause playback/ })).not.toBeInTheDocument();
    expect(within(main()).queryByRole('region', { name: 'Playback on Patio' })).not.toBeInTheDocument();
  });

  describe('E1 to E9: errors of Pause, Resume and Next', () => {

    it('E7 an unlisted 409 shows "The server refused this request." and re-reads, no retry', async () => {
      const user = userEvent.setup();
      await openPatio();
      server.use(
        http.post(
          `*${SESSION_PATH}/resume`,
          () => HttpResponse.json(errorBody('not_paused', 'Not paused.'), { status: 409 }),
          { once: true },
        ),
      );
      // Resume is not offered while playing; a race reaches it. Pause first, then refuse the resume.
      await user.click(await button('Pause playback on Patio'));
      await user.click(await button('Resume playback on Patio'));
      await screen.findByText('The server refused this request.', undefined, WAIT);
      expect(posts('resumePlayback')).toBe(0);
      expect(await button('Resume playback on Patio')).toBeInTheDocument();
    });
  });

  describe('Live reads (QU-16, live-updates queue, library and rights rows)', () => {
    const since = () => Date.now();
    const readAfter = (operationId: string, at: number) =>
      controls.getRequestLog().filter((entry) => entry.operationId === operationId && entry.at >= at).length;

    it('a queue event runs the paired read and repeats the lagging session half once', async () => {
      await openPatio();
      await live.whenOpen();
      await new Promise((resolve) => setTimeout(resolve, 100));
      const real = store.getPlaybackSessions().find((s) => s.id === PATIO)!;
      const lagging = { ...real, file: { ...real.file!, queueRevision: real.file!.queueRevision - 1 } };
      let served = 0;
      server.use(
        http.get(
          `*${SESSION_PATH}`,
          () => {
            served += 1;
            return HttpResponse.json(lagging);
          },
          { once: true },
        ),
      );
      const at = since();
      live.changed('queue', PATIO);
      await waitFor(() => expect(served).toBe(1), WAIT);
      // The lagging session half is read again (the real handler logs it), with the queue read.
      await waitFor(() => expect(readAfter('getPlaybackSession', at)).toBe(1), WAIT);
      expect(readAfter('getQueue', at)).toBeGreaterThanOrEqual(1);
    });
  });

  describe('Seek on the progress slider (FEAT-119, D-231)', () => {
    const slider = () => within(main()).findByRole('slider', { name: 'Position in Stadium Lights.m4a' }, WAIT);
    const shownAt = async (text: string) =>
      waitFor(async () => expect(await slider()).toHaveAttribute('aria-valuetext', `${text} of 4:05`), WAIT);
    const serverPosition = () => store.getPlaybackSessions().find((s) => s.id === PATIO)?.file?.mediaPositionMs;

    // Verifies: FR-APP-016, FR-AUDIO-017 (paused stays paused at the new position)
    it('seeks once per key run and shows the position the server returned', async () => {
      const user = userEvent.setup();
      await openPatio('queue-paused');
      (await slider()).focus();
      await user.keyboard('{PageUp}{ArrowRight}');
      expect(await slider()).toHaveAttribute('aria-valuetext', '2:33 of 4:05');
      await waitFor(() => expect(posts('seekPlayback')).toBe(1), WAIT);
      await waitFor(() => expect(serverPosition()).toBe(153_000), WAIT);
      await shownAt('2:33');
      expect(await button('Resume playback on Patio')).toBeInTheDocument();
      expect(await slider()).toHaveFocus();
    });

    // Verifies: FR-APP-016 (a running seek blocks the transport buttons, the slider keeps focus)
    it('disables the transport buttons while a seek is in flight and enables them after', async () => {
      const user = userEvent.setup();
      await openPatio('queue-paused');
      let release: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => {
        release = resolve;
      });
      server.use(
        http.post(`*${SESSION_PATH}/seek`, async () => {
          await gate;
          return undefined;
        }, { once: true }),
      );
      (await slider()).focus();
      await user.keyboard('{ArrowRight}');
      const resume = await button('Resume playback on Patio');
      await waitFor(() => expect(resume).toHaveAttribute('aria-disabled', 'true'), WAIT);
      expect(await slider()).toHaveFocus();
      release();
      await waitFor(() => expect(resume).not.toHaveAttribute('aria-disabled', 'true'), WAIT);
    });

    // Verifies: IR-AUDIO-003 (a stale seek is retried once, only within the same file)
    it('retries a stale seek once for the same file and drops it when the file moved on', async () => {
      const user = userEvent.setup();
      await openPatio('queue-paused');
      staleOnce('seek', () => controls.bumpIncarnation(PATIO));
      (await slider()).focus();
      await user.keyboard('{PageUp}');
      await waitFor(() => expect(serverPosition()).toBe(143_000), WAIT);
      expect(posts('seekPlayback')).toBe(1);

      staleOnce('seek', () => controls.advanceQueue(PATIO));
      (await slider()).focus();
      await user.keyboard('{End}');
      await within(nowPlaying()).findByText('Song 4 of 6', undefined, WAIT);
      await screen.findByText('The playback changed while you were looking at it.', undefined, WAIT);
      expect(posts('seekPlayback')).toBe(1);
    });

    // Verifies: FR-APP-006 (never optimistic: a refusal shows its notice and the bar snaps back)
    it('shows the refusal and snaps back to the position the server keeps', async () => {
      const user = userEvent.setup();
      await openPatio('queue-paused');
      server.use(
        http.post(
          `*${SESSION_PATH}/seek`,
          () => HttpResponse.json(errorBody('seek_unavailable', 'No length.'), { status: 409 }),
          { once: true },
        ),
      );
      (await slider()).focus();
      await user.keyboard('{PageUp}');
      await screen.findByText('This song cannot be moved within, because its length is not known.', undefined, WAIT);
      await shownAt('1:23');
    });

    // Verifies: FR-APP-016 (display only without a known duration)
    it('stays a slider while Resume runs and is absent for a file of unknown length', async () => {
      const user = userEvent.setup();
      await openPatio('queue-paused');
      let release: () => void = () => undefined;
      server.use(
        http.post(`*${SESSION_PATH}/resume`, () => new Promise<undefined>((resolve) => (release = () => resolve(undefined))), {
          once: true,
        }),
      );
      await slider();
      await user.click(await button('Resume playback on Patio'));
      await button('Pause playback on Patio');
      expect(within(main()).getByRole('slider', { name: /^Position in / })).toBeInTheDocument();
      release();
      await slider();
      controls.setMediaDuration(PATIO, 2, null);
      await waitFor(() => expect(within(main()).queryByRole('slider', { name: /^Position in / })).not.toBeInTheDocument(), WAIT);
    });
  });
});
