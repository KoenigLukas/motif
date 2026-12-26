import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it, vi } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { STOP_AGAIN_AFTER_MS } from './PlaybackBarStop';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage, testRouter, WAIT, type PageRoutes } from '../../test/mockApp';
import { PlaybackSessionPage } from './PlaybackSessionPage';
import { OriginStop } from './SessionStop';

const { server, store, controls } = mockServerLifecycle('playback', {
  afterEach: () => {
    vi.useRealTimers();
  },
});

const live = createStreamEmitter(store);

const KITCHEN_SESSION = MOCK_IDS.kitchenSession;
const STOP_PATH = `/playback/sessions/${KITCHEN_SESSION}/stop`;
const GET_PATH = `/playback/sessions/${KITCHEN_SESSION}`;

const SESSION_ROUTE: PageRoutes = { '/playback/:sessionId': <PlaybackSessionPage /> };

function renderAt(scenario: MockScenarioName, path: string) {
  store.reset(scenario);
  return renderPage(path, SESSION_ROUTE);
}

async function openSession(): Promise<void> {
  renderAt('playback', `/playback/${KITCHEN_SESSION}`);
  await screen.findByRole('heading', { level: 1, name: 'Playback on Kitchen' }, WAIT);
}

const stopButton = () =>
  waitFor(
    () => within(screen.getByRole('main')).getByRole('button', { name: 'Stop playback on Kitchen' }),
    WAIT,
  );

function liveRegionText(): string {
  return Array.from(document.querySelectorAll('main [aria-live="polite"]'))
    .map((node) => node.textContent ?? '')
    .join(' ');
}

describe('C5.8 Stop on the session view (CD5 stop-playback ST-1 to ST-6, PB-14, PB-15)', { timeout: 30_000 }, () => {

  // Verifies: FR-PLAY-002 (Unreachable output)
  // Verifies: FR-PLAY-007 (Backend idle is not confirmed silence)
  it('ST-4 names an unconfirmed speaker in the result and never calls it silent', async () => {
    const user = userEvent.setup();
    await openSession();
    controls.setSpeakerOnline(MOCK_IDS.kitchenSpeaker, false);
    await user.click(await stopButton());
    await screen.findByText('Playback on Kitchen stopped.', undefined, WAIT);
    const panel = screen.getByText('Kitchen: stop not confirmed.').closest('section')!;
    expect(within(panel).getByText('Kitchen: stop not confirmed.')).toBeInTheDocument();
    expect(panel).toHaveTextContent("Kitchen didn't confirm that it stopped.");
    expect(panel).toHaveTextContent("motif can't confirm that.");
    expect(panel).not.toHaveTextContent(/silent|quiet now/i);
  });

  // Verifies: FR-PLAY-002 (Explicit refusal is terminal)
  it('ST-5 keeps the session after a refusal and offers Try stop again, which stops once accepted', async () => {
    const user = userEvent.setup();
    await openSession();
    controls.setStopFailure(MOCK_IDS.kitchenSpeaker, 'refused');
    await user.click(await stopButton());
    const panel = await screen.findByRole('alert', { name: 'Stop failed' }, WAIT);
    expect(panel).toHaveTextContent('Stop failed: Kitchen refused to stop.');
    expect(panel).toHaveTextContent('The session is kept so nothing starts playing again by itself.');
    // Not the ended state: the view re-reads and shows `stopping`.
    await screen.findByText('Stopping. Waiting for the speakers to confirm.', undefined, WAIT);
    expect(screen.queryByText('Playback was stopped.')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 1, name: 'Playback on Kitchen' })).toBeInTheDocument();
    controls.setStopFailure(MOCK_IDS.kitchenSpeaker, null);
    await user.click(within(panel).getByRole('button', { name: 'Try stop again' }));
    await screen.findByText('Playback on Kitchen stopped.', undefined, WAIT);
    expect(screen.queryByRole('alert', { name: 'Stop failed' })).not.toBeInTheDocument();
  });

  // Verifies: FR-PLAY-002 (Shared authorized stop)
  it('ST-6, PB-15 reads Stopping for 10 s of stopping seen here, then Stop again, which asks once more', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: (ms) => vi.advanceTimersByTime(ms) });
    await openSession();
    await live.whenOpen();
    controls.setSessionState(KITCHEN_SESSION, { lifecycle: 'stopping' });
    await screen.findByRole('button', { name: 'Stopping playback on Kitchen' }, WAIT);
    expect(screen.getByText('Stopping. Waiting for the speakers to confirm.')).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(STOP_AGAIN_AFTER_MS);
    });
    const again = await screen.findByRole('button', { name: 'Stop again, playback on Kitchen' }, WAIT);
    await user.click(again);
    await screen.findByText('Playback on Kitchen stopped.', undefined, WAIT);
  });

  // stop-playback E7 (FR-APP-006: nothing claimed without an answer).
  it('E7 does not claim a stop without an answer, and offers Stop again while the session reads active', async () => {
    const user = userEvent.setup();
    await openSession();
    store.setFault(STOP_PATH, { kind: 'network', once: true });
    await user.click(await stopButton());
    const alert = await screen.findByText("We couldn't confirm that playback stopped.", undefined, WAIT);
    expect(alert).toBeInTheDocument();
    expect(screen.queryByText('Playback was stopped.')).not.toBeInTheDocument();
    expect(screen.queryByText('Playback on Kitchen stopped.')).not.toBeInTheDocument();
    const again = await stopButton();
    expect(again).not.toHaveAttribute('aria-disabled', 'true');
    await user.click(again);
    await screen.findByText('Playback on Kitchen stopped.', undefined, WAIT);
  });

  // stop-playback E2 (FR-PERM-004: gone and withdrawn Use look the same).
  it('E2 turns the view to the ended state with the override text on 404', async () => {
    const user = userEvent.setup();
    await openSession();
    store.setFault(STOP_PATH, { kind: 'error', code: 'not_found', once: true });
    await user.click(await stopButton());
    await screen.findByText('This playback has ended or is no longer available to you.', undefined, WAIT);
    expect(within(screen.getByRole('main')).queryByRole('button', { name: /^Stop/ })).not.toBeInTheDocument();
    expect(screen.queryByText('Kitchen stopped.')).not.toBeInTheDocument();
  });

  // stop-playback E1 (409 session_not_active): not this stop that ended it, so no result panel.
  it('E1 ends the view as "already ended" with no stop result when the re-read shows the session ending', async () => {
    const user = userEvent.setup();
    await openSession();
    const ending = { ...store.getPlaybackSessions().find((s) => s.id === KITCHEN_SESSION)!, lifecycle: 'ending' };
    server.use(
      http.post(`*${STOP_PATH}`, () =>
        HttpResponse.json(
          { error: { code: 'session_not_active', message: 'The session is not active.' } },
          { status: 409 },
        ),
      ),
      http.get(`*${GET_PATH}`, () => HttpResponse.json(ending)),
    );
    await user.click(await stopButton());
    await screen.findByText('This playback has already ended.', undefined, WAIT);
    expect(screen.queryByText('Playback was stopped.')).not.toBeInTheDocument();
    expect(screen.queryByText('Kitchen stopped.')).not.toBeInTheDocument();
    expect(screen.queryByRole('status', { name: 'Playback on Kitchen stopped.' })).not.toBeInTheDocument();
    expect(within(screen.getByRole('main')).queryByRole('button', { name: /^Stop/ })).not.toBeInTheDocument();
  });
});

