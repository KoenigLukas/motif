import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { useSession } from '../../session/SessionContext';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { PlaybackChoiceProvider, useSwitchPlayback } from '../playback/player/ChosenPlayback';
import { createStreamEmitter } from './liveStreamTesting';
import { NOW_PANE_QUERY, NowPane } from './NowPane';

const { server, store, controls } = mockServerLifecycle('queue');
const live = createStreamEmitter(store);
const PATIO = MOCK_IDS.patioFileSession;
const PLAY = `*/playback/sessions/${PATIO}/play-item`;

let isWide = true;
beforeEach(() => {
  isWide = true;
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query === NOW_PANE_QUERY && isWide,
    media: query,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
  }));
});
afterEach(() => {
  vi.unstubAllGlobals();
  sessionStorage.clear();
});

function Switches() {
  const switchTo = useSwitchPlayback();
  const { sessions } = useSession();
  return sessions.map(({ id, originName }) => (
    <button key={id} type="button" onClick={() => switchTo(id)}>{`To ${originName}`}</button>
  ));
}

/** A page with the pane beside it, below the choice the shell holds. */
function Page() {
  const { me, sessions, isSessionsLoading, refreshSessions } = useSession();
  const [open, setOpen] = useState(true);
  return (
    <PlaybackChoiceProvider sessions={sessions} userId={me?.id}>
      <p>{isSessionsLoading ? 'reading' : `${sessions.length} playbacks`}</p>
      <Switches />
      <button type="button" onClick={() => void refreshSessions()}>Read playbacks</button>
      <button type="button" onClick={() => setOpen(false)}>Leave</button>
      {open ? <NowPane /> : null}
    </PlaybackChoiceProvider>
  );
}

const open = (scenario: MockScenarioName) => renderPage('/x', { '/x': <Page /> }, { scenario });
const pane = (name: string) => screen.findByRole('complementary', { name: `Song and queue of ${name}` }, WAIT);
const rows = (inside: HTMLElement) => within(inside).findAllByRole('row', undefined, WAIT);
const current = (inside: HTMLElement) => within(inside).getByRole('row', { current: true });
const sent = (operationId: string) => controls.getRequestLog().filter((entry) => entry.operationId === operationId).length;

async function openPatio() {
  open('queue');
  await userEvent.click(await screen.findByRole('button', { name: 'To Patio' }, WAIT));
  const patio = await pane('Patio');
  await rows(patio);
  return patio;
}

