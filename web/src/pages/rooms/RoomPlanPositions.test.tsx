import { act, cleanup, createEvent, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { createErrorResponse } from '../../mock/routes/common';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { useSession } from '../../session/SessionContext';
import { createStreamEmitter } from '../shared/liveStreamTesting';
import { mockServerLifecycle, renderPage } from '../../test/mockApp';
import { RoomPlanPage } from './RoomPlanPage';

const PLAN_ROUTE = { '/rooms/:roomId/plan': <RoomPlanPage /> };

const { server, store, controls } = mockServerLifecycle('room-plan', {
  beforeAll: () => {
    sizedFloor();
  },
  afterEach: () => {
    server.events.removeAllListeners();
  },
});

const live = createStreamEmitter(store);

const ATTIC = MOCK_IDS.atticRoom;
const LAMP = MOCK_IDS.atticLampSpeaker;
const RADIO = MOCK_IDS.atticRadioSpeaker;

function renderAt(scenario: MockScenarioName, path: string) {
  store.reset(scenario);
  return renderPage(path, PLAN_ROUTE);
}

/** Writes the page sends, with the JSON body of the PUTs. */
function recordRequests() {
  const seen: { method: string; path: string; body: unknown }[] = [];
  server.events.on('request:start', ({ request }) => {
    const entry = { method: request.method, path: new URL(request.url).pathname, body: undefined as unknown };
    seen.push(entry);
    if (request.method === 'PUT') {
      void request
        .clone()
        .json()
        .then((body: unknown) => {
          entry.body = body;
        });
    }
  });
  return seen;
}

const writes = (seen: ReturnType<typeof recordRequests>) =>
  seen.filter((r) => r.method === 'PUT' || r.method === 'DELETE');

/** jsdom has no layout: the 6 m x 4 m floor is 600 x 400 px at the origin, so a client x is plan centimetres and a client y is 400 minus them. */
function sizedFloor() {
  const original = HTMLElement.prototype.getBoundingClientRect;
  HTMLElement.prototype.getBoundingClientRect = function box(this: HTMLElement) {
    if (this.getAttribute('aria-label')?.startsWith('Plan of')) {
      return { left: 0, top: 0, right: 600, bottom: 400, width: 600, height: 400, x: 0, y: 0, toJSON: () => ({}) };
    }
    return original.call(this);
  };
}

const fromBottom = (y: number) => 400 - y;

function floor() {
  return screen.getByLabelText(/^Plan of Attic/);
}

/** The marker of a speaker on the plan, named by where it stands. */
function marker(name: string, where = '') {
  return screen.getByRole('button', { name: new RegExp(`^${name}, ${where}`) });
}

const lamp = () => marker('Attic lamp');

async function loadedAttic() {
  await screen.findByRole('heading', { level: 1, name: 'Room plan' });
  await screen.findByText('Attic', { selector: 'p' });
  // The markers become buttons once listSpeakers answered (RP-6).
  await screen.findByRole('button', { name: /^Attic lamp, 3 m from the left, 2 m from the bottom/ });
}

function status() {
  return screen.getAllByRole('status').map((element) => element.textContent ?? '');
}

async function expectStatus(text: string) {
  await waitFor(() => expect(status()).toContain(text));
}

function pointer(kind: 'Down' | 'Move' | 'Up' | 'Cancel', target: Element, x: number, y: number, pointerId = 1) {
  fireEvent[`pointer${kind}`](target, {
    pointerId,
    button: 0,
    clientX: x,
    clientY: fromBottom(y),
    pointerType: 'mouse',
    bubbles: true,
  });
}

/** A press, a move far enough to be a drag, and the release. */
function drag(target: Element, from: [number, number], to: [number, number]) {
  pointer('Down', target, ...from);
  pointer('Move', target, ...to);
  pointer('Up', target, ...to);
}

const chip = (name: string) =>
  within(screen.getByRole('list', { name: 'Not placed' })).getByRole('button', { name: new RegExp(`^${name}, `) });

/** A real press and click on the floor, with the focus moves of a browser. */
const tapFloor = (user: ReturnType<typeof userEvent.setup>, x: number, y: number) =>
  user.pointer({ keys: '[MouseLeft]', target: floor(), coords: { clientX: x, clientY: fromBottom(y) } });

/**
 * Runs `then` at the first DOM change for which `found` holds, in the microtask after React's commit: before
 * the passive effects, where a timer of the browser can run too.
 */
function atFirstSight(found: () => boolean, then: () => void) {
  const observer = new MutationObserver(() => {
    if (found()) {
      observer.disconnect();
      then();
    }
  });
  observer.observe(document.body, { childList: true, subtree: true, characterData: true, attributes: true });
}

/** Holds the next request of one kind for a position until it is let go; the mock then answers it. */
function holdNext(method: 'put' | 'delete') {
  let release!: () => void;
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  let isFirst = true;
  server.use(
    http[method](`*/rooms/${ATTIC}/plan/positions/:speakerId`, async () => {
      if (isFirst) {
        isFirst = false;
        await held;
      }
    }),
  );
  return release;
}

/** Time for a request that must not come. */
const settle = () => act(() => new Promise((resolve) => window.setTimeout(resolve, 80)));

const bodies = (seen: ReturnType<typeof recordRequests>) => writes(seen).map(({ method, body }) => body ?? method);

describe('FEAT-163.6 floor plan positions', { timeout: 30_000 }, () => {
  // Verifies: FR-SPKR-009 (Speaker placement persists on a room plan)
  it('a drag saves on release, shows the returned position, and Undo restores the last one', async () => {
    const seen = recordRequests();
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    const user = userEvent.setup();

    drag(lamp(), [300, 200], [150, 100]);
    await expectStatus('Attic lamp placed, 1.5 m from the left, 1 m from the bottom.');
    await waitFor(() => expect(writes(seen).find((r) => r.method === 'PUT')?.body).toEqual({ x: 150, y: 100 }));
    expect(writes(seen)).toHaveLength(1);
    expect(store.getRoomPlan(ATTIC)?.positions.get(LAMP)).toEqual({ x: 150, y: 100 });
    expect(marker('Attic lamp', '1.5 m from the left, 1 m from the bottom')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Undo' }));
    await expectStatus('Undone. Attic lamp is back at 3 m from the left, 2 m from the bottom.');
    expect(store.getRoomPlan(ATTIC)?.positions.get(LAMP)).toEqual({ x: 300, y: 200 });
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument();

    // RP-18: a reload shows the saved marker; D-206: y counts from the bottom.
    drag(lamp(), [300, 200], [600, 400]);
    await expectStatus('Attic lamp placed, 6 m from the left, 4 m from the bottom.');
    cleanup();
    renderPage(`/rooms/${ATTIC}/plan`, PLAN_ROUTE);
    await screen.findByRole('button', { name: /^Attic lamp, 6 m from the left, 4 m from the bottom/ });
  });

  // Verifies: FR-SPKR-009 (RP-14: a tap only selects, a tap on the plan then moves)
  it('a press with a few pixels of jitter only selects; a tap on the plan then puts it there', async () => {
    const seen = recordRequests();
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    const user = userEvent.setup();

    drag(lamp(), [300, 200], [303, 202]);
    await user.click(lamp());
    expect(lamp()).toHaveAttribute('aria-pressed', 'true');
    expect(writes(seen)).toHaveLength(0);
    expect(
      screen.getByText('Tap the plan to put Attic lamp there, or use the arrow keys and press Enter.'),
    ).toBeInTheDocument();

    fireEvent.click(floor(), { clientX: 450, clientY: fromBottom(300) });
    await expectStatus('Attic lamp placed, 4.5 m from the left, 3 m from the bottom.');
    expect(store.getRoomPlan(ATTIC)?.positions.get(LAMP)).toEqual({ x: 450, y: 300 });
    // Selected stays selected, and a second tap on the marker lets go.
    expect(lamp()).toHaveAttribute('aria-pressed', 'true');
    await user.click(lamp());
    expect(lamp()).toHaveAttribute('aria-pressed', 'false');
  });

  // Verifies: NFR-APP-002 (Keyboard only)
  it('arrow keys on a selected marker collect steps, Enter saves, Escape goes back and leaving the marker saves', async () => {
    const seen = recordRequests();
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    const user = userEvent.setup();

    lamp().focus();
    // Without a selection the arrow keys scroll the page: nothing moves.
    await user.keyboard('{ArrowRight}');
    expect(writes(seen)).toHaveLength(0);
    await user.keyboard('{Enter}');
    expect(lamp()).toHaveAttribute('aria-pressed', 'true');

    await user.keyboard('{ArrowRight}');
    await user.keyboard('{Shift>}{ArrowUp}{/Shift}');
    expect(marker('Attic lamp', '3.1 m from the left, 3 m from the bottom, Not saved')).toHaveFocus();
    await expectStatus('Attic lamp: 3.1 m from the left, 3 m from the bottom.');
    await user.keyboard('{End}');
    await user.keyboard('{ArrowRight}');
    await expectStatus('At the right edge.');
    expect(writes(seen)).toHaveLength(0);
    await user.keyboard('{Enter}');
    await expectStatus('Attic lamp placed, 6 m from the left, 3 m from the bottom.');
    await waitFor(() => expect(writes(seen)[0]?.body).toEqual({ x: 600, y: 300 }));

    // Escape goes back to where it stands.
    await user.keyboard('{ArrowLeft}');
    expect(marker('Attic lamp', '5.9 m from the left, 3 m from the bottom, Not saved')).toBeInTheDocument();
    await user.keyboard('{Escape}');
    await expectStatus('Attic lamp stays where it was. Nothing was changed.');
    expect(marker('Attic lamp', '6 m from the left, 3 m from the bottom$')).toBeInTheDocument();
    expect(writes(seen)).toHaveLength(1);

    // Focus leaving the marker saves the steps.
    await user.keyboard('{ArrowDown}');
    await user.tab();
    await waitFor(() => expect(writes(seen)).toHaveLength(2));
    await waitFor(() => expect(writes(seen)[1]?.body).toEqual({ x: 600, y: 290 }));
    expect(lamp()).not.toHaveFocus();
    expect(document.body).not.toHaveFocus();
  });

  // Verifies: FR-SPKR-009 (A speaker is placed from the tray and a first placing is undone by clearing it)
  it('a speaker comes out of the tray by a drag or by selecting and tapping, and Undo clears a first placing', async () => {
    const seen = recordRequests();
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    const user = userEvent.setup();
    const chip = within(screen.getByRole('list', { name: 'Not placed' })).getByRole('button', {
      name: 'Attic radio, Not placed, Offline',
    });

    // Released beside the plan, nothing is placed.
    drag(chip, [0, 0], [900, -100]);
    expect(writes(seen)).toHaveLength(0);

    drag(chip, [0, 0], [120, 300]);
    await expectStatus('Attic radio placed, 1.2 m from the left, 3 m from the bottom.');
    expect(screen.queryByRole('list', { name: 'Not placed' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    await expectStatus('Undone. Attic radio is not on the plan.');
    expect(screen.getByRole('button', { name: /^Attic radio, Not placed/ })).toHaveFocus();
    expect(store.getRoomPlan(ATTIC)?.positions.has(RADIO)).toBe(false);
    expect(writes(seen).map((r) => r.method)).toEqual(['PUT', 'DELETE']);

    await user.click(
      within(await screen.findByRole('list', { name: 'Not placed' })).getByRole('button', { name: /^Attic radio/ }),
    );
    fireEvent.click(floor(), { clientX: 200, clientY: fromBottom(100) });
    await expectStatus('Attic radio placed, 2 m from the left, 1 m from the bottom.');
  });

  // Verifies: FR-APP-006 (Failed save)
  it('a failed save puts the marker back where the server has it and says why in a toast', async () => {
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    store.setFault(`/rooms/${ATTIC}/plan/positions/${LAMP}`, { kind: 'network', once: true });

    drag(lamp(), [300, 200], [150, 100]);
    expect(await screen.findByText("Attic lamp: Can't reach the motif server.")).toBeInTheDocument();
    await waitFor(() => expect(marker('Attic lamp', '3 m from the left, 2 m from the bottom$')).toBeInTheDocument());
    expect(store.getRoomPlan(ATTIC)?.positions.get(LAMP)).toEqual({ x: 300, y: 200 });
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument();
  });

  // Verifies: FR-SPKR-009 (A speaker leaves the plan by Clear position)
  it('the row menu clears a position, Undo puts it back, and the exact position checks the values', async () => {
    const seen = recordRequests();
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    const user = userEvent.setup();

    await user.click(screen.getByRole('button', { name: 'More actions for Attic lamp' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Clear position' }));
    await expectStatus('Position of Attic lamp cleared. Attic lamp stays in Attic.');
    expect(store.getRoomPlan(ATTIC)?.positions.has(LAMP)).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    await expectStatus('Undone. Attic lamp is back at 3 m from the left, 2 m from the bottom.');
    expect(store.getRoomPlan(ATTIC)?.positions.get(LAMP)).toEqual({ x: 300, y: 200 });

    // The unplaced speaker has no Clear in its menu.
    await user.click(screen.getByRole('button', { name: 'More actions for Attic radio' }));
    expect(screen.queryByRole('menuitem', { name: 'Clear position' })).not.toBeInTheDocument();
    await user.click(await screen.findByRole('menuitem', { name: 'Exact position' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Position of Attic radio' });
    expect(within(dialog).getByText('The plan is 6 m wide and 4 m deep.')).toBeInTheDocument();
    const left = within(dialog).getByRole('textbox', { name: 'From the left, in metres' });
    const bottom = within(dialog).getByRole('textbox', { name: 'From the bottom, in metres' });
    expect(left).toHaveValue('');
    await user.type(bottom, '5');
    await user.type(left, '1,255');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(within(dialog).getByText('Use a value from 0 m to 4 m.')).toBeInTheDocument();
    await user.clear(left);
    await user.type(left, 'far');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(within(dialog).getByText('Enter a number of metres, for example 4.5.')).toBeInTheDocument();
    expect(writes(seen).filter((r) => r.path.includes(RADIO))).toHaveLength(0);

    await user.clear(left);
    await user.type(left, '1,255');
    await user.clear(bottom);
    await user.type(bottom, '0');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument());
    await expectStatus('Attic radio placed, 1.26 m from the left, 0 m from the bottom.');
    expect(store.getRoomPlan(ATTIC)?.positions.get(RADIO)).toEqual({ x: 126, y: 0 });
  });

  // Verifies: FR-SPKR-009 (D-206: a position is refused for a speaker another device moved out of the room)
  it('E13 a save for a speaker moved to another room meanwhile re-reads the room and says why', async () => {
    const seen = recordRequests();
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    // Another device moved the lamp to the Patio; no event has reached this page yet.
    store.findSpeaker(LAMP)!.roomId = MOCK_IDS.patioRoom;
    store.dropPositionOf(LAMP);

    drag(lamp(), [300, 200], [150, 100]);
    expect(
      await screen.findByText(/This speaker is no longer in this room, so its place on the plan was not changed\./),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('button', { name: /^Attic lamp, / })).not.toBeInTheDocument());
    expect(seen.filter((r) => r.method === 'GET' && r.path.endsWith(`/rooms/${ATTIC}`)).length).toBeGreaterThan(1);
  });

  // Verifies: FR-ROOM-010 (RP-20: a plan deleted meanwhile shows the deleted note, not a missing speaker)
  it('RP-20 a clear on a plan deleted meanwhile (404) shows the deleted note, not a missing speaker', async () => {
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    const user = userEvent.setup();
    server.use(
      http.delete(`*/rooms/${ATTIC}/plan/positions/${LAMP}`, () => createErrorResponse('not_found')),
      http.get(`*/rooms/${ATTIC}/plan`, () => createErrorResponse('not_found')),
    );
    await user.click(screen.getByRole('button', { name: 'More actions for Attic lamp' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Clear position' }));
    expect((await screen.findAllByText('The plan of Attic was deleted.')).length).toBeGreaterThan(0);
    expect(screen.queryByText('That item does not exist or you cannot see it.')).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-006 (RP-20: only the re-read changes what is shown; what the user holds is kept)
  it('RP-20 someone else moves the speaker or resizes the plan while keys hold it: kept, then moved inside', async () => {
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    await live.whenOpen();
    const user = userEvent.setup();
    lamp().focus();
    await user.keyboard('{Enter}');
    await user.keyboard('{Shift>}{ArrowRight}{/Shift}');
    controls.setSpeakerPositionExternally(LAMP, { x: 100, y: 100 });
    expect(
      await screen.findByText('Someone else moved Attic lamp. Saving puts it where you chose.'),
    ).toBeInTheDocument();
    expect(marker('Attic lamp', '4 m from the left, 2 m from the bottom, Not saved')).toBeInTheDocument();

    controls.putRoomPlanExternally(ATTIC, { width: 250, height: 400 });
    await expectStatus(
      'The plan is now 2.5 m wide and 4 m deep. The preview of Attic lamp was moved inside it: 2.5 m from the left, 2 m from the bottom.',
    );
    expect(marker('Attic lamp', '2.5 m from the left, 2 m from the bottom, Not saved')).toBeInTheDocument();
  });

  // Verifies: FR-SPKR-009 (RP-3: a position of a non-member is not drawn)
  it('E11 does not draw a position of a non-member and re-reads the plan once', async () => {
    const seen = recordRequests();
    let served = false;
    server.use(
      http.get(`*/rooms/${ATTIC}/plan`, () => {
        if (served) {
          return undefined;
        }
        served = true;
        return HttpResponse.json({
          roomId: ATTIC,
          width: 600,
          height: 400,
          positions: [
            { speakerId: LAMP, x: 300, y: 200 },
            { speakerId: MOCK_IDS.kitchenSpeaker, x: 10, y: 10 },
          ],
        });
      }),
    );
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    await waitFor(() =>
      expect(seen.filter((r) => r.method === 'GET' && r.path.endsWith(`/rooms/${ATTIC}/plan`))).toHaveLength(2),
    );
    expect(floor()).toHaveAccessibleName('Plan of Attic, 6 m wide and 4 m deep. 1 of 2 speakers placed.');
    expect(floor().textContent).not.toContain('Kitchen');
    await new Promise((resolve) => window.setTimeout(resolve, 200));
    expect(seen.filter((r) => r.method === 'GET' && r.path.endsWith(`/rooms/${ATTIC}/plan`))).toHaveLength(2);
  });
});

describe('FEAT-163.14 moves that are disturbed', { timeout: 30_000 }, () => {
  async function openAttic() {
    const seen = recordRequests();
    renderAt('room-plan', `/rooms/${ATTIC}/plan`);
    await loadedAttic();
    await live.whenOpen();
    return { seen, user: userEvent.setup() };
  }

  /** The next plain tap selects: nothing of the move before is left. */
  async function expectNextTapSelects(user: ReturnType<typeof userEvent.setup>, target: () => HTMLElement) {
    await settle();
    await user.click(target());
    expect(target()).toHaveAttribute('aria-pressed', 'true');
  }

  // Verifies: FR-SPKR-009 (RP-14: Escape ends the drag, also while the pointer stays down)
  it('Escape in a drag cancels it for good: moving on and the release save and select nothing', async () => {
    const { seen, user } = await openAttic();
    pointer('Down', lamp(), 300, 200);
    pointer('Move', lamp(), 150, 100);
    expect(marker('Attic lamp', '1.5 m from the left, 1 m from the bottom')).toHaveAttribute('data-state', 'held');
    fireEvent.keyDown(lamp(), { key: 'Escape' });
    await expectStatus('Attic lamp stays where it was. Nothing was changed.');
    pointer('Move', lamp(), 100, 300);
    expect(marker('Attic lamp', '3 m from the left, 2 m from the bottom$')).toBeInTheDocument();
    pointer('Up', lamp(), 100, 300);
    fireEvent.click(lamp());
    fireEvent.click(floor(), { clientX: 100, clientY: 100 });
    expect(lamp()).toHaveAttribute('aria-pressed', 'false');
    await expectNextTapSelects(user, lamp);
    expect(writes(seen)).toHaveLength(0);
  });

  // Verifies: FR-SPKR-009 (RP-14: one pointer drags, a second one changes nothing)
  it('a second finger on the same marker or on another speaker leaves the running drag alone', async () => {
    const { seen } = await openAttic();
    pointer('Down', lamp(), 300, 200);
    pointer('Move', lamp(), 200, 200);
    pointer('Down', lamp(), 300, 200, 2);
    pointer('Move', lamp(), 500, 300, 2);
    pointer('Down', chip('Attic radio'), 0, 0, 3);
    pointer('Up', chip('Attic radio'), 0, 0, 3);
    fireEvent.click(chip('Attic radio'));
    pointer('Up', lamp(), 500, 300, 2);
    expect(marker('Attic lamp', '2 m from the left, 2 m from the bottom')).toHaveAttribute('data-state', 'held');
    pointer('Move', lamp(), 150, 100);
    pointer('Up', lamp(), 150, 100);
    await expectStatus('Attic lamp placed, 1.5 m from the left, 1 m from the bottom.');
    await waitFor(() => expect(bodies(seen)).toEqual([{ x: 150, y: 100 }]));
    expect(chip('Attic radio')).toHaveAttribute('aria-pressed', 'false');
  });

  // Verifies: FR-SPKR-009 (a press whose end the browser never told does not block the next touch)
  it('a new first finger ends a drag whose finger was never reported up', async () => {
    const { seen } = await openAttic();
    const finger = (pointerId: number, isPrimary: boolean) => ({ pointerId, isPrimary, pointerType: 'touch', bubbles: true });
    fireEvent.pointerDown(lamp(), { ...finger(1, true), clientX: 300, clientY: 200 });
    fireEvent.pointerMove(lamp(), { ...finger(1, true), clientX: 150, clientY: 300 });
    fireEvent.pointerDown(chip('Attic radio'), finger(2, false));
    expect(marker('Attic lamp', '1.5 m from the left, 1 m from the bottom')).toHaveAttribute('data-state', 'held');
    fireEvent.pointerDown(chip('Attic radio'), finger(3, true));
    expect(marker('Attic lamp', '3 m from the left, 2 m from the bottom$')).toBeInTheDocument();
    fireEvent.pointerUp(chip('Attic radio'), finger(3, true));
    fireEvent.click(chip('Attic radio'));
    expect(chip('Attic radio')).toHaveAttribute('aria-pressed', 'true');
    await settle();
    expect(writes(seen)).toHaveLength(0);
  });

  // Verifies: FR-SPKR-009 (a drag the browser takes away places nothing)
  it('a cancelled pointer puts the marker back and leaves no point for a later press', async () => {
    const { seen, user } = await openAttic();
    pointer('Down', lamp(), 300, 200);
    pointer('Move', lamp(), 150, 100);
    pointer('Cancel', lamp(), 150, 100);
    expect(marker('Attic lamp', '3 m from the left, 2 m from the bottom$')).toBeInTheDocument();
    await expectNextTapSelects(user, () => chip('Attic radio'));
    expect(writes(seen)).toHaveLength(0);
  });

  // Verifies: FR-APP-006, FR-SPKR-009 (RP-20: placed by someone else while its chip is dragged; the drag goes on)
  it('a drag out of the tray outlives its chip when someone else places the speaker meanwhile', async () => {
    const { seen, user } = await openAttic();
    const held = chip('Attic radio');
    pointer('Down', held, 0, 0);
    pointer('Move', held, 120, 300);
    controls.setSpeakerPositionExternally(RADIO, { x: 500, y: 50 });
    expect(
      await screen.findByText('Someone else moved Attic radio. Saving puts it where you chose.'),
    ).toBeInTheDocument();
    await waitFor(() => expect(held).not.toBeInTheDocument());
    expect(marker('Attic radio', '1.2 m from the left, 3 m from the bottom')).toHaveAttribute('data-state', 'held');
    pointer('Move', document.body, 200, 100);
    pointer('Up', document.body, 200, 100);
    await expectStatus('Attic radio placed, 2 m from the left, 1 m from the bottom.');
    expect(bodies(seen)).toEqual([{ x: 200, y: 100 }]);
    await expectNextTapSelects(user, lamp);
  });

  // Verifies: FR-APP-006, FR-SPKR-009 (RP-19, RP-20: what is dragged goes away; nothing of the drag is left)
  it.each([
    {
      why: 'the speaker leaves the room',
      change: () => {
        store.findSpeaker(LAMP)!.roomId = MOCK_IDS.patioRoom;
        store.dropPositionOf(LAMP);
        live.changed('room', ATTIC);
      },
      told: 'Attic lamp is no longer in Attic. Its position was cleared.',
    },
    {
      why: 'the right to move it is lost',
      change: () => controls.replaceDirectGrants(MOCK_IDS.annaUser, 'speakers', [{ itemId: RADIO, manage: true }]),
      told: 'Attic lamp stays where it was. Nothing was changed.',
    },
  ])('a drag ends when $why, and the next press saves nothing', async ({ change, told }) => {
    const { seen, user } = await openAttic();
    pointer('Down', lamp(), 300, 200);
    pointer('Move', lamp(), 150, 100);
    change();
    await expectStatus(told);
    pointer('Move', document.body, 100, 100);
    pointer('Up', document.body, 100, 100);
    await expectNextTapSelects(user, () => chip('Attic radio'));
    expect(writes(seen)).toHaveLength(0);
  });

  // Verifies: FR-ROOM-010 (RP-20: the hold ends with the plan)
  it('deleting the plan ends a drag on it, and a plan drawn anew starts without it', async () => {
    const { seen } = await openAttic();
    pointer('Down', lamp(), 300, 200);
    pointer('Move', lamp(), 150, 100);
    // The pointer is let go as soon as the page says so, outside `act`, which would run React's effects first.
    atFirstSight(
      () => screen.queryByText('The plan of Attic was deleted.') !== null,
      () => {
        const up = createEvent.pointerUp(document.body, { pointerId: 1, clientX: 150, clientY: fromBottom(100) });
        document.body.dispatchEvent(up);
      },
    );
    store.deleteRoomPlanAndEmit(ATTIC);
    expect(await screen.findByText('The plan of Attic was deleted.')).toBeInTheDocument();
    controls.putRoomPlanExternally(ATTIC, { width: 600, height: 400 });
    expect(await screen.findByRole('list', { name: 'Not placed' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Attic lamp, .* from the left/ })).not.toBeInTheDocument();
    await settle();
    expect(writes(seen)).toHaveLength(0);
  });

  // Verifies: FR-SPKR-009, FR-APP-006 (RP-19: the selection goes with the right, and does not come back by itself)
  it('losing the right to a selected speaker lets go of it', async () => {
    const { user } = await openAttic();
    const hint = 'Tap the plan to put Attic lamp there, or use the arrow keys and press Enter.';
    await user.click(lamp());
    expect(screen.getByText(hint)).toBeInTheDocument();
    controls.replaceDirectGrants(MOCK_IDS.annaUser, 'speakers', [{ itemId: RADIO, manage: true }]);
    await waitFor(() => expect(screen.queryByText(hint)).not.toBeInTheDocument());
    controls.replaceDirectGrants(MOCK_IDS.annaUser, 'speakers', [
      { itemId: RADIO, manage: true },
      { itemId: LAMP, manage: true },
    ]);
    await screen.findByRole('button', { name: /^Attic lamp, 3 m from the left/ });
    expect(lamp()).toHaveAttribute('aria-pressed', 'false');
  });

  // Verifies: FR-SPKR-009 (RP-13, RP-14: the tap is where the user wants it, the steps before it are not saved)
  it('a tap on the plan after arrow keys replaces the steps, and Undo goes back to before them', async () => {
    const { seen, user } = await openAttic();
    await user.click(lamp());
    await user.keyboard('{Shift>}{ArrowRight}{/Shift}');
    expect(marker('Attic lamp', '4 m from the left, 2 m from the bottom, Not saved')).toBeInTheDocument();
    await tapFloor(user, 100, 50);
    await expectStatus('Attic lamp placed, 1 m from the left, 0.5 m from the bottom.');
    await waitFor(() => expect(bodies(seen)).toEqual([{ x: 100, y: 50 }]));
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    await expectStatus('Undone. Attic lamp is back at 3 m from the left, 2 m from the bottom.');
  });

  // Verifies: FR-SPKR-009 (RP-15: one request at a time for a speaker, and the newest point wins)
  it('taps during a slow save are kept: the last one is sent once the save has ended', async () => {
    const { seen, user } = await openAttic();
    const release = holdNext('put');
    await user.click(lamp());
    await tapFloor(user, 100, 50);
    await tapFloor(user, 200, 150);
    await tapFloor(user, 500, 350);
    expect(marker('Attic lamp', '5 m from the left, 3.5 m from the bottom')).toBeInTheDocument();
    await settle();
    expect(bodies(seen)).toEqual([{ x: 100, y: 50 }]);
    release();
    await expectStatus('Attic lamp placed, 5 m from the left, 3.5 m from the bottom.');
    expect(bodies(seen)).toEqual([{ x: 100, y: 50 }, { x: 500, y: 350 }]);
    expect(store.getRoomPlan(ATTIC)?.positions.get(LAMP)).toEqual({ x: 500, y: 350 });
  });

  // Verifies: FR-SPKR-009, FR-APP-006 (RP-17a: a failed Undo can be tried again, with the focus on the marker)
  it('Undo that fails is offered again, and the focus goes to the marker', async () => {
    const { user } = await openAttic();
    drag(lamp(), [300, 200], [150, 100]);
    await expectStatus('Attic lamp placed, 1.5 m from the left, 1 m from the bottom.');
    store.setFault(`/rooms/${ATTIC}/plan/positions/${LAMP}`, { kind: 'network', once: true });
    screen.getByRole('button', { name: 'Undo' }).focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText("Attic lamp: Can't reach the motif server.")).toBeInTheDocument();
    expect(lamp()).toHaveFocus();
    await user.click(await screen.findByRole('button', { name: 'Undo' }));
    await expectStatus('Undone. Attic lamp is back at 3 m from the left, 2 m from the bottom.');
    expect(lamp()).toHaveFocus();
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument();
  });

  // Verifies: FR-SPKR-009 (RP-17a: Undo takes back the change that is on its way)
  it('Undo during a running save waits for it and takes that change back', async () => {
    const { seen, user } = await openAttic();
    drag(lamp(), [300, 200], [150, 100]);
    await expectStatus('Attic lamp placed, 1.5 m from the left, 1 m from the bottom.');
    const release = holdNext('put');
    drag(lamp(), [150, 100], [500, 300]);
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    await settle();
    expect(writes(seen)).toHaveLength(2);
    release();
    await expectStatus('Undone. Attic lamp is back at 1.5 m from the left, 1 m from the bottom.');
    expect(bodies(seen).slice(1)).toEqual([{ x: 500, y: 300 }, { x: 150, y: 100 }]);
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument());
  });

  // Verifies: FR-SPKR-009, FR-APP-006 (RP-17a: a save whose answer is lost may have reached the server)
  it('Undo is sent also when the answer of the save it waited for is lost', async () => {
    const { seen, user } = await openAttic();
    drag(lamp(), [300, 200], [150, 100]);
    await expectStatus('Attic lamp placed, 1.5 m from the left, 1 m from the bottom.');
    let lose!: () => void;
    const held = new Promise<void>((resolve) => {
      lose = resolve;
    });
    server.use(
      http.put(
        `*/rooms/${ATTIC}/plan/positions/${LAMP}`,
        async () => {
          store.getRoomPlan(ATTIC)!.positions.set(LAMP, { x: 500, y: 300 });
          await held;
          return HttpResponse.error();
        },
        { once: true },
      ),
    );
    drag(lamp(), [150, 100], [500, 300]);
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    lose();
    await expectStatus('Undone. Attic lamp is back at 1.5 m from the left, 1 m from the bottom.');
    expect(store.getRoomPlan(ATTIC)?.positions.get(LAMP)).toEqual({ x: 150, y: 100 });
    expect(bodies(seen).at(-1)).toEqual({ x: 150, y: 100 });
  });

  // Verifies: FR-APP-005, FR-SPKR-009 (what waits for a running request belongs to the user who asked for it)
  it.each([
    { what: 'a tap', act: (user: ReturnType<typeof userEvent.setup>) => tapFloor(user, 500, 350) },
    { what: 'an Undo of a first placing', act: (user: ReturnType<typeof userEvent.setup>) => user.click(screen.getByRole('button', { name: 'Undo' })) },
  ])('$what that waits is not sent after a sign-out', async ({ what, act: ask }) => {
    const seen = recordRequests();
    store.reset('room-plan');
    let signOut!: () => Promise<unknown>;
    function Leaver() {
      ({ signOut } = useSession());
      return <RoomPlanPage />;
    }
    renderPage(`/rooms/${ATTIC}/plan`, { '/rooms/:roomId/plan': <Leaver /> });
    await loadedAttic();
    await live.whenOpen();
    const user = userEvent.setup();
    if (what !== 'a tap') {
      // Placed, then cleared elsewhere: Undo while it is being placed again waits to clear it.
      drag(chip('Attic radio'), [0, 0], [120, 300]);
      await expectStatus('Attic radio placed, 1.2 m from the left, 3 m from the bottom.');
      store.getRoomPlan(ATTIC)!.positions.delete(RADIO);
      live.changed('roomPlan', ATTIC);
      await user.click(await waitFor(() => chip('Attic radio')));
    } else {
      await user.click(lamp());
    }
    const before = writes(seen).length;
    const release = holdNext('put');
    await tapFloor(user, 100, 50);
    await ask(user);
    await act(async () => {
      void signOut();
      await Promise.resolve();
    });
    release();
    await settle();
    await settle();
    expect(writes(seen).filter(({ path }) => path.includes('/positions/'))).toHaveLength(before + 1);
  });

  // Verifies: FR-SPKR-009 (RP-17: a position being cleared is not moved at the same time)
  it('a marker cannot be dragged while its position is being cleared', async () => {
    const { seen, user } = await openAttic();
    const release = holdNext('delete');
    await user.click(screen.getByRole('button', { name: 'More actions for Attic lamp' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Clear position' }));
    await waitFor(() => expect(writes(seen)).toHaveLength(1));
    drag(lamp(), [300, 200], [150, 100]);
    await settle();
    expect(bodies(seen)).toEqual(['DELETE']);
    release();
    await expectStatus('Position of Attic lamp cleared. Attic lamp stays in Attic.');
    expect(store.getRoomPlan(ATTIC)?.positions.has(LAMP)).toBe(false);
  });

  // Verifies: NFR-APP-002 (RP-13: only a focus that moves on in the page saves the steps)
  it('switching to another window keeps the collected steps unsaved', async () => {
    const { seen, user } = await openAttic();
    await user.click(lamp());
    await user.keyboard('{ArrowRight}');
    // The window loses the focus: the marker hears a blur but stays the active element of the page.
    fireEvent.blur(lamp());
    await settle();
    expect(writes(seen)).toHaveLength(0);
    expect(marker('Attic lamp', '3.1 m from the left, 2 m from the bottom, Not saved')).toHaveFocus();
    await user.keyboard('{Enter}');
    await expectStatus('Attic lamp placed, 3.1 m from the left, 2 m from the bottom.');
  });

  // Verifies: NFR-APP-002 (RP-13: the focus follows the speaker out of the tray, and back when it is refused)
  it('a refused placing by keys leaves the focus on the chip', async () => {
    const { user } = await openAttic();
    store.setFault(`/rooms/${ATTIC}/plan/positions/${RADIO}`, { kind: 'network', once: true });
    chip('Attic radio').focus();
    // The focus at the moment the chip is back: on the body, the focus rescue of a live read takes it to the heading.
    const radioChip = () => screen.queryByRole('button', { name: /^Attic radio, Not placed/ });
    let left = false;
    let focusedOnReturn: Element | null = null;
    atFirstSight(
      () => {
        left ||= radioChip() === null;
        return left && radioChip() !== null;
      },
      () => (focusedOnReturn = document.activeElement),
    );
    await user.keyboard('{Enter}{ArrowUp}');
    expect(await screen.findByText("Attic radio: Can't reach the motif server.")).toBeInTheDocument();
    await waitFor(() => expect(focusedOnReturn).toBe(radioChip()));
    await waitFor(() => expect(chip('Attic radio')).toHaveFocus());
    await user.keyboard('{ArrowUp}');
    await expectStatus('Attic radio placed, 3 m from the left, 2 m from the bottom.');
    expect(marker('Attic radio')).toHaveFocus();
  });

  // Verifies: FR-SPKR-009 (E5: the plan was resized before the point arrived)
  it('E5 a point outside a plan that was resized meanwhile goes back and says why', async () => {
    await openAttic();
    const release = holdNext('put');
    drag(lamp(), [300, 200], [500, 100]);
    controls.putRoomPlanExternally(ATTIC, { width: 400, height: 400 });
    release();
    expect(
      await screen.findByText(
        /^Attic lamp: That point is outside the plan, which is now 4 m wide and 4 m deep\./,
      ),
    ).toBeInTheDocument();
    await waitFor(() => expect(marker('Attic lamp', '3 m from the left, 2 m from the bottom$')).toBeInTheDocument());
  });
});