describe('C5.8 start view from the 201 (C5.6 review D-1)', { timeout: 30_000 }, () => {
  function renderFromStart() {
    store.reset('playback');
    const playbackSession = store.getPlaybackSessions().find((s) => s.id === KITCHEN_SESSION);
    expect(playbackSession).toBeDefined();
    store.setFault(GET_PATH, { kind: 'network' });
    return { playbackSession };
  }

  it('shows the 201 with an alert and Retry when the first read fails, and recovers', async () => {
    const user = userEvent.setup();
    const { playbackSession } = renderFromStart();
    renderPage(`/playback/${KITCHEN_SESSION}`, SESSION_ROUTE, {
      entries: [{ pathname: `/playback/${KITCHEN_SESSION}`, state: { playbackSession } }],
    });
    await screen.findByRole('heading', { level: 1, name: /^Playback/ }, WAIT);
    const alert = await within(screen.getByRole('main')).findByRole('alert', undefined, WAIT);
    // The list waits for the reads of the places, which can end after the failed one.
    expect(await screen.findByRole('list', { name: 'Speakers' }, WAIT)).toBeInTheDocument();
    store.setFault(GET_PATH, null);
    await user.click(within(alert).getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(within(screen.getByRole('main')).queryByRole('alert')).not.toBeInTheDocument(), WAIT);
    expect(screen.getByRole('list', { name: 'Speakers' })).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-011 (Backend restart)
  it('ends the view as "gone" and announces it when the first read after the 201 answers 404', async () => {
    const { playbackSession } = renderFromStart();
    store.setFault(GET_PATH, { kind: 'error', code: 'not_found' });
    renderPage(`/playback/${KITCHEN_SESSION}`, SESSION_ROUTE, {
      entries: [{ pathname: `/playback/${KITCHEN_SESSION}`, state: { playbackSession } }],
    });
    await screen.findByText('This playback has ended or is no longer available to you.', undefined, WAIT);
    await waitFor(() => expect(liveRegionText()).toContain('Playback has ended.'), WAIT);
  });
});

describe('Stop on a row that is left before the answer', { timeout: 30_000 }, () => {
  // Verifies: FR-PLAY-002, FR-PLAY-010
  it('says in a toast with the place that the stop was not confirmed when the re-read fails too', async () => {
    renderPage('/row', { '/row': <OriginStop targetName="Kitchen" sessionId={KITCHEN_SESSION} layout="row" /> });
    let drop: () => void = () => undefined;
    const dropped = new Promise<void>((resolve) => {
      drop = resolve;
    });
    server.use(
      http.post(`*${STOP_PATH}`, async () => {
        await dropped;
        return HttpResponse.error();
      }),
    );
    await userEvent.click(await stopButton());
    await act(() => testRouter().navigate('/elsewhere'));
    store.setFault('/playback/sessions', { kind: 'network' });
    drop();
    const text = await screen.findByText("We couldn't confirm that playback stopped.", undefined, WAIT);
    expect(text.closest('[role="alert"]')).toHaveTextContent('Kitchen');
    expect(screen.queryByText('Playback on Kitchen stopped.')).not.toBeInTheDocument();
  });
});
