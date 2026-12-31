import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { delay, http, HttpResponse } from 'msw';
import { describe, expect, it, vi } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../mock/scenarios';
import { failures, findFailure, mockServerLifecycle, renderMotifApp, WAIT } from '../test/mockApp';

const { server, store, controls } = mockServerLifecycle('queue', {
  afterEach: () => {
    vi.restoreAllMocks();
  },
});

const PBAR = { name: 'Now playing' } as const;
const PATIO = MOCK_IDS.patioFileSession;
const NEXT = { name: 'Play next song on Patio' } as const;

function renderApp(scenario: MockScenarioName) {
  store.reset(scenario);
  controls.endPlaybackSession(MOCK_IDS.kitchenSession);
  renderMotifApp('/rooms');
}

async function bar(): Promise<HTMLElement> {
  const region = await screen.findByRole('region', PBAR, WAIT);
  await waitFor(() => expect(region.querySelector('b')).not.toBeNull(), WAIT);
  return region;
}

const staleResponse = () =>
  HttpResponse.json(
    { error: { code: 'stale_incarnation', message: 'stale', details: { currentIncarnation: 99 } } },
    { status: 409 },
  );

const operations = () => controls.getRequestLog().map((r) => r.operationId);

/** Sets the repeat mode of the Patio session through the App API, as another client would. */
async function setRepeat(mode: 'off' | 'all' | 'one') {
  const base = 'http://localhost:3000/api/v1/playback/sessions';
  const session = (await (await globalThis.fetch(`${base}/${PATIO}`)).json()) as { incarnation: number };
  const response = await globalThis.fetch(`${base}/${PATIO}/repeat`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ incarnation: session.incarnation, mode }),
  });
  expect(response.status).toBe(200);
}