describe('NowPane', { timeout: 20_000 }, () => {
  // Verifies: FR-AUDIO-023, FR-APP-016
  it('shows the song and the cover of a phone, and no queue', async () => {
    open('playback-cover');
    const kitchen = await pane('Kitchen');
    expect(within(kitchen).getByText('Glass Harbour')).toBeInTheDocument();
    expect(kitchen.querySelector('[data-session-cover] img')).toHaveAttribute(
      'src',
      `/api/v1/playback/sessions/${MOCK_IDS.kitchenSession}/covers/${MOCK_IDS.kitchenCover}`,
    );
    expect(within(kitchen).queryByRole('heading', { name: 'Queue' })).toBeNull();
    expect(sent('getQueue')).toBe(0);
  });

  // Verifies: FR-APP-016
  it('draws nothing without a chosen playback, and nothing and no read in a narrow window', async () => {
    open('empty');
    await screen.findByText('0 playbacks', undefined, WAIT);
    expect(screen.queryByRole('complementary')).toBeNull();
    isWide = false;
    open('queue');
    await screen.findByRole('button', { name: 'To Patio' }, WAIT);
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(sent('getQueue')).toBe(0);
  });

  // Verifies: FR-APP-016, FR-PLAY-010
  it('names place and song, marks the current song and plays a pressed one', async () => {
    const patio = await openPatio();
    expect(within(patio).getByText('Patio')).toBeInTheDocument();
    expect(current(patio)).toHaveAccessibleName(/^Now, Stadium Lights.*, song 3 of 6$/);
    // No editing here.
    expect(within(patio).queryByRole('button')).toBeNull();

    await userEvent.click(within(patio).getByRole('row', { name: /^Highway Song/ }));
    await waitFor(() => expect(current(patio)).toHaveAccessibleName(/^Now, Highway Song/), WAIT);
    expect(sent('playQueueItem')).toBe(1);
  });

  // Verifies: FR-APP-016, FR-APP-006
  it('follows the song that plays without reading the queue again', async () => {
    const patio = await openPatio();
    // The live connection has the queue read once more when it opens.
    await live.whenOpen();
    await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
    const reads = sent('getQueue');
    const before = current(patio).dataset.key;
    controls.advanceQueue(PATIO);
    fireEvent.click(screen.getByRole('button', { name: 'Read playbacks' }));
    await waitFor(() => expect(current(patio).dataset.key).toBe(String(Number(before) + 1)), WAIT);
    expect(sent('getQueue')).toBe(reads);
  });

  // Verifies: FR-APP-016, FR-APP-006
  it('shows the queue it kept while the server is away, and none once the server refuses it', async () => {
    await openPatio();
    let reads = 0;
    const comeBack = async (answer: () => Response) => {
      await userEvent.click(screen.getByRole('button', { name: 'To Kitchen' }));
      await pane('Kitchen');
      reads = 0;
      server.use(http.get(`*/playback/sessions/${PATIO}/queue`, () => {
        reads += 1;
        return answer();
      }));
      await userEvent.click(screen.getByRole('button', { name: 'To Patio' }));
      const patio = await pane('Patio');
      await waitFor(() => expect(reads).toBeGreaterThan(0), WAIT);
      return patio;
    };
    expect(await rows(await comeBack(() => HttpResponse.error()))).not.toHaveLength(0);
    const refused = await comeBack(() => HttpResponse.json({ error: { code: 'internal_error', message: 'x' } }, { status: 500 }));
    expect(await within(refused).findByRole('button', { name: 'Retry' }, WAIT)).toBeInTheDocument();
    expect(within(refused).queryByRole('row')).toBeNull();
  });

  // Verifies: FR-APP-016
  it('shows only cover, place and song for a playback without a queue', async () => {
    open('playback');
    const kitchen = await pane('Kitchen');
    expect(within(kitchen).queryByRole('heading', { name: 'Queue' })).toBeNull();
    expect(sent('getQueue')).toBe(0);
  });

  // Verifies: FR-APP-006, FR-AUDIO-014
  it('repeats a press after an unrelated change, and plays nothing when the queue is another one', async () => {
    const patio = await openPatio();
    const bodies: { queueRevision: number }[] = [];
    let answer: () => Response | undefined = () => (bodies.length === 1 ? refuse('stale_incarnation') : undefined);
    const refuse = (code: string) => HttpResponse.json({ error: { code, message: 'x', details: {} } }, { status: 409 });
    server.use(
      http.post(PLAY, async ({ request }) => {
        bodies.push((await request.clone().json()) as { queueRevision: number });
        return answer();
      }),
    );
    await userEvent.click(within(patio).getByRole('row', { name: /^Highway Song/ }));
    await waitFor(() => expect(current(patio)).toHaveAccessibleName(/^Now, Highway Song/), WAIT);
    expect(bodies).toHaveLength(2);

    answer = () => refuse('stale_queue_revision');
    await waitFor(() => expect(within(patio).getByRole('grid').closest('[aria-busy]')).toBeNull(), WAIT);
    await userEvent.click(within(patio).getByRole('row', { name: /^Stadium Lights/ }));
    expect(await within(patio).findByText(/Nothing was played\.$/, undefined, WAIT)).toBeInTheDocument();
    expect(bodies).toHaveLength(3);
    expect(current(patio)).toHaveAccessibleName(/^Now, Highway Song/);
  });

  // Verifies: FR-APP-006, FR-PLAY-010
  it('tells a failure that comes after the switch to another playback, with its place', async () => {
    const patio = await openPatio();
    let fail: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      fail = resolve;
    });
    server.use(
      http.post(PLAY, async () => {
        await held;
        return HttpResponse.json({ error: { code: 'internal_error', message: 'x' } }, { status: 500 });
      }),
    );
    fireEvent.click(within(patio).getByRole('row', { name: /^Highway Song/ }));
    await userEvent.click(screen.getByRole('button', { name: 'To Kitchen' }));
    await pane('Kitchen');
    act(() => fail());
    expect(await screen.findByText(/^Patio: /, undefined, WAIT)).toBeInTheDocument();
  });
});
