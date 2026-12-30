import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { TestRouter } from '../test/router';
import { describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import type { PlaybackSession } from '../api';
import { ToastProvider, ToastRegion } from '../components';
import { LIVE_TIMING } from '../live';
import { KITCHEN_PLAYBACK_SESSION, MOCK_IDS, type MockScenarioName } from '../mock/scenarios';
import { SessionProvider, useSession } from '../session/SessionContext';
import { createAppIntl } from '../i18n';
import { ShellLiveViews, backgroundToastsFor } from './ShellLiveViews';
import { failures, latestLocation, mockServerLifecycle, renderMotifApp, WAIT } from '../test/mockApp';

const { server, store, controls } = mockServerLifecycle('live', {
  afterEach: () => {
    vi.useRealTimers();
  },
});
const SESSION_ENDED = 'Your session has ended. Sign in again.';

interface RenderOptions {
  readonly scenario?: MockScenarioName;
  readonly path?: string;
  readonly beforeRender?: () => void;
  readonly fetch?: (request: Request) => Promise<Response>;
}

function renderApp({ scenario = 'live', path = '/speakers', beforeRender, fetch }: RenderOptions = {}) {
  store.reset(scenario);
  beforeRender?.();
  renderMotifApp(path, { track: true, appProps: { apiClientOptions: fetch ? { fetch } : undefined } });
  return {
    getLocation: () => {
      const { pathname, search } = latestLocation();
      return { pathname, search };
    },
  };
}

const openStreams = (): number => controls.getStreamObservation().total;
const operations = (): string[] => controls.getRequestLog().map((entry) => entry.operationId);
const count = (operationId: string): number =>
  operations().filter((name) => name === operationId).length;

async function advance(ms: number): Promise<void> {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

/**
 * Budget for waits on the UI and the mock. The waits are event-driven (they end as soon as the
 * condition holds); the default 1 s budget of Testing Library is too short for the first render
 * of a file (JSDOM, React Aria and MSW warm-up) when many test files run in parallel.
 */
async function waitForOpenStream(): Promise<void> {
  await waitFor(() => expect(openStreams()).toBe(1), WAIT);
}

function fakeTimers(): void {
  vi.useFakeTimers({ shouldAdvanceTime: true });
}

/** Every stream open fails with a network error until the handlers are reset (E8). */
function failStreamsWithNetworkError(): void {
  server.use(http.get('*/events', () => HttpResponse.error()));
}

/** Sends stopPlayback and ends the local session through the app's own client and API. */
function SessionProbe() {
  const { api, bootPhase, isStoppedByThisTab, endLocalSession } = useSession();
  const [stop, setStop] = useState('none');
  const sessionId = MOCK_IDS.kitchenSession;
  return (
    <div>
      <p>{`phase:${bootPhase}`}</p>
      <p>{`stop:${stop}:${isStoppedByThisTab(sessionId) ? 'stopped-here' : 'not-stopped-here'}`}</p>
      <button
        type="button"
        onClick={() => {
          void api?.client
            .POST('/playback/sessions/{sessionId}/stop', {
              params: { path: { sessionId } },
              body: { incarnation: 1 },
            })
            .then((result) => setStop(result.response.ok ? 'ok' : 'failed'));
        }}
      >
        Probe stop
      </button>
      <button type="button" onClick={() => endLocalSession('signed_out')}>
        Probe end
      </button>
    </div>
  );
}

function renderProbe(path = '/rooms') {
  store.reset('live');
  render(
    <TestRouter initialEntries={[path]}>
      <ToastProvider renderRegion={false}>
        <SessionProvider readinessPollMs={30}>
          <ToastRegion />
          <ShellLiveViews />
          <SessionProbe />
        </SessionProvider>
      </ToastProvider>
    </TestRouter>,
  );
}

function setVisibility(state: DocumentVisibilityState): void {
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => state });
  document.dispatchEvent(new Event('visibilitychange'));
}

function overrideSessions(next: () => readonly PlaybackSession[]): void {
  server.use(
    http.get('*/playback/sessions', () =>
      HttpResponse.json({ items: [...next()] }, { status: 200 }),
    ),
  );
}