describe('The transport of the player bar', { timeout: 20_000 }, () => {

  // Verifies: FR-PLAY-010 (the last song with repeat off)
  it('disables Next on the last song with a description, and sends nothing when pressed', async () => {
    renderApp('queue-last-item');
    const region = await bar();
    const next = within(region).getByRole('button', NEXT);
    expect(next).toHaveAttribute('aria-disabled', 'true');
    expect(next).toHaveAccessibleDescription('This is the last song');
    controls.clearRequestLog();
    await userEvent.click(next);
    await delay(100);
    expect(operations()).not.toContain('nextQueueItem');
  });

  // Verifies: FR-PLAY-010 (a stale answer is retried once when Next still applies)
  it('retries Next once after a stale incarnation when the position is unchanged', async () => {
    renderApp('queue');
    const region = await bar();
    let calls = 0;
    server.use(
      http.post('*/playback/sessions/:sessionId/next', () => {
        calls += 1;
        return calls === 1 ? staleResponse() : undefined;
      }),
    );
    await userEvent.click(within(region).getByRole('button', NEXT));
    await within(region).findByText('A Night in Tunisia.flac', undefined, WAIT);
    expect(calls).toBe(2);
    expect(failures()).toHaveLength(0);
  });

  // Verifies: FR-PLAY-010 (BUG-185: the read after a stale answer gives way to a newer one, which an event starts)
  it('sends Next again with the new incarnation when a live update overtakes the re-read', async () => {
    renderApp('queue-paused');
    const region = await bar();
    const session = store.playback.find(PATIO)!;
    const sent: unknown[] = [];
    let isOvertaken = false;
    server.use(
      http.post('*/playback/sessions/:sessionId/next', async ({ request }) => {
        sent.push(((await request.clone().json()) as { incarnation: number }).incarnation);
        if (sent.length === 1) {
          // Another client's change, which this tab has not heard of.
          session.incarnation += 1;
          session.file = { ...session.file!, repeatMode: 'all' };
        }
        return undefined;
      }),
      http.get('*/playback/sessions', async ({ request }) => {
        if (sent.length === 1 && !isOvertaken) {
          isOvertaken = true;
          store.playback.emitChanged(session);
          await new Promise((resolve) => request.signal.addEventListener('abort', resolve));
        }
        return undefined;
      }),
    );
    const before = session.incarnation;
    await userEvent.click(within(region).getByRole('button', NEXT));
    await within(region).findByText('A Night in Tunisia.flac', undefined, WAIT);
    expect(isOvertaken).toBe(true);
    expect(sent).toEqual([before, before + 1]);
    expect(failures()).toHaveLength(0);
  });

  // Verifies: FR-PLAY-010 (no second skip when someone else already moved on)
  it('sends no second Next when the re-read shows another file', async () => {
    renderApp('queue');
    const region = await bar();
    let calls = 0;
    server.use(
      http.post('*/playback/sessions/:sessionId/next', () => {
        calls += 1;
        controls.advanceQueue(PATIO);
        return staleResponse();
      }),
    );
    await userEvent.click(within(region).getByRole('button', NEXT));
    await within(region).findByText('A Night in Tunisia.flac', undefined, WAIT);
    expect(calls).toBe(1);
    expect(failures()).toHaveLength(0);
  });

  // Verifies: FR-PLAY-010, IR-AUDIO-003 (a restart keeps the position number; a mis-tap never ends playback)
  it.each(['a restart', 'another itemCount', 'repeat switched off at the last song'])(
    'sends no second Next when the re-read shows %s',
    async (change) => {
      const last = change === 'repeat switched off at the last song';
      renderApp(last ? 'queue-last-item' : 'queue-paused');
      const region = await bar();
      if (last) {
        await setRepeat('all');
        await waitFor(
          () => expect(within(region).getByRole('button', NEXT)).not.toHaveAttribute('aria-disabled'),
          WAIT,
        );
      }
      let calls = 0;
      server.use(
        http.post('*/playback/sessions/:sessionId/next', async () => {
          calls += 1;
          if (last) {
            await setRepeat('off');
          } else if (change === 'a restart') {
            controls.setPausePosition(PATIO, 0);
          } else {
            controls.editQueueElsewhere(PATIO, { op: 'remove', position: 5 });
          }
          return staleResponse();
        }),
      );
      const next = within(region).getByRole('button', NEXT);
      await userEvent.click(next);
      await waitFor(() => expect(calls).toBe(1), WAIT);
      await waitFor(() => expect(within(region).getByRole('button', NEXT)).not.toHaveAttribute('data-pending'), WAIT);
      expect(calls).toBe(1);
    },
  );

  // Verifies: FR-AUDIO-017 (Previous carries the incarnation; the drawn order of the controls)
  it('goes back with Previous and keeps the order shuffle, previous, play, next, repeat, stop', async () => {
    renderApp('queue');
    const region = await bar();
    expect(within(region).getAllByRole('button').map((b) => b.getAttribute('aria-label'))).toEqual([
      'Shuffle is off on Patio. Switch it on',
      'Previous song on Patio',
      'Pause playback on Patio',
      'Play next song on Patio',
      'Repeat is off on Patio. Switch to repeat all',
      'Stop playback on Patio',
    ]);
    controls.clearRequestLog();
    await userEvent.click(within(region).getByRole('button', { name: 'Previous song on Patio' }));
    await waitFor(() => expect(operations()).toContain('previousQueueItem'), WAIT);
    expect(failures()).toHaveLength(0);
  });

  // Verifies: FR-APP-016, FR-APP-006 (QU-15: Repeat shows at once, goes back when refused, and lets Next go on)
  it('switches Repeat at once, sends it, and takes a refused one back with the reason', async () => {
    renderApp('queue-last-item');
    const region = await bar();
    const repeat = () => within(region).getByRole('button', { name: /^Repeat/ });
    expect(repeat()).toHaveAttribute('aria-pressed', 'false');
    await userEvent.click(repeat());
    expect(repeat()).toHaveAccessibleName(/^Repeat all is on/);
    expect(within(region).getByRole('button', NEXT)).not.toHaveAttribute('aria-disabled');
    await waitFor(() => expect(operations()).toContain('setRepeatMode'), WAIT);
    await screen.findByText('Repeat all is on.', undefined, WAIT);
    server.use(
      http.put('*/playback/sessions/:sessionId/repeat', () =>
        HttpResponse.json({ error: { code: 'internal', message: 'x' } }, { status: 500 }),
      ),
    );
    await userEvent.click(repeat());
    await findFailure();
    expect(repeat()).toHaveAccessibleName(/^Repeat all is on/);
  });

  // Verifies: FR-APP-016, FR-AUDIO-014 (QU-15: the last of quick presses is what the queue gets)
  it('switches Shuffle with each press and sends the first and the last', async () => {
    renderApp('queue');
    const region = await bar();
    const sent: unknown[] = [];
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.post('*/playback/sessions/:sessionId/queue', async ({ request }) => {
        sent.push(((await request.clone().json()) as { edit: unknown }).edit);
        if (sent.length === 1) await held;
        return undefined;
      }),
    );
    const shuffle = within(region).getByRole('button', { name: /^Shuffle/ });
    for (const pressed of ['true', 'false', 'true', 'false']) {
      await userEvent.click(shuffle);
      expect(shuffle).toHaveAttribute('aria-pressed', pressed);
    }
    release();
    await screen.findByText('Shuffle off. Up next in the original order.', undefined, WAIT);
    expect(sent).toEqual([
      { op: 'shuffle', enabled: true },
      { op: 'shuffle', enabled: false },
    ]);
    expect(shuffle).toHaveAttribute('aria-pressed', 'false');
  });

  // Verifies: FR-APP-006, IR-AUDIO-003 (QU-15: the bar shows no queue, so another edit does not stop Shuffle)
  it.each([
    ['is sent again after another edit of the queue', false],
    ['is not sent again when somebody else has switched it', true],
  ])('Shuffle %s', async (_, isSwitched) => {
    renderApp('queue');
    const region = await bar();
    let calls = 0;
    server.use(
      http.post('*/playback/sessions/:sessionId/queue', () => {
        calls += 1;
        if (calls > 1) return undefined;
        controls.editQueueElsewhere(PATIO, isSwitched ? { op: 'shuffle', enabled: true } : { op: 'move', fromPosition: 4, toPosition: 5 });
        return HttpResponse.json(
          { error: { code: 'stale_queue_revision', message: 'stale', details: { currentQueueRevision: 99 } } },
          { status: 409 },
        );
      }),
    );
    const shuffle = within(region).getByRole('button', { name: /^Shuffle/ });
    await userEvent.click(shuffle);
    await waitFor(() => expect(calls).toBe(isSwitched ? 1 : 2), WAIT);
    await delay(200);
    expect(calls).toBe(isSwitched ? 1 : 2);
    expect(shuffle).toHaveAttribute('aria-pressed', 'true');
    expect(failures()).toHaveLength(0);
  });

  // Verifies: FR-APP-006 (QU-15: a refused Shuffle goes back with the reason)
  it('takes a refused Shuffle back', async () => {
    renderApp('queue');
    const region = await bar();
    server.use(
      http.post('*/playback/sessions/:sessionId/queue', () =>
        HttpResponse.json({ error: { code: 'internal', message: 'x' } }, { status: 500 }),
      ),
    );
    const shuffle = within(region).getByRole('button', { name: /^Shuffle/ });
    await userEvent.click(shuffle);
    await findFailure();
    expect(shuffle).toHaveAttribute('aria-pressed', 'false');
  });

  // Verifies: FR-PLAY-010 (404: the controls go, Stop stays with the answer)
  it('removes Pause and Next after a 404 and keeps Stop', async () => {
    renderApp('queue');
    const region = await bar();
    server.use(
      http.post('*/playback/sessions/:sessionId/next', () =>
        HttpResponse.json({ error: { code: 'not_found', message: 'x' } }, { status: 404 }),
      ),
    );
    await userEvent.click(within(region).getByRole('button', NEXT));
    const alert = await findFailure();
    expect(alert).toHaveTextContent('This playback has ended or is no longer available to you.');
    await waitFor(() => expect(within(region).queryByRole('button', NEXT)).not.toBeInTheDocument());
    expect(within(region).queryByRole('button', { name: /^(Pause|Resume) playback/ })).not.toBeInTheDocument();
    expect(within(region).getByRole('button', { name: /^Stop playback/ })).toBeInTheDocument();
  });
});
