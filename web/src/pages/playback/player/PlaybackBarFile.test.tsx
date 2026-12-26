import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../../mock/scenarios';
import { mockServerLifecycle, renderMotifApp, WAIT } from '../../../test/mockApp';

const { server, store, controls } = mockServerLifecycle('queue');

const PBAR = { name: 'Now playing' } as const;
const FILE = 'Stadium Lights.m4a';

/** `alone` ends the Bluetooth Kitchen session so the Patio file session is the only one. */
function renderApp(scenario: MockScenarioName, alone = true, path = '/rooms') {
  store.reset(scenario);
  if (alone) {
    controls.endPlaybackSession(MOCK_IDS.kitchenSession);
  }
  renderMotifApp(path);
}

/** The single-session bar once its origin name is read (PB-3). */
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

describe('Playback bar, file sessions (CD6 QU-15)', { timeout: 20_000 }, () => {

  // Verifies: FR-AUDIO-017, FR-APP-006 (queue.md E2: stale incarnation is retried once)
  it('retries once after a stale incarnation and pauses', async () => {
    renderApp('queue');
    const region = await bar();
    let calls = 0;
    server.use(
      http.post('*/playback/sessions/:sessionId/pause', () => {
        calls += 1;
        return calls === 1 ? staleResponse() : undefined;
      }),
    );
    await userEvent.click(within(region).getByRole('button', { name: 'Pause playback on Patio' }));
    await within(region).findByRole('button', { name: 'Resume playback on Patio' }, WAIT);
    expect(calls).toBe(2);
    expect(within(region).queryByRole('alert')).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-006, FR-APP-016 (ADR 0145: the bar pauses at once; the last of quick presses is what is sent)
  it('switches with each press and sends only the first and the last', async () => {
    renderApp('queue');
    const region = await bar();
    const calls: string[] = [];
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    server.use(
      http.post('*/playback/sessions/:sessionId/:action', async ({ params }) => {
        calls.push(String(params.action));
        if (calls.length === 1) await held;
        return undefined;
      }),
    );
    const toggle = within(region).getByRole('button', { name: 'Pause playback on Patio' });
    for (const name of ['Resume', 'Pause', 'Resume', 'Pause']) {
      await userEvent.click(toggle);
      expect(toggle).toHaveAccessibleName(`${name} playback on Patio`);
    }
    expect(calls).toEqual(['pause']);
    release();
    await waitFor(() => expect(calls).toEqual(['pause', 'resume']), WAIT);
    expect(toggle).toHaveAccessibleName('Pause playback on Patio');
  });

  // Verifies: FR-APP-006 (E2: a second stale shows the 5.3 text)
  it('shows the changed-while-looking text after a second stale incarnation', async () => {
    renderApp('queue');
    const region = await bar();
    let calls = 0;
    server.use(
      http.post('*/playback/sessions/:sessionId/pause', () => {
        calls += 1;
        return staleResponse();
      }),
    );
    await userEvent.click(within(region).getByRole('button', { name: 'Pause playback on Patio' }));
    const alert = await within(region).findByRole('alert', {}, WAIT);
    expect(alert).toHaveTextContent('The playback changed while you were looking at it.');
    expect(within(region).getByRole('button', { name: 'Pause playback on Patio' })).toBeInTheDocument();
    expect(calls).toBe(2);
  });

  // Verifies: FR-APP-006 (E2: no retry when the action no longer applies)
  it('stays silent and sends no second request when the re-read shows it already paused', async () => {
    renderApp('queue');
    const region = await bar();
    let calls = 0;
    server.use(
      http.post('*/playback/sessions/:sessionId/pause', () => {
        calls += 1;
        controls.setSessionState(MOCK_IDS.patioFileSession, { sourceStatus: 'paused' });
        return staleResponse();
      }),
    );
    await userEvent.click(within(region).getByRole('button', { name: 'Pause playback on Patio' }));
    await within(region).findByRole('button', { name: 'Resume playback on Patio' }, WAIT);
    expect(calls).toBe(1);
    expect(within(region).queryByRole('alert')).not.toBeInTheDocument();
  });

  /** Records the Next requests; the first one is answered stale after `change`. */
  function staleNextOnce(change: () => void) {
    const bodies: Array<{ queueRevision?: number }> = [];
    server.use(
      http.post('*/playback/sessions/:sessionId/next', async ({ request }) => {
        bodies.push((await request.clone().json()) as { queueRevision?: number });
        if (bodies.length > 1) {
          return undefined;
        }
        change();
        return HttpResponse.json(
          { error: { code: 'stale_queue_revision', message: 'stale', details: { currentQueueRevision: 99 } } },
          { status: 409 },
        );
      }),
    );
    return bodies;
  }

  // Verifies: IR-AUDIO-003, FR-AUDIO-017 (Next carries the queue revision; a stale one still applying is retried once)
  it('sends the queue revision with Next and retries once when the stale revision still applies', async () => {
    renderApp('queue');
    const region = await bar();
    const bodies = staleNextOnce(() =>
      controls.editQueueElsewhere(MOCK_IDS.patioFileSession, { op: 'move', fromPosition: 4, toPosition: 5 }),
    );
    await userEvent.click(within(region).getByRole('button', { name: 'Play next file on Patio' }));
    await waitFor(() => expect(bodies).toHaveLength(2), WAIT);
    expect(typeof bodies[0]?.queueRevision).toBe('number');
    expect(bodies[1]?.queueRevision).toBeGreaterThan(bodies[0]?.queueRevision as number);
    expect(within(region).queryByRole('alert')).not.toBeInTheDocument();
  });

  // Verifies: IR-AUDIO-003, FR-AUDIO-017 (a stale revision that leaves this the last file is not retried)
  it('gives a notice and no retry when the stale revision re-read shows the last file', async () => {
    renderApp('queue');
    const region = await bar();
    const bodies = staleNextOnce(() => {
      for (let i = 0; i < 3; i += 1) {
        controls.editQueueElsewhere(MOCK_IDS.patioFileSession, { op: 'remove', position: 3 });
      }
    });
    await userEvent.click(within(region).getByRole('button', { name: 'Play next file on Patio' }));
    const alert = await within(region).findByRole('alert', {}, WAIT);
    expect(alert).toHaveTextContent('The playback changed while you were looking at it.');
    expect(bodies).toHaveLength(1);
  });

  // Verifies: FR-APP-006, FR-APP-003 (E4, E3, E5: text, controls removed, rights re-read)
  it.each([
    [403, 'forbidden', 'You do not have permission to do that.'],
    [404, 'not_found', 'This playback has ended or is no longer available to you.'],
    [409, 'session_not_active', 'This playback has already ended.'],
    [409, 'wrong_source', 'That control does not apply to this kind of playback.'],
  ])('shows the text for %i %s and removes Pause', async (status, code, text) => {
    renderApp('queue');
    const region = await bar();
    controls.clearRequestLog();
    server.use(
      http.post('*/playback/sessions/:sessionId/pause', () =>
        HttpResponse.json({ error: { code, message: 'x' } }, { status }),
      ),
    );
    await userEvent.click(within(region).getByRole('button', { name: 'Pause playback on Patio' }));
    const alert = await within(region).findByRole('alert', {}, WAIT);
    expect(alert).toHaveTextContent(text);
    await waitFor(() =>
      expect(within(region).queryByRole('button', { name: /Pause playback/ })).not.toBeInTheDocument(),
    );
    expect(within(region).getByRole('link', { name: 'Open playback' })).toBeInTheDocument();
    if (status === 403) {
      await waitFor(() => expect(controls.getRequestLog().map((r) => r.operationId)).toContain('getMe'), WAIT);
    }
  });

  // Verifies: FR-APP-016, FR-AUDIO-017, IR-AUDIO-003 (D-231: the bar's line seeks; a stale seek is retried once)
  it('seeks from the progress line with the keyboard and retries a stale seek once', async () => {
    renderApp('queue-paused');
    const region = await bar();
    const line = await within(region).findByRole('slider', { name: `Position in ${FILE}` }, WAIT);
    expect(line).not.toHaveAttribute('aria-hidden');
    expect(line).toHaveAttribute('aria-valuetext', '1:23 of 4:05');
    const bodies: unknown[] = [];
    server.use(
      http.post('*/playback/sessions/:sessionId/seek', async ({ request }) => {
        bodies.push(await request.clone().json());
        return bodies.length === 1 ? staleResponse() : undefined;
      }),
    );
    line.focus();
    await userEvent.keyboard('{ArrowRight}{ArrowRight}');
    expect(line).toHaveAttribute('aria-valuetext', '1:43 of 4:05');
    await waitFor(() => expect(bodies).toHaveLength(2), WAIT);
    expect(bodies[1]).toMatchObject({ positionMs: 103_000 });
    await waitFor(
      () => expect(within(region).getByRole('slider', { name: `Position in ${FILE}` })).toHaveAttribute('aria-valuetext', '1:43 of 4:05'),
      WAIT,
    );
    expect(store.getPlaybackSessions().find((s) => s.id === MOCK_IDS.patioFileSession)?.file?.mediaPositionMs).toBe(103_000);
    expect(within(region).queryByRole('alert')).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-016 (a running seek blocks the bar's Pause/Resume and Next)
  it('blocks the bar buttons while a seek is in flight and frees them after', async () => {
    renderApp('queue-paused');
    const region = await bar();
    const line = await within(region).findByRole('slider', { name: `Position in ${FILE}` }, WAIT);
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.post('*/playback/sessions/:sessionId/seek', async () => {
        await gate;
        return undefined;
      }, { once: true }),
    );
    line.focus();
    await userEvent.keyboard('{ArrowRight}');
    const resume = await within(region).findByRole('button', { name: /Resume playback/ }, WAIT);
    await waitFor(() => expect(resume).toHaveAttribute('aria-disabled', 'true'), WAIT);
    release();
    await waitFor(() => expect(resume).not.toHaveAttribute('aria-disabled', 'true'), WAIT);
  });

  // Verifies: FR-APP-016 (several sessions), D-243
  it('controls the chosen playback only, and shows a position only for a file', async () => {
    renderApp('queue', false);
    const region = await screen.findByRole('region', PBAR, WAIT);
    await within(region).findByRole('button', { name: 'Pause playback on Patio' }, WAIT);
    expect(region).toHaveTextContent(FILE);

    await userEvent.click(within(region).getByRole('button', { name: /^Kitchen: / }));
    const shown = within(region).getByRole('group', { name: 'Playback on Kitchen' });
    expect(shown).not.toHaveTextContent(FILE);
    expect(within(region).getByRole('button', { name: 'Pause playback on Kitchen' })).toBeInTheDocument();
    expect(within(region).queryByRole('button', { name: /on Patio$/ })).not.toBeInTheDocument();
    expect(within(region).queryByRole('slider', { name: /^Position/ })).not.toBeInTheDocument();
    expect(within(region).getByRole('button', { name: 'Stop playback on Kitchen' })).toBeInTheDocument();
  });
});