describe('live updates in the app shell (C2.6)', { timeout: 30_000 }, () => {

  // Verifies: FR-PLAY-010 (State follows another user's action: LU-2 re-read once on the first open)
  // Verifies: FR-PLAY-010 (LU-3: a playbackSession event re-reads the bar's listPlaybackSessions)
  it('re-reads the shell data once when the stream opens and on a playbackSession event (LU-2, LU-3)', async () => {
    renderApp();
    await screen.findByRole('heading', { level: 1, name: 'Speakers' });
    await waitForOpenStream();
    // The shell reads started before the open are read again after it (a boot read still in
    // flight is superseded by the newer one).
    await waitFor(() => {
      const afterOpen = operations().slice(operations().indexOf('streamEvents') + 1);
      expect(afterOpen).toContain('getMe');
      expect(afterOpen).toContain('listPlaybackSessions');
    });
    // A standard user has no pending-speaker badge, so listPendingSpeakers is never read.
    expect(count('listPendingSpeakers')).toBe(0);

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 1_100));
    });
    const sessionsBefore = count('listPlaybackSessions');
    const meBefore = count('getMe');
    controls.emitEvent({
      type: 'resource_changed',
      resourceType: 'playbackSession',
      resourceId: MOCK_IDS.kitchenSession,
    });
    await waitFor(() => expect(count('listPlaybackSessions')).toBe(sessionsBefore + 1));
    expect(count('getMe')).toBe(meBefore);
  });

  // Verifies: CON-APP-002 (LU-8: 401 access_expired on open is renewed silently)
  it('renews an expired access token silently and opens the stream (LU-8)', async () => {
    renderApp({ scenario: 'stream-expired' });
    await screen.findByRole('heading', { level: 1, name: 'Speakers' });
    await waitForOpenStream();
    const log = operations();
    expect(log.filter((name) => name === 'streamEvents')).toHaveLength(2);
    expect(log.indexOf('refreshSession')).toBeGreaterThan(log.indexOf('streamEvents'));
    expect(screen.queryByText(SESSION_ENDED)).not.toBeInTheDocument();
    expect(failures()).toHaveLength(0);
  });

  // Verifies: FR-APP-002 (Exception: when the session ends, all sections are replaced by the sign-in screen)
  // Verifies: FR-AUTH-016 (LU-9: 401 unauthenticated on open)
  it('goes to /signin?next= with the session-ended message on 401 unauthenticated, no reconnect (LU-9)', async () => {
    fakeTimers();
    const { getLocation } = renderApp({
      beforeRender: () => controls.failNextStreamOpen({ kind: 'unauthenticated' }),
    });
    expect(await screen.findByText(SESSION_ENDED)).toBeInTheDocument();
    expect(getLocation()).toEqual({ pathname: '/signin', search: '?next=%2Fspeakers' });
    const opens = count('streamEvents');
    await advance(LIVE_TIMING.backoffCapMs * 2);
    expect(count('streamEvents')).toBe(opens);
  });

  // Verifies: CON-APP-002 (LU-12: resync reloads the shell data)
  it('reloads getMe, listPlaybackSessions and listPendingSpeakers on resync for an administrator (LU-12)', async () => {
    renderApp({ scenario: 'live-admin' });
    await screen.findByRole('heading', { level: 1, name: 'Speakers' });
    await waitForOpenStream();
    // Past the window in which a resync repeats the reload on open (LU-7).
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 2_200));
    });
    const before = {
      me: count('getMe'),
      sessions: count('listPlaybackSessions'),
      pending: count('listPendingSpeakers'),
    };
    controls.emitEvent({ type: 'resync' });
    await waitFor(() => {
      expect(count('getMe')).toBe(before.me + 1);
      expect(count('listPlaybackSessions')).toBe(before.sessions + 1);
      expect(count('listPendingSpeakers')).toBe(before.pending + 1);
    });
  });

  // Verifies: FR-APP-002 (Administrator navigation: the Administration entry follows getMe)
  // Verifies: FR-APP-003 (Rights change while the page is open)
  it('removes the Administration entry after a rights event makes isAdmin false', async () => {
    renderApp({ scenario: 'live-admin' });
    await screen.findByRole('heading', { level: 1, name: 'Speakers' });
    await waitForOpenStream();
    const nav = screen.getByRole('navigation');
    expect(within(nav).getByRole('link', { name: /Administration/ })).toBeInTheDocument();

    controls.mutateAndEmit(
      () => {
        store.getWorld().accountById(MOCK_IDS.lenaUser)!.isAdmin = false;
      },
      { type: 'resource_changed', resourceType: 'rights', resourceId: MOCK_IDS.lenaUser },
    );
    // Within the pacing of the reload on open (T8).
    await waitFor(
      () =>
        expect(
          within(nav).queryByRole('link', { name: /Administration/ }),
        ).not.toBeInTheDocument(),
      { timeout: 3_000 },
    );
  });

  // Verifies: FR-PLAY-010 (LU-14, N4 and section 4: no toasts for changes made while hidden)
  it('raises no toast for a session that ended while the tab was hidden, even without an event', async () => {
    renderApp({ path: '/rooms' });
    await screen.findByRole('heading', { level: 1, name: 'Home' });
    await waitForOpenStream();
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 1_100));
    });
    try {
      setVisibility('hidden');
      // The session ends while hidden and the stream drops; no event reaches this tab.
      failStreamsWithNetworkError();
      controls.dropStreams();
      await waitFor(() => expect(openStreams()).toBe(0));
      controls.endPlaybackSession(MOCK_IDS.kitchenSession);
      const readsBefore = count('listPlaybackSessions');

      // Shown again: the reconnect on visible reloads the bar once (section 4).
      server.resetHandlers();
      setVisibility('visible');
      await waitFor(() => expect(count('listPlaybackSessions')).toBe(readsBefore + 1), {
        timeout: 3_000,
      });
      await waitFor(() =>
        expect(screen.queryByRole('region', { name: 'Now playing' })).not.toBeInTheDocument(),
      );
      expect(screen.queryByText(/has ended\./)).not.toBeInTheDocument();
    } finally {
      setVisibility('visible');
    }
  });

  // Verifies: FR-PLAY-010 (N4 (b): a failed stop from this tab does not hide the "has ended" toast)
  it('counts only an accepted stopPlayback as stopped by this tab', async () => {
    let current: readonly PlaybackSession[] = [KITCHEN_PLAYBACK_SESSION];
    overrideSessions(() => current);
    let stopStatus = 500;
    server.use(
      http.post('*/playback/sessions/:sessionId/stop', () =>
        stopStatus === 200
          ? HttpResponse.json({ ...KITCHEN_PLAYBACK_SESSION, lifecycle: 'stopping' }, { status: 200 })
          : HttpResponse.json(
              { error: { code: 'internal_error', message: 'Something went wrong.' } },
              { status: 500 },
            ),
      ),
    );
    const user = userEvent.setup();
    renderProbe();
    await screen.findByText('phase:authenticated');
    await waitForOpenStream();
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 1_100));
    });

    await user.click(screen.getByRole('button', { name: 'Probe stop' }));
    expect(await screen.findByText('stop:failed:not-stopped-here')).toBeInTheDocument();
    current = [];
    controls.emitEvent({ type: 'resource_deleted', resourceType: 'playbackSession' });
    expect(await screen.findByText('Playback on Kitchen has ended.')).toBeInTheDocument();
    cleanup();

    // Accepted: the end is this tab's own, so no toast.
    current = [KITCHEN_PLAYBACK_SESSION];
    stopStatus = 200;
    renderProbe();
    await screen.findByText('phase:authenticated');
    await waitForOpenStream();
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 1_100));
    });
    await user.click(screen.getByRole('button', { name: 'Probe stop' }));
    expect(await screen.findByText('stop:ok:stopped-here')).toBeInTheDocument();
    current = [];
    controls.emitEvent({ type: 'resource_deleted', resourceType: 'playbackSession' });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 600));
    });
    expect(screen.queryByText(/has ended\./)).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-002, FR-APP-004 (review D-3: refresh_failed closes the stream; without an answer the session stays, ADR 0173)
  it.each([
    ['closes the stream when the renewal is refused (D-3, refresh_failed)', () => HttpResponse.json({ error: { code: 'unauthenticated', message: 'No session' } }, { status: 401 }), true],
    ['keeps the page and its stream when the renewal gets no answer', () => HttpResponse.error(), false],
  ])('%s', async (_name, answer, isOver) => {
    fakeTimers();
    const { getLocation } = renderApp();
    await screen.findByRole('heading', { level: 1, name: 'Speakers' });
    await waitForOpenStream();
    await advance(1_100);

    controls.setFault('/me', { kind: 'error', code: 'access_expired', once: true });
    let renewals = 0;
    server.use(
      http.post('*/auth/refresh', () => {
        renewals += 1;
        return answer();
      }),
    );
    controls.emitEvent(
      { type: 'resource_changed', resourceType: 'user', resourceId: MOCK_IDS.annaUser },
    );
    await waitFor(() => expect(renewals).toBe(1));
    await waitFor(() => expect(getLocation().pathname).toBe(isOver ? '/signin' : '/speakers'));
    expect(openStreams()).toBe(isOver ? 0 : 1);
    const opens = count('streamEvents');
    await advance(LIVE_TIMING.backoffCapMs * 2);
    expect(count('streamEvents')).toBe(opens);
  });
});

