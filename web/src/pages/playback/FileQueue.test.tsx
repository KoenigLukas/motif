import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { PlaybackSessionPage } from './PlaybackSessionPage';

const { server, store, controls } = mockServerLifecycle('queue');

const PATIO = MOCK_IDS.patioFileSession;
type User = ReturnType<typeof userEvent.setup>;
interface EditBody {
  readonly edit: { readonly op: string };
}

const list = () => screen.getByRole('grid', { name: 'Queue' });
const titles = () =>
  within(list())
    .getAllByRole('button', { name: /^Actions for / })
    .map((button) => button.getAttribute('aria-label')!.replace('Actions for ', ''));

const startsWith = (start: string) => (name: string) => name.startsWith(start);

async function openQueue() {
  store.reset('queue');
  const start = Date.now();
  controls.setMediaClock(() => start);
  renderPage(`/playback/${PATIO}`, { '/playback/:sessionId': <PlaybackSessionPage /> });
  await screen.findByRole('grid', { name: 'Queue' }, WAIT);
  await waitFor(() => expect(titles().length).toBeGreaterThan(2), WAIT);
  return titles();
}

async function choose(user: User, title: string, action: RegExp) {
  await user.click(within(list()).getByRole('button', { name: `Actions for ${title}` }));
  await user.click(await screen.findByRole('menuitem', { name: action }));
}

/** Holds the first edit until released, and refuses it when `refuse` is set. Records the operations. */
function holdFirstEdit(refuse = false) {
  const ops: string[] = [];
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  server.use(
    http.post(`*/playback/sessions/${PATIO}/queue`, async ({ request }) => {
      ops.push(((await request.clone().json()) as EditBody).edit.op);
      if (ops.length > 1) return undefined;
      await held;
      return refuse
        ? HttpResponse.json({ error: { code: 'internal_error', message: 'Broken.' } }, { status: 500 })
        : undefined;
    }),
  );
  return { ops, release };
}

describe('queue edits show at once (ADR 0145)', { timeout: 30_000 }, () => {
  // Verifies: FR-AUDIO-014, FR-APP-006 (QU-8, QU-9: a second edit during the first is kept and sent after it)
  it('draws a move and a remove before the answer and sends them one after the other', async () => {
    const user = userEvent.setup();
    const [first = '', second = '', ...rest] = await openQueue();
    const { ops, release } = holdFirstEdit();
    await choose(user, first, /^Move down/);
    expect(titles()).toEqual([second, first, ...rest]);
    await choose(user, second, /^Remove/);
    expect(titles()).toEqual([first, ...rest]);
    expect(ops).toEqual(['move']);
    release();
    await waitFor(() => expect(ops).toEqual(['move', 'remove']), WAIT);
    await waitFor(() => expect(screen.getAllByText(/^Removed /).length).toBeGreaterThan(0), WAIT);
    expect(titles()).toEqual([first, ...rest]);
  });

  // Verifies: FR-AUDIO-014, FR-APP-006 (E16: a refused edit takes the later ones back too)
  it('brings the order of the server back when an edit is refused and says why', async () => {
    const user = userEvent.setup();
    const before = await openQueue();
    const { ops, release } = holdFirstEdit(true);
    await choose(user, before[0]!, /^Move down/);
    await choose(user, before[2]!, /^Remove/);
    expect(titles()).not.toEqual(before);
    release();
    expect(await screen.findByText(/Something went wrong on the server/, undefined, WAIT)).toBeInTheDocument();
    expect(titles()).toEqual(before);
    expect(ops).toEqual(['move']);
  });

  // Verifies: FR-AUDIO-014, FR-APP-006 (QU-7a: only the button is ahead; the order is the server's)
  it('turns Shuffle on at once and off again when it is refused', async () => {
    const user = userEvent.setup();
    const before = await openQueue();
    const { release } = holdFirstEdit(true);
    const shuffle = screen.getByRole('button', { name: /^Shuffle is off on / });
    await user.click(shuffle);
    expect(shuffle).toHaveAttribute('aria-pressed', 'true');
    expect(titles()).toEqual(before);
    release();
    await waitFor(() => expect(shuffle).toHaveAttribute('aria-pressed', 'false'), WAIT);
  });

  // Verifies: FR-AUDIO-017, IR-AUDIO-003 (QU-18: a song pressed in an order that never came plays nothing)
  it('plays no other song when the move before the press is refused', async () => {
    const user = userEvent.setup();
    const [first = '', second = ''] = await openQueue();
    const { release } = holdFirstEdit(true);
    await choose(user, first, /^Move down/);
    await user.click(within(list()).getByRole('row', { name: startsWith(`Up next, ${second}, position 1 `) }));
    release();
    expect(await screen.findByText(/Something went wrong on the server/, undefined, WAIT)).toBeInTheDocument();
    await waitFor(() => expect(list()).not.toHaveAttribute('aria-busy', 'true'));
    expect(controls.getRequestLog().filter((entry) => entry.operationId === 'playQueueItem')).toHaveLength(0);
  });

  // Verifies: FR-AUDIO-014, FR-AUDIO-017 (QU-18: the pressed song is the one played once the move is through)
  it('plays the song pressed in the new order after the move', async () => {
    const user = userEvent.setup();
    const [first = '', second = ''] = await openQueue();
    const { release } = holdFirstEdit();
    await choose(user, first, /^Move down/);
    await user.click(within(list()).getByRole('row', { name: startsWith(`Up next, ${second}, position 1 `) }));
    release();
    expect(await within(list()).findByRole('row', { name: startsWith(`Now, ${second},`) }, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-014 (requests go out in the order of the presses)
  it('sends Shuffle after the moves pressed before it', async () => {
    const user = userEvent.setup();
    const [first = '', second = ''] = await openQueue();
    const { ops, release } = holdFirstEdit();
    await choose(user, first, /^Move down/);
    await choose(user, second, /^Move down/);
    await user.click(screen.getByRole('button', { name: /^Shuffle is off on / }));
    release();
    await waitFor(() => expect(ops).toEqual(['move', 'move', 'shuffle']), WAIT);
    await waitFor(() => expect(screen.getAllByText(/^Shuffle on\. Up next shuffled/).length).toBeGreaterThan(0), WAIT);
    expect(screen.queryByText(/changed while you were editing/)).not.toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-014, FR-APP-006 (an edit made while a refusal re-reads the queue is not lost)
  it('sends an edit made while the refusal of the one before is still being read', async () => {
    const user = userEvent.setup();
    const [first = '', second = '', ...rest] = await openQueue();
    const { ops, release } = holdFirstEdit(true);
    let readAgain!: () => void;
    const held = new Promise<void>((resolve) => (readAgain = resolve));
    await choose(user, first, /^Move down/);
    server.use(http.get(`*/playback/sessions/${PATIO}/queue`, () => held as Promise<undefined>));
    release();
    await waitFor(() => expect(titles()).toEqual([first, second, ...rest]), WAIT);
    await choose(user, second, /^Remove/);
    readAgain();
    await waitFor(() => expect(ops).toEqual(['move', 'remove']), WAIT);
    await waitFor(() => expect(titles()).toEqual([first, ...rest]), WAIT);
  });
});