describe('backgroundToastsFor (N4)', () => {
  const kitchenOffline: PlaybackSession = {
    ...KITCHEN_PLAYBACK_SESSION,
    members: KITCHEN_PLAYBACK_SESSION.members.map((member) => ({
      ...member,
      speaker: { ...member.speaker, online: false },
    })),
  };
  const context = { pathname: '/rooms', intl: createAppIntl('en'), isStoppedByThisTab: () => false };

  // Verifies: FR-PLAY-010 (LU-18: no toast on the item's own screen, none for this tab's own stop)
  it('skips the item own screen and sessions this tab stopped', () => {
    expect(
      backgroundToastsFor([KITCHEN_PLAYBACK_SESSION], [kitchenOffline], {
        ...context,
        pathname: `/speakers/${MOCK_IDS.kitchenSpeaker}`,
      }),
    ).toEqual([]);
    expect(
      backgroundToastsFor([KITCHEN_PLAYBACK_SESSION], [], {
        ...context,
        pathname: `/playback/${MOCK_IDS.kitchenSession}`,
      }),
    ).toEqual([]);
    // Playing without an ID shows the chosen playback, and the end of another one is still news.
    expect(
      [MOCK_IDS.kitchenSession, MOCK_IDS.deckSession].map((chosenId) =>
        backgroundToastsFor([KITCHEN_PLAYBACK_SESSION], [], { ...context, pathname: '/playback', chosenId }).length,
      ),
    ).toEqual([0, 1]);
    expect(
      backgroundToastsFor([KITCHEN_PLAYBACK_SESSION], [], {
        ...context,
        isStoppedByThisTab: (id) => id === MOCK_IDS.kitchenSession,
      }),
    ).toEqual([]);
    const [offline] = backgroundToastsFor([KITCHEN_PLAYBACK_SESSION], [kitchenOffline], context);
    expect(offline).toMatchObject({
      variant: 'warning',
      persistent: true,
      title: 'Speaker Kitchen is offline.',
    });
    expect(offline?.mergeTitle?.(2)).toBe('2 speakers are offline.');
    // PB-3: the origin's name when the read answered, no name while pending, never a member name.
    const [pending] = backgroundToastsFor([KITCHEN_PLAYBACK_SESSION], [], context);
    expect(pending?.title).toBe('Playback has ended.');
    const [ended] = backgroundToastsFor([KITCHEN_PLAYBACK_SESSION], [], {
      ...context,
      originName: () => 'Kitchen',
    });
    expect(ended).toMatchObject({ variant: 'info', persistent: false, title: 'Playback on Kitchen has ended.' });
    expect(ended?.mergeTitle?.(2)).toBe('Playback on 2 sessions has ended.');
    // A member that was already offline is not reported again.
    expect(backgroundToastsFor([kitchenOffline], [kitchenOffline], context)).toEqual([]);
  });
});
