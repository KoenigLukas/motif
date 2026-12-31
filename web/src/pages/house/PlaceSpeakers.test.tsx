import { act, createEvent, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { delay, http, HttpResponse } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createErrorResponse } from '../../mock/routes/common';
import { MOCK_IDS, type MockScenarioName } from '../../mock/scenarios';
import { useSession } from '../../session/SessionContext';
import { findFailure, mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { HousePage } from '.';
import type * as Views from './HouseView';
import type { HouseModel } from './HouseView';

/** jsdom draws nothing: 100 px are a metre, 0, 0 is the axis of the house. */
const picture = vi.hoisted(() => ({ speaker: null as unknown, model: null as unknown, turns: 0, yaw: 0, isBroken: false, roomToDraw: false }));
vi.mock('./HouseView', async (original) => {
  const none = () => undefined;
  class HouseView {
    constructor() {
      if (picture.isBroken) throw new Error('WebGL2 is not available.');
    }
    holdSpeaker = (held: unknown) => void (picture.speaker = held);
    setModel = (model: unknown) => void (picture.model = model);
    setRoomToDraw = (isOn: boolean) => void (picture.roomToDraw = isOn);
    floorPoint = ({ x, y }: { x: number; y: number }) => ({ x: x / 100, z: y / 100 });
    turn = () => void (picture.turns += 1);
    zoom = () => true;
    pan = none;
    yaw = () => picture.yaw;
    metreAt = () => 100;
    hit = () => null;
    hold = none;
    setArranging = none;
    setMarks = none;
    draw = none;
    dispose = none;
    refit = none;
    setStage = none;
    setLevel = none;
    choose = none;
    setPicked = none;
    setStill = none;
    setSounding = none;
    setLook = none;
    setScheme = none;
  }
  return { ...(await original<typeof Views>()), HouseView };
});

const { server, store, controls } = mockServerLifecycle('room-plan');
const { annaUser, atticRoom: attic, atticLampSpeaker: lamp, atticRadioSpeaker: radio, kitchenRoom, deckSpeaker: deck, studyRoom, patioRoom } = MOCK_IDS;

interface Sent {
  readonly method: string;
  readonly path: string;
  readonly body: unknown;
}
let sent: Sent[] = [];

const positions = (roomId = attic) => store.getRoomPlan(roomId)!.positions;
const model = () => picture.model as HouseModel;
const drawnSpeaker = (id: string) => model().levels.flatMap(({ speakers }) => speakers).find((each) => each.id === id)!;
const status = () => document.querySelector<HTMLElement>('main p[role="status"]')!;
const says = (text: string) => waitFor(() => expect(status()).toHaveTextContent(text), WAIT);
const undo = () => screen.getByRole('button', { name: 'Undo' });
const button = (name: string) => screen.getByRole('button', { name });
const inRoom = (name: string) => within(screen.getByRole('list', { name: `Speakers to move in ${name}` }));
const isLive = () => waitFor(() => expect(controls.getStreamObservation().total).toBe(1), WAIT);
const nameChanged = () => act(() => controls.mutateAndEmit(() => undefined, { type: 'resource_changed', resourceType: 'roomPlan', resourceId: attic }));

beforeEach(() => {
  Object.assign(picture, { speaker: null, model: null, turns: 0, yaw: 0, isBroken: false, roomToDraw: false });
  sent = [];
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    unobserve() {}
    disconnect() {}
  });
  HTMLElement.prototype.setPointerCapture = () => undefined;
  const onRequest = ({ request }: { request: Request }) => {
    const path = new URL(request.url).pathname.replace('/api/v1', '');
    if (request.method === 'GET' || path.startsWith('/auth')) return;
    const entry = { method: request.method, path, body: undefined as unknown };
    sent.push(entry);
    if (request.method !== 'DELETE') void request.clone().json().then((body: unknown) => (entry.body = body));
  };
  server.events.on('request:start', onRequest);
  return () => {
    server.events.removeAllListeners();
    vi.unstubAllGlobals();
  };
});

async function open(roomId = attic, scenario: MockScenarioName = 'room-plan') {
  if (scenario !== 'room-plan') store.reset(scenario);
  const user = userEvent.setup();
  const view = renderPage(`/house?room=${roomId}`, { '/house': <HousePage /> }, { shellLiveViews: true });
  await screen.findByRole('heading', { level: 2 }, WAIT);
  return { user, ...view };
}

/** Opens the room and starts moving its speakers; the finger works on the grips of the picture. */
async function place(roomId = attic, scenario: MockScenarioName = 'room-plan') {
  const view = await open(roomId, scenario);
  await view.user.click(await screen.findByRole('button', { name: 'Move speakers' }, WAIT));
  if (!picture.isBroken) await waitFor(() => expect(view.container.querySelector('[data-speaker-grip]')).not.toBeNull(), WAIT);
  return { ...view, ...fingersOn(view.container) };
}

function fingersOn(container: HTMLElement) {
  const box = () => container.querySelector<HTMLElement>('[data-house-picture]')!;
  const event = (x: number, z: number, pointerId = 1) => ({ pointerId, button: 0, isPrimary: pointerId === 1, clientX: x * 100, clientY: z * 100 });
  const down = (id: string, pointerId = 1) => {
    const { x, z } = drawnSpeaker(id);
    fireEvent.pointerDown(container.querySelector(`[data-speaker-grip="${id}"]`)!, event(x, z, pointerId));
  };
  const move = (x: number, z: number, pointerId = 1) => fireEvent.pointerMove(box(), event(x, z, pointerId));
  const up = (x: number, z: number, pointerId = 1) => fireEvent.pointerUp(box(), event(x, z, pointerId));
  /** Takes a speaker in its middle and carries it by some metres. */
  const drag = (id: string, dx: number, dz: number) => {
    const { x, z } = drawnSpeaker(id);
    down(id);
    move(x + dx, z + dz);
    up(x + dx, z + dz);
  };
  return { box, down, move, up, drag };
}

/** Sizes the open room by numbers. */
const typeWidth = async (user: ReturnType<typeof userEvent.setup>, metres: string) => {
  await user.click(button('Exact size'));
  const dialog = within(screen.getByRole('alertdialog', { name: 'Change size of the plan' }));
  const width = dialog.getByRole('textbox', { name: 'Width in metres' });
  await user.clear(width);
  await user.type(width, metres);
  await user.click(dialog.getByRole('button', { name: 'Save' }));
};

describe('Speakers moved in their room', { timeout: 30_000 }, () => {
  // Verifies: FR-SPKR-009, FR-ROOM-010 (a drag saves on release in plan centimetres, a second finger changes nothing, Undo puts it back)
  it('saves a dragged speaker on release and takes it back', async () => {
    const { drag, down, move, up, user } = await place();
    const start = drawnSpeaker(lamp);
    down(lamp);
    move(start.x + 1, start.z - 0.5);
    expect(picture.speaker).toMatchObject({ id: lamp });
    // Another finger neither moves nor ends what the first one holds.
    down(radio, 2);
    move(start.x - 2, start.z, 2);
    up(start.x - 2, start.z, 2);
    expect(sent).toHaveLength(0);
    up(start.x + 1, start.z - 0.5);
    await says('Attic lamp is in its place.');
    expect(sent).toEqual([{ method: 'PUT', path: `/rooms/${attic}/plan/positions/${lamp}`, body: { x: 400, y: 250 } }]);
    expect(drawnSpeaker(lamp).x).toBeCloseTo(start.x + 1, 5);
    expect(picture.speaker).toBeNull();

    // Far beyond the walls it stays inside them.
    drag(lamp, 30, 30);
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 570, y: 30 }), WAIT);
    await user.click(undo());
    await says('Attic lamp is back where it was.');
    await user.click(undo());
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 300, y: 200 }), WAIT);
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-SPKR-009 (a speaker without a place is dragged out of the tidy row; Undo clears a first placing)
  it('places a speaker from the row and clears it again by Undo', async () => {
    const { drag, user } = await place();
    drag(radio, 0, -1);
    await waitFor(() => expect(positions().get(radio)).toBeDefined(), WAIT);
    await user.click(undo());
    await says('Attic radio is back where it was.');
    expect(positions().has(radio)).toBe(false);
    expect(sent.map(({ method }) => method)).toEqual(['PUT', 'DELETE']);
  });

  // Verifies: FR-ROOM-008, FR-SPKR-009, NFR-APP-002 (a speaker of another room joins from the card, says so, and is in the hand of the keys at once)
  it('adds a speaker from the card of the room and goes on to place it', async () => {
    const { user } = await open();
    await user.click(await screen.findByRole('button', { name: 'Add speakers' }, WAIT));
    const dialog = within(await screen.findByRole('dialog', undefined, WAIT));
    await user.click(await dialog.findByRole('checkbox', { name: /^Deck/ }, WAIT));
    expect(dialog.getByText('Now in room Patio. Adding moves it to Attic.')).toBeInTheDocument();
    await user.click(dialog.getByRole('button', { name: 'Add Deck' }));
    const row = await screen.findByRole('button', { name: 'Deck', pressed: true }, WAIT);
    expect(sent).toEqual([{ method: 'POST', path: `/rooms/${attic}/members`, body: { addSpeakerIds: [deck] } }]);
    expect(inRoom('Attic').getByRole('button', { name: 'Deck' })).toBe(row);
    await waitFor(() => expect(row).toHaveFocus(), WAIT);
    await user.keyboard('{ArrowUp}{Enter}');
    await waitFor(() => expect(positions().has(deck)).toBe(true), WAIT);
  });

  // Verifies: FR-ROOM-008, FR-SPKR-009 (the same while speakers are moved; Cancel changes nothing)
  it('adds a speaker while others are moved', async () => {
    const { user } = await place();
    await user.click(button('Add speakers'));
    await user.click(within(await screen.findByRole('dialog', undefined, WAIT)).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(button('Add speakers')).toHaveFocus(), WAIT);
    expect(sent).toEqual([]);
    await user.click(button('Add speakers'));
    const dialog = within(await screen.findByRole('dialog', undefined, WAIT));
    await user.click(await dialog.findByRole('checkbox', { name: /^Deck/ }, WAIT));
    await user.click(dialog.getByRole('button', { name: 'Add Deck' }));
    expect(await inRoom('Attic').findByRole('button', { name: 'Deck', pressed: true }, WAIT)).toBeInTheDocument();
    expect(drawnSpeaker(deck).roomId).toBe(attic);
  });

  // Verifies: FR-ROOM-005, FR-ROOM-008 (only for those who manage the room, and not while it plays)
  it('offers no more speakers without the right, and says why they stay while the room plays', async () => {
    controls.startRoomPlayback(attic);
    const { user } = await open();
    const add = await screen.findByRole('button', { name: 'Add speakers' }, WAIT);
    await user.click(add);
    expect(screen.getByText("Speakers can't change while Attic is playing.")).toBeVisible();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    await isLive();
    store.permissions.replaceDirectGrants(annaUser, 'rooms', [{ itemId: attic, manage: false }]);
    act(() => controls.mutateAndEmit(() => undefined, { type: 'resource_changed', resourceType: 'rights' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Add speakers' })).not.toBeInTheDocument(), WAIT);
  });

  // Verifies: NFR-APP-002, FR-APP-018 (the two icons beside "Speakers" say in words what they do, also to the keyboard)
  it('names the icons on the card in a hint, and gives the reason there while the room plays', async () => {
    const { user } = await open();
    const move = await screen.findByRole('button', { name: 'Move speakers' }, WAIT);
    while (document.activeElement !== move) await user.tab();
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Move speakers');
    await user.tab();
    expect(button('Add speakers')).toHaveFocus();
    await waitFor(() => expect(screen.getByRole('tooltip')).toHaveTextContent('Add speakers'));
    await isLive();
    act(() => controls.mutateAndEmit(() => controls.startRoomPlayback(attic), { type: 'resource_changed', resourceType: 'room', resourceId: attic }));
    await waitFor(() => expect(screen.getByRole('tooltip')).toHaveTextContent("Speakers can't change while Attic is playing."), WAIT);
  });

  // Verifies: FR-ROOM-010 (a room without a plan gets one in the size it is drawn in with the first drop, and only if the user may)
  it.each([
    { may: true, requests: ['PUT', 'PUT'] },
    { may: false, requests: ['PUT'] },
  ])('gives a room without a size the one it is drawn in: allowed $may', async ({ may, requests }) => {
    if (!may) server.use(http.put(`*/api/v1/rooms/${attic}/plan`, () => createErrorResponse('forbidden')));
    const { drag } = await place(attic, 'room-plan-none');
    drag(lamp, 0, -1);
    await waitFor(() => expect(sent).toHaveLength(requests.length), WAIT);
    expect(sent[0]).toMatchObject({ path: `/rooms/${attic}/plan`, body: { width: 420, height: 340 } });
    if (may) await waitFor(() => expect(positions().has(lamp)).toBe(true), WAIT);
    else expect(await screen.findByText('Attic lamp was not placed: Attic has no size yet, and you may not set one.', undefined, WAIT)).toBeInTheDocument();
    expect(sent.map(({ method }) => method)).toEqual(requests);
  });

  // Verifies: FR-ROOM-010 (a plan someone made meanwhile is used, not overwritten)
  it('does not overwrite a plan made by someone else', async () => {
    const { drag } = await place(attic, 'room-plan-none');
    controls.putRoomPlanExternally(attic, { width: 800, height: 800 });
    drag(lamp, 0, -1);
    await waitFor(() => expect(positions().has(lamp)).toBe(true), WAIT);
    // Dropped on the floor it was drawn in, it stays as far from the middle of the room on the larger plan.
    expect(positions().get(lamp)).toEqual({ x: 369, y: 360 });
    expect(store.getRoomPlan(attic)).toMatchObject({ width: 800, height: 800 });
    expect(sent.map(({ path }) => path)).toEqual([`/rooms/${attic}/plan/positions/${lamp}`]);
  });

  // Verifies: FR-APP-006, FR-SPKR-009 (a refused save goes back and says why, and leaves nothing to undo)
  it('puts a speaker back when its save is refused', async () => {
    const { drag } = await place();
    const start = drawnSpeaker(lamp).x;
    server.use(http.put('*/api/v1/rooms/:roomId/plan/positions/:speakerId', () => createErrorResponse('internal_error'), { once: true }));
    drag(lamp, 1, 0);
    await findFailure('Attic lamp: ');
    await waitFor(() => expect(drawnSpeaker(lamp).x).toBeCloseTo(start, 5), WAIT);
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
    expect(positions().get(lamp)).toEqual({ x: 300, y: 200 });
  });

  // Verifies: FR-SPKR-009 (Undo does not overwrite a move of someone else, says so without blaming, and older steps stay)
  it('leaves a speaker where someone else put it, and takes back the step before', async () => {
    const { drag, user } = await place();
    drag(radio, 0, -1);
    await waitFor(() => expect(positions().has(radio)).toBe(true), WAIT);
    drag(lamp, 1, 0);
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 400, y: 200 }), WAIT);
    controls.setSpeakerPositionExternally(lamp, { x: 100, y: 100 });
    await user.click(undo());
    expect(await screen.findByText('Attic lamp has been moved since. It stays where it is.', undefined, WAIT)).toBeInTheDocument();
    expect(positions().get(lamp)).toEqual({ x: 100, y: 100 });
    await user.click(undo());
    await waitFor(() => expect(positions().has(radio)).toBe(false), WAIT);
  });

  // Verifies: FR-SPKR-009, NFR-APP-002 (keys move 10 cm and 50 cm from the panel, Enter saves, Escape reverts, then leaves)
  it('moves a speaker by keys', async () => {
    const { user } = await place();
    const chip = () => inRoom('Attic').getByRole('button', { name: 'Attic lamp' });
    chip().focus();
    await user.keyboard('{Enter}');
    expect(chip()).toHaveAttribute('aria-pressed', 'true');
    await user.keyboard('{ArrowRight}{Shift>}{ArrowUp}{/Shift}');
    await says('Attic lamp: 3.1 m from the left, 2.5 m from the front.');
    expect(sent).toHaveLength(0);
    await user.keyboard('{Escape}');
    await says('Attic lamp stays where it was. Nothing was changed.');
    expect(screen.getByText('Attic lamp: 3 m from the left, 2 m from the front.')).toBeInTheDocument();
    await user.keyboard('{ArrowLeft}{ArrowDown}{Enter}');
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 290, y: 190 }), WAIT);
    // At the wall the arrows say so and go no further; leaving the chip saves.
    await user.keyboard('{Shift>}{ArrowLeft>8}{/Shift}');
    await says('Attic lamp: 0.3 m from the left, 1.9 m from the front. At the wall.');
    await user.tab();
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 30, y: 190 }), WAIT);
    expect(sent).toHaveLength(2);
    await user.keyboard('{Escape}');
    expect(await screen.findByRole('heading', { level: 2, name: 'Attic' }, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-ROOM-010, FR-SPKR-009 (where nothing can be drawn the panel does it all: numbers that are checked, clearing, Undo)
  it('works from the panel alone without a picture', async () => {
    picture.isBroken = true;
    const { user, container } = await place();
    expect(container.querySelector('[data-house-picture]')).toBeNull();
    await user.click(inRoom('Attic').getByRole('button', { name: 'Attic radio' }));
    expect(screen.getByText('Attic radio has no place yet.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Clear position' })).toBeNull();
    await user.click(button('Exact position'));
    const dialog = within(screen.getByRole('alertdialog', { name: 'Position of Attic radio' }));
    expect(dialog.getByText('The room is 6 m wide and 4 m deep.')).toBeInTheDocument();
    const left = dialog.getByRole('textbox', { name: 'From the left, in metres' });
    const front = dialog.getByRole('textbox', { name: 'From the front, in metres' });
    expect(left).toHaveValue('');
    await user.type(front, '5');
    await user.type(left, '1,255');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(dialog.getByText('Use a value from 0 m to 4 m.')).toBeInTheDocument();
    await user.clear(left);
    await user.type(left, 'far');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(dialog.getByText('Enter a number of metres, for example 4.5.')).toBeInTheDocument();
    expect(sent).toHaveLength(0);
    await user.clear(left);
    await user.type(left, '1,255');
    await user.clear(front);
    await user.type(front, '0');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(positions().get(radio)).toEqual({ x: 126, y: 0 }), WAIT);
    await user.click(await screen.findByRole('button', { name: 'Clear position' }, WAIT));
    await says('Attic radio has no place any more. It stays in Attic.');
    await user.click(undo());
    await waitFor(() => expect(positions().get(radio)).toEqual({ x: 126, y: 0 }), WAIT);
  });

  // Verifies: FR-ROOM-010 (a manager who is no administrator sizes the room here, behind the drop before it; one Undo order)
  it('sets the size with numbers in its turn, and takes size and speakers back', async () => {
    const { drag, user } = await place();
    server.use(http.put('*/api/v1/rooms/:roomId/plan/positions/:speakerId', () => new Promise<undefined>((resolve) => setTimeout(resolve, 1500)), { once: true }));
    drag(lamp, 1, 0);
    await typeWidth(user, '3.5');
    // The speaker on its way stands outside the new size, so it is named before.
    await user.click(await screen.findByRole('button', { name: 'Change size' }, WAIT));
    await says('Attic has its new size.');
    expect(store.getRoomPlan(attic)!.width).toBe(350);
    expect(positions().has(lamp)).toBe(false);
    // The page is hidden from the reader until the dialog has gone.
    await user.click(await screen.findByRole('button', { name: 'Undo' }, WAIT));
    await says('Attic is back where it was.');
    expect(store.getRoomPlan(attic)!.width).toBe(600);
    expect(positions().get(lamp)).toEqual({ x: 400, y: 200 });
    await user.click(undo());
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 300, y: 200 }), WAIT);
    expect(sent.map(({ path }) => path.split('/').at(-1))).toEqual([lamp, 'plan', 'plan', lamp, lamp]);
  });

  // Verifies: FR-ROOM-010, FR-APP-006 (a size someone else gave the room since is not overwritten by Undo)
  it('leaves a size someone else set', async () => {
    const { user } = await place();
    await typeWidth(user, '8');
    await says('Attic has its new size.');
    controls.putRoomPlanExternally(attic, { width: 700, height: 400 });
    await user.click(undo());
    expect(await screen.findByText('Someone else changed Attic meanwhile. It stays as it is.', undefined, WAIT)).toBeInTheDocument();
    expect(store.getRoomPlan(attic)!.width).toBe(700);
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-ROOM-010, FR-APP-006 (an undo of a size that put no speaker back can be tried again, and blames nobody)
  it('puts a cleared speaker back when undo is tried again', async () => {
    const { user } = await place();
    await typeWidth(user, '2');
    await user.click(await screen.findByRole('button', { name: 'Change size' }, WAIT));
    await says('Attic has its new size.');
    server.use(http.put('*/api/v1/rooms/:roomId/plan/positions/:speakerId', () => createErrorResponse('internal_error'), { once: true }));
    await user.click(undo());
    await findFailure('Attic could not be resized.');
    await waitFor(() => expect(undo()).not.toHaveAttribute('aria-disabled', 'true'), WAIT);
    await user.click(undo());
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 300, y: 200 }), WAIT);
    expect(store.getRoomPlan(attic)!.width).toBe(600);
    expect(screen.queryByText(/Someone else/)).not.toBeInTheDocument();
  });

  // Verifies: FR-ROOM-010, FR-APP-006 (a plan that cannot be read is not written over: nothing moves, no size is offered)
  it('moves nothing in a room whose size cannot be read', async () => {
    server.use(http.get(`*/api/v1/rooms/${attic}/plan`, () => createErrorResponse('internal_error')));
    const { user, container } = await open();
    await user.click(await screen.findByRole('button', { name: 'Room size' }, WAIT).catch(() => button('Move speakers')));
    expect(await screen.findByText('The size of Attic cannot be read. Nothing is moved in it for now.', undefined, WAIT)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Exact size' })).toBeNull();
    expect(container.querySelector('[data-speaker-grip]')).toBeNull();
  });

  // Verifies: FR-SPKR-009, D-289 (who may: Use alone offers nothing, a manager without movable speakers only the size)
  it.each([
    { room: kitchenRoom, name: 'Kitchen', offers: [] },
    { room: studyRoom, name: 'Study', offers: ['Room size'] },
    { room: patioRoom, name: 'Patio', offers: ['Move speakers'] },
  ] as const)('offers in $name what the user may do there', async ({ room, offers }) => {
    await open(room as typeof attic);
    await waitFor(() => expect(screen.queryAllByRole('button', { name: /^(Room size|Move speakers)$/ }).map((each) => each.getAttribute('aria-label'))).toEqual(offers), WAIT);
  });

  // Verifies: FR-SPKR-009, FR-APP-006 (only speakers the user manages move; losing the right ends the hold and the mode)
  it('gives up what a lost right no longer allows', async () => {
    controls.replaceDirectGrants(annaUser, 'speakers', [{ itemId: lamp, manage: true }]);
    const { down, move, up, container } = await place();
    await isLive();
    expect(container.querySelectorAll('[data-speaker-grip]')).toHaveLength(1);
    expect(inRoom('Attic').queryByRole('button', { name: 'Attic radio' })).toBeNull();
    const start = drawnSpeaker(lamp);
    down(lamp);
    move(start.x + 1, start.z);
    controls.replaceDirectGrants(annaUser, 'speakers', []);
    expect(await screen.findByRole('heading', { level: 2, name: 'Attic' }, WAIT)).toBeInTheDocument();
    up(start.x + 1, start.z);
    expect(screen.queryByRole('button', { name: 'Done' })).toBeNull();
    expect(sent).toHaveLength(0);
  });

  // Verifies: FR-SPKR-009 (someone else moves or takes away the speaker in hand: said, and nothing is written for a speaker that left)
  it('keeps the hand while others change the room', async () => {
    const { down, move, up } = await place();
    await isLive();
    const start = drawnSpeaker(lamp);
    down(lamp);
    move(start.x + 1, start.z);
    controls.setSpeakerPositionExternally(lamp, { x: 100, y: 100 });
    nameChanged();
    expect(await screen.findByText('Someone else moved Attic lamp. Saving puts it where you chose.', undefined, WAIT)).toBeInTheDocument();
    act(() => controls.mutateAndEmit(() => (store.findSpeaker(lamp)!.roomId = patioRoom), { type: 'resource_changed', resourceType: 'room', resourceId: attic }));
    expect(await screen.findByText('Attic lamp is not in Attic any more.', undefined, WAIT)).toBeInTheDocument();
    up(start.x + 1, start.z);
    expect(sent).toHaveLength(0);
  });
});

/** Holds the next request of one kind until it is let go; the mock then answers it. */
function holdNext(path = `/rooms/${attic}/plan/positions/:speakerId`) {
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  server.use(http.put(`*/api/v1${path}`, async () => void (await held), { once: true }));
  return release;
}

/** Time for a request that must not come. */
const settle = () => act(() => new Promise((resolve) => window.setTimeout(resolve, 100)));
const bodies = () => sent.map(({ method, body }) => body ?? method);
const chipOf = (name: string) => inRoom('Attic').getByRole('button', { name });

/** Runs `then` at the first DOM change for which `found` holds: after React's commit, before its passive effects. */
function atFirstSight(found: () => boolean, then: () => void) {
  const observer = new MutationObserver(() => {
    if (!found()) return;
    observer.disconnect();
    then();
  });
  observer.observe(document.body, { childList: true, subtree: true, characterData: true, attributes: true });
}

describe('Moves of speakers that are disturbed', { timeout: 30_000 }, () => {
  // Verifies: FR-SPKR-009 (a press with a few pixels of jitter only chooses the speaker)
  it('only chooses a speaker that a finger shakes on', async () => {
    const { down, move, up } = await place();
    const { x, z } = drawnSpeaker(lamp);
    down(lamp);
    move(x + 0.03, z + 0.02);
    up(x + 0.03, z + 0.02);
    expect(chipOf('Attic lamp')).toHaveAttribute('aria-pressed', 'true');
    expect(picture.speaker).toBeNull();
    await settle();
    expect(sent).toHaveLength(0);
  });

  // Verifies: FR-SPKR-009 (a drag that Escape or the browser takes back places nothing, also while the finger stays down)
  it.each([
    { how: 'Escape', end: () => fireEvent.keyDown(window, { key: 'Escape' }) },
    { how: 'the browser', end: (box: HTMLElement) => fireEvent.pointerCancel(box, { pointerId: 1 }) },
  ])('writes nothing of a drag taken back by $how', async ({ end }) => {
    const { down, move, up, box, drag } = await place();
    const start = drawnSpeaker(lamp);
    down(lamp);
    move(start.x + 1, start.z);
    end(box());
    expect(picture.speaker).toBeNull();
    move(start.x - 1, start.z);
    up(start.x - 1, start.z);
    await settle();
    expect(sent).toHaveLength(0);
    // The mode goes on, and the next drag is a new one.
    drag(lamp, 1, 0);
    await waitFor(() => expect(bodies()).toEqual([{ x: 400, y: 200 }]), WAIT);
  });

  // Verifies: FR-SPKR-009 (a press whose end the browser never told does not block the next touch)
  it('lets a new first finger end a drag that was never reported up', async () => {
    const { down, move, up } = await place();
    const start = drawnSpeaker(lamp);
    down(lamp);
    move(start.x + 1, start.z);
    // A second finger is not a first one.
    down(radio, 2);
    expect(picture.speaker).toMatchObject({ id: lamp });
    const other = drawnSpeaker(radio);
    down(radio);
    expect(picture.speaker).toBeNull();
    move(other.x, other.z - 1);
    up(other.x, other.z - 1);
    await waitFor(() => expect(positions().has(radio)).toBe(true), WAIT);
    expect(positions().get(lamp)).toEqual({ x: 300, y: 200 });
    expect(sent.map(({ path }) => path)).toEqual([`/rooms/${attic}/plan/positions/${radio}`]);
  });

  // Verifies: FR-ROOM-010, FR-APP-006 (a plan deleted during a drag ends it, and nothing is written)
  it('ends a drag with its plan', async () => {
    const { down, move, box } = await place();
    await isLive();
    const start = drawnSpeaker(lamp);
    down(lamp);
    move(start.x + 1, start.z);
    // The pointer is let go as soon as the page says so, outside `act`, which would run React's effects first.
    atFirstSight(
      () => screen.queryByText('Attic lamp stays where it was. Nothing was changed.') !== null,
      () => void box().dispatchEvent(createEvent.pointerUp(box(), { pointerId: 1 })),
    );
    store.deleteRoomPlanAndEmit(attic);
    expect(await screen.findByText('Attic lamp stays where it was. Nothing was changed.', undefined, WAIT)).toBeInTheDocument();
    await settle();
    expect(sent).toHaveLength(0);
  });

  // Verifies: FR-SPKR-009, FR-APP-006 (the choice goes with the right to a speaker, and does not come back by itself)
  it('lets go of a chosen speaker whose right is lost while others stay', async () => {
    const { user, container } = await place();
    await isLive();
    await user.click(chipOf('Attic lamp'));
    expect(chipOf('Attic lamp')).toHaveAttribute('aria-pressed', 'true');
    controls.replaceDirectGrants(annaUser, 'speakers', [{ itemId: radio, manage: true }]);
    await waitFor(() => expect(container.querySelectorAll('[data-speaker-grip]')).toHaveLength(1), WAIT);
    controls.replaceDirectGrants(annaUser, 'speakers', [{ itemId: radio, manage: true }, { itemId: lamp, manage: true }]);
    await waitFor(() => expect(container.querySelectorAll('[data-speaker-grip]')).toHaveLength(2), WAIT);
    expect(chipOf('Attic lamp')).toHaveAttribute('aria-pressed', 'false');
  });

  // Verifies: FR-APP-006, FR-SPKR-009 (someone else moves the speaker or resizes the room while keys hold it: kept, then inside)
  it('keeps what keys moved when others move the speaker or resize the room', async () => {
    const { user } = await place();
    await isLive();
    chipOf('Attic lamp').focus();
    await user.keyboard('{Enter}{Shift>}{ArrowRight}{/Shift}');
    controls.setSpeakerPositionExternally(lamp, { x: 100, y: 100 });
    nameChanged();
    expect(await screen.findByText('Someone else moved Attic lamp. Saving puts it where you chose.', undefined, WAIT)).toBeInTheDocument();
    expect(screen.getByText('Attic lamp: 3.5 m from the left, 2 m from the front.', { selector: 'div > p' })).toBeInTheDocument();
    // A wider room keeps the numbers, so that what is shown is what is saved.
    controls.putRoomPlanExternally(attic, { width: 800, height: 400 });
    await waitFor(() => expect(model().levels.flatMap(({ rooms }) => rooms).find(({ id }) => id === attic)!.width).toBe(8), WAIT);
    expect(screen.getByText('Attic lamp: 3.5 m from the left, 2 m from the front.', { selector: 'div > p' })).toBeInTheDocument();
    controls.putRoomPlanExternally(attic, { width: 250, height: 400 });
    await says('Attic lamp: 2.5 m from the left, 2 m from the front. At the wall.');
    expect(sent).toHaveLength(0);
    await user.keyboard('{Enter}');
    await waitFor(() => expect(bodies()).toEqual([{ x: 250, y: 200 }]), WAIT);
  });

  // Verifies: FR-SPKR-009 (only another window that takes the focus: the steps of the keys stay unsaved)
  it('keeps the steps of the keys while another window has the focus', async () => {
    const { user } = await place();
    chipOf('Attic lamp').focus();
    await user.keyboard('{Enter}{ArrowRight}');
    const hasFocus = vi.spyOn(document, 'hasFocus').mockReturnValue(false);
    fireEvent.blur(chipOf('Attic lamp'));
    await settle();
    expect(sent).toHaveLength(0);
    hasFocus.mockRestore();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(bodies()).toEqual([{ x: 310, y: 200 }]), WAIT);
  });

  // Verifies: NFR-APP-002, FR-APP-006 (a refused placing by keys leaves the focus on the speaker, which can be tried again)
  it('leaves the focus on a speaker whose first place is refused', async () => {
    const { user } = await place();
    store.setFault(`/rooms/${attic}/plan/positions/${radio}`, { kind: 'network', once: true });
    chipOf('Attic radio').focus();
    await user.keyboard('{Enter}{ArrowUp}{Enter}');
    await findFailure('Attic radio: ');
    expect(chipOf('Attic radio')).toHaveFocus();
    expect(screen.getByText('Attic radio has no place yet.')).toBeInTheDocument();
    await user.keyboard('{ArrowUp}{Enter}');
    await waitFor(() => expect(positions().has(radio)).toBe(true), WAIT);
    expect(chipOf('Attic radio')).toHaveFocus();
  });

  // Verifies: FR-SPKR-009 (D-206: a position is refused for a speaker another device moved out of the room)
  it('says why a speaker that left the room meanwhile is not saved', async () => {
    const { drag } = await place();
    // No event has reached this page yet.
    store.findSpeaker(lamp)!.roomId = patioRoom;
    store.dropPositionOf(lamp);
    drag(lamp, 1, 0);
    expect(await findFailure('This speaker is no longer in this room, so its place on the plan was not changed.')).toBeInTheDocument();
    await waitFor(() => expect(inRoom('Attic').queryByRole('button', { name: 'Attic lamp' })).toBeNull(), WAIT);
  });

  // Verifies: FR-ROOM-010 (a clear on a plan deleted meanwhile says so, not that the speaker is missing)
  it('says that the plan was deleted when a position is cleared on it', async () => {
    const { user } = await place();
    server.use(
      http.delete(`*/api/v1/rooms/${attic}/plan/positions/${lamp}`, () => createErrorResponse('not_found')),
      http.get(`*/api/v1/rooms/${attic}/plan`, () => createErrorResponse('not_found')),
    );
    await user.click(chipOf('Attic lamp'));
    await user.click(button('Clear position'));
    expect(await findFailure('The plan of Attic was deleted.')).toBeInTheDocument();
    expect(screen.queryByText(/does not exist/)).not.toBeInTheDocument();
  });

  // Verifies: FR-SPKR-009 (the plan was resized before the point arrived)
  it('says why a point outside a room resized meanwhile goes back', async () => {
    const { drag } = await place();
    const release = holdNext();
    drag(lamp, 2, 0);
    controls.putRoomPlanExternally(attic, { width: 400, height: 400 });
    release();
    expect(await findFailure('That point is outside the plan, which is now 4 m wide and 4 m deep.')).toBeInTheDocument();
    expect(positions().get(lamp)).toEqual({ x: 300, y: 200 });
  });

  // Verifies: FR-SPKR-009 (a position of a speaker that is not a member is not drawn in the room)
  it('draws no position of a speaker that is not a member', async () => {
    const { kitchenSpeaker } = MOCK_IDS;
    server.use(http.get(`*/api/v1/rooms/${attic}/plan`, () => HttpResponse.json({ roomId: attic, width: 600, height: 400, positions: [{ speakerId: lamp, x: 300, y: 200 }, { speakerId: kitchenSpeaker, x: 10, y: 10 }] })));
    const { container } = await place();
    expect(drawnSpeaker(kitchenSpeaker).roomId).toBe(kitchenRoom);
    expect(model().levels.flatMap(({ speakers }) => speakers).filter(({ roomId }) => roomId === attic).map(({ id }) => id).sort()).toEqual([lamp, radio].sort());
    expect(container.querySelectorAll('[data-speaker-grip]')).toHaveLength(2);
  });

  // Verifies: FR-SPKR-009 (a move made while a save is slow is kept and sent after it)
  it('sends a second move after a slow first one', async () => {
    const { drag } = await place();
    const release = holdNext();
    drag(lamp, 1, 0);
    drag(lamp, 1, 0);
    await settle();
    expect(bodies()).toEqual([{ x: 400, y: 200 }]);
    release();
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 500, y: 200 }), WAIT);
    expect(bodies()).toEqual([{ x: 400, y: 200 }, { x: 500, y: 200 }]);
  });

  // Verifies: FR-SPKR-009, FR-APP-006 (a failed Undo can be tried again)
  it('offers a failed undo of a position again', async () => {
    const { drag, user } = await place();
    drag(lamp, 1, 0);
    await says('Attic lamp is in its place.');
    store.setFault(`/rooms/${attic}/plan/positions/${lamp}`, { kind: 'network', once: true });
    await user.click(undo());
    await findFailure('Attic lamp: ');
    await waitFor(() => expect(undo()).not.toHaveAttribute('aria-disabled'), WAIT);
    expect(undo()).toHaveFocus();
    await user.click(undo());
    await says('Attic lamp is back where it was.');
    expect(positions().get(lamp)).toEqual({ x: 300, y: 200 });
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-SPKR-009 (Undo takes back the change that is on its way)
  it('takes back a move whose save still runs', async () => {
    const { drag, user } = await place();
    drag(lamp, -1, 0);
    await says('Attic lamp is in its place.');
    const release = holdNext();
    drag(lamp, 2, 0);
    await user.click(undo());
    await settle();
    expect(sent).toHaveLength(2);
    release();
    await says('Attic lamp is back where it was.');
    expect(bodies().slice(1)).toEqual([{ x: 400, y: 200 }, { x: 200, y: 200 }]);
    expect(undo()).not.toHaveAttribute('aria-disabled');
  });

  // Verifies: FR-SPKR-009, FR-APP-006 (a save whose answer is lost may have reached the server: its undo is sent)
  it('sends the undo of a save whose answer is lost', async () => {
    const { drag, user } = await place();
    let lose!: () => void;
    const held = new Promise<void>((resolve) => (lose = resolve));
    server.use(http.put(`*/api/v1/rooms/${attic}/plan/positions/${lamp}`, async () => {
      store.getRoomPlan(attic)!.positions.set(lamp, { x: 400, y: 200 });
      await held;
      return HttpResponse.error();
    }, { once: true }));
    drag(lamp, 1, 0);
    await user.click(undo());
    lose();
    await says('Attic lamp is back where it was.');
    expect(positions().get(lamp)).toEqual({ x: 300, y: 200 });
    expect(bodies().at(-1)).toEqual({ x: 300, y: 200 });
  });

  // Verifies: FR-SPKR-009 (the second of two quick Undos is not sent after the first one failed; both stay)
  it('holds back a second quick undo after a failed one', async () => {
    const { drag, user } = await place();
    drag(lamp, 1, 0);
    drag(lamp, 1, 0);
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 500, y: 200 }), WAIT);
    let fail!: () => void;
    const held = new Promise<void>((resolve) => (fail = resolve));
    server.use(http.put(`*/api/v1/rooms/${attic}/plan/positions/${lamp}`, async () => {
      await held;
      return createErrorResponse('internal_error');
    }, { once: true }));
    await user.click(undo());
    await user.click(undo());
    fail();
    await findFailure('Attic lamp: ');
    await settle();
    expect(sent).toHaveLength(3);
    await user.click(undo());
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 400, y: 200 }), WAIT);
    await user.click(undo());
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 300, y: 200 }), WAIT);
  });

  // Verifies: FR-SPKR-009 (Undo belongs to one visit of the mode: an earlier step, and a failed undo of it, are gone)
  it('forgets the steps of an earlier visit, also an undo that fails late', async () => {
    const { drag, user } = await place();
    drag(lamp, 1, 0);
    drag(lamp, 1, 0);
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 500, y: 200 }), WAIT);
    let fail!: () => void;
    const held = new Promise<void>((resolve) => (fail = resolve));
    server.use(http.put(`*/api/v1/rooms/${attic}/plan/positions/${lamp}`, async () => {
      await held;
      return createErrorResponse('internal_error');
    }, { once: true }));
    await user.click(undo());
    await user.click(button('Done'));
    await user.click(await screen.findByRole('button', { name: 'Move speakers' }, WAIT));
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
    fail();
    await findFailure('Attic lamp: ');
    await settle();
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-SPKR-009 (the arrows go where they point on the screen, also when the house is turned)
  it('moves by keys along the screen of a turned house', async () => {
    const { user } = await place();
    picture.yaw = Math.PI / 2;
    chipOf('Attic lamp').focus();
    await user.keyboard('{Enter}{ArrowRight}{Enter}');
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 300, y: 210 }), WAIT);
  });

  // Verifies: FR-SPKR-009 (a finger that takes a speaker moved by keys starts from where the keys left it)
  it('undoes a drag back to where the keys had put the speaker', async () => {
    const { drag, user } = await place();
    chipOf('Attic lamp').focus();
    await user.keyboard('{Enter}{ArrowRight}');
    drag(lamp, 1, 0);
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 410, y: 200 }), WAIT);
    // What the keys moved is this user's own change.
    expect(screen.queryByText(/Someone else moved/)).toBeNull();
    await user.click(undo());
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 310, y: 200 }), WAIT);
  });

  // Verifies: FR-SPKR-009 (an exact position ends a move by keys that another window kept open)
  it('lets an exact position replace what the keys still hold', async () => {
    const { user } = await place();
    chipOf('Attic lamp').focus();
    await user.keyboard('{Enter}{ArrowRight}');
    const away = vi.spyOn(document, 'hasFocus').mockReturnValue(false);
    await user.click(button('Exact position'));
    const dialog = within(screen.getByRole('alertdialog', { name: 'Position of Attic lamp' }));
    const left = dialog.getByRole('textbox', { name: 'From the left, in metres' });
    await user.clear(left);
    await user.type(left, '1');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    away.mockRestore();
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 100, y: 200 }), WAIT);
    chipOf('Attic lamp').focus();
    await user.tab();
    await settle();
    expect(bodies()).toEqual([{ x: 100, y: 200 }]);
  });

  // Verifies: FR-SPKR-009 (along a wall the distance that no finger or key changed stays, also inside the 30 cm margin)
  it.each([
    { by: 'keys', to: { x: 10, y: 210 } },
    { by: 'finger', to: { x: 10, y: 300 } },
  ])('keeps the distance to a near wall when $by move along it', async ({ by, to }) => {
    store.getRoomPlan(attic)!.positions.set(lamp, { x: 10, y: 200 });
    const { user, drag } = await place();
    if (by === 'finger') drag(lamp, 0, -1);
    else {
      chipOf('Attic lamp').focus();
      await user.keyboard('{Enter}{ArrowUp}{Enter}');
    }
    await waitFor(() => expect(positions().get(lamp)).toEqual(to), WAIT);
  });

  // Verifies: FR-ROOM-010, FR-SPKR-009 (a plan someone makes while a finger has a speaker does not take it out of the hand)
  it('keeps a speaker in hand while someone gives its room a size', async () => {
    const { down, move, up } = await place(attic, 'room-plan-none');
    await isLive();
    const start = drawnSpeaker(lamp);
    down(lamp);
    move(start.x, start.z - 1);
    act(() => void store.putRoomPlanAndEmit(attic, 500, 400));
    act(() => controls.mutateAndEmit(() => undefined, { type: 'resource_changed', resourceType: 'room', resourceId: attic }));
    await settle();
    expect(screen.queryByText('Attic lamp stays where it was. Nothing was changed.', { selector: ':not([role="status"])' })).toBeNull();
    up(start.x, start.z - 1);
    await waitFor(() => expect(positions().has(lamp)).toBe(true), WAIT);
  });

  // Verifies: FR-APP-005, FR-SPKR-009 (what waits for a running request belongs to the user who asked for it)
  it.each([
    { what: 'another move', ask: async (_: ReturnType<typeof userEvent.setup>, drag: () => void) => drag() },
    { what: 'an undo', ask: (user: ReturnType<typeof userEvent.setup>) => user.click(undo()) },
    {
      what: 'a size by numbers',
      ask: async (user: ReturnType<typeof userEvent.setup>) => typeWidth(user, '8'),
    },
    {
      what: 'deleting the plan',
      ask: async (user: ReturnType<typeof userEvent.setup>) => {
        await user.click(button('Exact size'));
        await user.click(await screen.findByRole('button', { name: 'Delete plan' }));
        await user.click(within(await screen.findByRole('alertdialog', { name: 'Delete the plan of Attic?' })).getByRole('button', { name: 'Delete plan' }));
      },
    },
  ])('does not send $what that waits after a sign-out', async ({ ask }) => {
    let signOut!: () => Promise<unknown>;
    function Leaver() {
      ({ signOut } = useSession());
      return <HousePage />;
    }
    const user = userEvent.setup();
    const view = renderPage(`/house?room=${attic}`, { '/house': <Leaver /> }, { shellLiveViews: true });
    await user.click(await screen.findByRole('button', { name: 'Move speakers' }, WAIT));
    await waitFor(() => expect(view.container.querySelector('[data-speaker-grip]')).not.toBeNull(), WAIT);
    const { drag } = fingersOn(view.container);
    const release = holdNext();
    drag(lamp, 1, 0);
    await ask(user, () => drag(lamp, 1, 0));
    await act(async () => {
      void signOut();
      await Promise.resolve();
    });
    release();
    await settle();
    await settle();
    expect(sent.map(({ method, path }) => `${method} ${path.split('/').at(-1)}`)).toEqual([`PUT ${lamp}`]);
  });
});

describe('The plan of a room while its speakers are moved', { timeout: 30_000 }, () => {
  const openSize = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.click(button('Exact size'));
    const dialog = within(screen.getByRole('alertdialog', { name: 'Change size of the plan' }));
    return { dialog, width: dialog.getByRole('textbox', { name: 'Width in metres' }), depth: dialog.getByRole('textbox', { name: 'Depth in metres' }) };
  };

  // Verifies: FR-ROOM-010 (A plan is removed by its manager; it asks first and cannot be taken back)
  it('deletes the plan after asking, behind what is still sent, and offers no undo of it', async () => {
    const { user, drag } = await place();
    const release = holdNext();
    drag(lamp, 1, 0);
    const ask = async () => {
      await user.click((await openSize(user)).dialog.getByRole('button', { name: 'Delete plan' }));
      return within(await screen.findByRole('alertdialog', { name: 'Delete the plan of Attic?' }));
    };
    const first = await ask();
    expect(screen.getByRole('alertdialog')).toHaveTextContent('The plan and the position of 1 speaker are removed. The speaker stays in Attic. This cannot be undone.');
    await user.click(first.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(button('Exact size')).toHaveFocus(), WAIT);
    await user.click((await ask()).getByRole('button', { name: 'Delete plan' }));
    await settle();
    expect(sent.map(({ method }) => method)).toEqual(['PUT']);
    release();
    expect(await screen.findByText('Plan of Attic deleted.', undefined, WAIT)).toBeInTheDocument();
    expect(sent.map(({ method }) => method)).toEqual(['PUT', 'DELETE']);
    expect(store.getRoomPlan(attic)).toBeUndefined();
    // The usual size, and the speakers in the tidy row.
    await waitFor(() => expect(model().levels.flatMap(({ rooms }) => rooms).find(({ id }) => id === attic)!.width).toBe(4.2), WAIT);
    expect(drawnSpeaker(lamp).z).toBeCloseTo(drawnSpeaker(radio).z, 5);
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
    await waitFor(() => expect(button('Exact size')).toHaveFocus(), WAIT);
    // A new size makes a new plan.
    await user.click(button('Exact size'));
    expect(screen.getByRole('alertdialog', { name: 'Create plan for Attic' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete plan' })).toBeNull();
  });

  // Verifies: FR-APP-006 (Failed save)
  it('keeps the size dialog and its values on client and server validation errors', async () => {
    const { user } = await place();
    const { dialog, width, depth } = await openSize(user);
    expect(width).toHaveValue('6');
    expect(depth).toHaveValue('4');
    await user.clear(width);
    await user.type(width, '120');
    await user.clear(depth);
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(dialog.getByText('Use a size from 0.01 m to 100 m.')).toBeInTheDocument();
    expect(dialog.getByText('Enter the depth.')).toBeInTheDocument();
    await waitFor(() => expect(width).toHaveFocus(), WAIT);
    await user.clear(width);
    await user.type(width, 'wide');
    await user.type(depth, '5');
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(dialog.getByText('Enter a number of metres, for example 4.5.')).toBeInTheDocument();
    expect(sent).toHaveLength(0);
    // The server's 400 names /height: it is shown at Depth.
    await user.clear(width);
    await user.type(width, '7');
    store.setFault(`/rooms/${attic}/plan`, { kind: 'error', code: 'validation_failed', details: { fields: [{ field: '/height', problem: 'out_of_range' }] }, once: true });
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    await dialog.findByText('Use a size from 0.01 m to 100 m.');
    await waitFor(() => expect(depth).toHaveFocus(), WAIT);
    expect(width).toHaveValue('7');
    expect(depth).toHaveValue('5');
    expect(store.getRoomPlan(attic)!.width).toBe(600);
  });

  // Verifies: FR-APP-007 (Cancel)
  it('names the speakers whose positions a shrink clears, and Cancel keeps the values', async () => {
    const { user } = await place();
    await typeWidth(user, '2');
    const confirm = within(await screen.findByRole('alertdialog', { name: 'Make the plan smaller?' }));
    expect(confirm.getByText('1 speaker is outside the new size: Attic lamp. Its position will be cleared. It stays in Attic.')).toBeInTheDocument();
    await waitFor(() => expect(confirm.getByRole('button', { name: 'Cancel' })).toHaveFocus(), WAIT);
    await user.click(confirm.getByRole('button', { name: 'Cancel' }));
    const back = within(await screen.findByRole('alertdialog', { name: 'Change size of the plan' }));
    expect(back.getByRole('textbox', { name: 'Width in metres' })).toHaveValue('2');
    expect(sent).toHaveLength(0);
  });

  // Verifies: FR-ROOM-010, FR-APP-006 (a speaker the user may not place stays without, is named, and older steps stay)
  it('takes a size back around a speaker that may not be placed', async () => {
    controls.replaceDirectGrants(annaUser, 'speakers', [{ itemId: lamp, manage: true }]);
    store.getRoomPlan(attic)!.positions.set(radio, { x: 550, y: 100 });
    store.getRoomPlan(attic)!.positions.set(lamp, { x: 500, y: 200 });
    const { user, drag } = await place();
    drag(lamp, -0.5, 0);
    await says('Attic lamp is in its place.');
    await typeWidth(user, '3');
    await user.click(await screen.findByRole('button', { name: 'Change size' }, WAIT));
    await says('Attic has its new size.');
    await user.click(undo());
    await says('Attic is back where it was.');
    expect(await screen.findByText('Attic has its size back, but Attic radio could not be put back: you may not move it.', undefined, WAIT)).toBeInTheDocument();
    expect(positions().get(lamp)).toEqual({ x: 450, y: 200 });
    expect(positions().has(radio)).toBe(false);
    await user.click(undo());
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 500, y: 200 }), WAIT);
  });

  // Verifies: FR-ROOM-010, FR-SPKR-009 (Undo of a size does not write over a place someone else gave a speaker since)
  it('leaves a speaker that was placed again after a size cleared it', async () => {
    const { user } = await place();
    await typeWidth(user, '2');
    await user.click(await screen.findByRole('button', { name: 'Change size' }, WAIT));
    await says('Attic has its new size.');
    controls.setSpeakerPositionExternally(lamp, { x: 100, y: 100 });
    await user.click(undo());
    await says('Attic is back where it was.');
    expect(positions().get(lamp)).toEqual({ x: 100, y: 100 });
  });

  // Verifies: FR-PERM-004 (Hidden item looks absent)
  it('treats a write answered 404 as a missing room only when reading the room says so too', async () => {
    const { user } = await place();
    store.setFault(`/rooms/${attic}/plan`, { kind: 'error', code: 'not_found', once: true });
    await typeWidth(user, '7');
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument(), WAIT);
    expect(screen.queryByText('That item does not exist or you cannot see it.')).not.toBeInTheDocument();
    const { dialog, width } = await openSize(user);
    await user.clear(width);
    await user.type(width, '7');
    store.setFault(`/rooms/${attic}`, { kind: 'error', code: 'not_found' });
    store.setFault(`/rooms/${attic}/plan`, { kind: 'error', code: 'not_found' });
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('That item does not exist or you cannot see it.', undefined, WAIT)).toBeInTheDocument();
    expect(within(screen.getByRole('alertdialog')).queryByRole('button', { name: 'Save' })).toBeNull();
  });

  // Verifies: FR-APP-003 (Rights change while the page is open)
  it('says why a size is refused when the right to the room is gone', async () => {
    const { user } = await place();
    await isLive();
    const { dialog, width } = await openSize(user);
    await user.clear(width);
    await user.type(width, '7');
    store.permissions.replaceDirectGrants(annaUser, 'rooms', [{ itemId: attic, manage: false }]);
    await user.click(dialog.getByRole('button', { name: 'Save' }));
    expect(await findFailure('You do not have permission to do that.')).toBeInTheDocument();
    act(() => controls.mutateAndEmit(() => undefined, { type: 'resource_changed', resourceType: 'rights' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Done' })).toBeNull(), WAIT);
    expect(store.getRoomPlan(attic)!.width).toBe(600);
  });
});

describe('Speakers moved while the house is edited', { timeout: 30_000 }, () => {
  async function edit() {
    const user = userEvent.setup();
    const view = renderPage('/house', { '/house': <HousePage /> }, { shellLiveViews: true });
    await user.click(await screen.findByRole('button', { name: 'Edit house' }, WAIT));
    await waitFor(() => expect(picture.model).not.toBeNull(), WAIT);
    const choose = async (name: string) => {
      await user.click(within(screen.getByRole('list', { name: 'Rooms on this floor' })).getByRole('button', { name }));
      await waitFor(() => expect(view.container.querySelector('[data-speaker-grip]')).not.toBeNull(), WAIT);
    };
    return { user, choose, ...view, ...fingersOn(view.container) };
  }

  // Verifies: FR-ROOM-012, FR-SPKR-009, D-289 (the speaker of the chosen room moves, and one Undo goes back over walls and speakers)
  it('drags a speaker of the chosen room and takes wall and speaker back in turn', async () => {
    store.reset('rooms-admin');
    const { choose, drag, box, move, up, user, container } = await edit();
    expect(container.querySelector('[data-speaker-grip]')).toBeNull();
    await choose('Attic');
    drag(lamp, 0.5, 0);
    await waitFor(() => expect(sent.some(({ path }) => path.endsWith(`/positions/${lamp}`))).toBe(true), WAIT);
    const placed = store.getRoomPlan(attic)!.positions.get(lamp)!;
    // The right wall, taken out by a metre.
    fireEvent.pointerDown(container.querySelector('[data-handle="4"]')!, { pointerId: 1, button: 0, clientX: 0, clientY: 0 });
    move(1, 0);
    up(1, 0);
    await waitFor(() => expect(store.getRoomPlan(attic)!.width).toBe(520), WAIT);
    await user.click(undo());
    await waitFor(() => expect(store.getRoomPlan(attic)!.width).toBe(420), WAIT);
    await waitFor(() => expect(store.getRoomPlan(attic)!.positions.get(lamp)).toEqual(placed), WAIT);
    await user.click(undo());
    await waitFor(() => expect(store.getRoomPlan(attic)!.positions.has(lamp)).toBe(false), WAIT);
    expect(box()).toBeInTheDocument();
  });

  // Verifies: FR-ROOM-010, D-289 (the plan is deleted only while speakers are moved, not while the house is edited)
  it('offers no Delete plan in the size dialog of the edit mode', async () => {
    store.reset('rooms-admin');
    controls.putRoomPlanExternally(attic, { width: 600, height: 400 });
    const { choose, user } = await edit();
    await choose('Attic');
    await user.click(button('Exact size'));
    expect(screen.getByRole('alertdialog', { name: 'Change size of the plan' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete plan' })).toBeNull();
  });

  // Verifies: D-289 (a handle and a speaker under one finger: the nearer middle wins)
  it.each([
    { x: 108, takes: 'speaker' },
    { x: 128, takes: 'wall' },
  ])('takes the $takes where handle and speaker lie over each other', async ({ x, takes }) => {
    store.reset('rooms-admin');
    const { choose, container } = await edit();
    await choose('Attic');
    const grip = container.querySelector<HTMLElement>(`[data-speaker-grip="${lamp}"]`)!;
    const handle = container.querySelector<HTMLElement>('[data-handle="4"]')!;
    for (const [element, left] of [[grip, 78], [handle, 98]] as const) {
      element.removeAttribute('data-hidden');
      element.getBoundingClientRect = () => new DOMRect(left, 78, 44, 44);
    }
    const box = container.querySelector<HTMLElement>('[data-house-picture]')!;
    const event = (clientX: number) => ({ pointerId: 1, button: 0, isPrimary: true, clientX, clientY: 100 });
    fireEvent.pointerDown(handle, event(x));
    fireEvent.pointerMove(box, event(x + 60));
    await waitFor(() => expect(picture.speaker !== null).toBe(takes === 'speaker'), WAIT);
    expect(container.querySelector('[data-house-measure]') !== null).toBe(takes === 'wall');
  });

  // Verifies: FR-ROOM-012, FR-APP-018 (an administrator draws the first room of an empty house, and the picture steps back while drawing)
  it('draws the first room of an empty house', async () => {
    store.reset('rooms-admin-empty');
    const user = userEvent.setup();
    const view = renderPage('/house', { '/house': <HousePage /> }, { shellLiveViews: true });
    const empty = await screen.findByRole('heading', { name: 'No rooms yet.' }, WAIT);
    await user.click(within(empty.closest('main')!).getAllByRole('button', { name: 'Edit house' })[0]!);
    await waitFor(() => expect(picture.model).not.toBeNull(), WAIT);
    const newRoom = await screen.findByRole('button', { name: 'New room' }, WAIT);
    await user.click(newRoom);
    expect(newRoom).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByText('Drag on a free spot')).toBeInTheDocument();
    expect(picture.roomToDraw).toBe(true);
    const box = view.container.querySelector<HTMLElement>('[data-house-picture]')!;
    const event = (clientX: number, clientY: number) => ({ pointerId: 1, button: 0, isPrimary: true, clientX, clientY });
    fireEvent.pointerDown(box, event(0, 0));
    fireEvent.pointerMove(box, event(400, 300));
    fireEvent.pointerUp(box, event(400, 300));
    expect(screen.queryByText('Drag on a free spot')).toBeNull();
    const dialog = within(await screen.findByRole('alertdialog', { name: 'Create room' }, WAIT));
    await user.type(dialog.getByRole('textbox', { name: 'Name' }), 'Hall');
    await user.click(dialog.getByRole('button', { name: 'Create' }));
    await says('Hall is on the floor now.');
    expect(sent.map(({ method, path }) => `${method} ${path}`)).toEqual(['POST /rooms', 'PATCH /house/places']);
  });

  /** A house with the Attic sized and its lamp placed, edited with the Attic chosen. */
  async function attic420() {
    store.reset('rooms-admin');
    store.putRoomPlanAndEmit(attic, 420, 340);
    store.getRoomPlan(attic)!.positions.set(lamp, { x: 210, y: 170 });
    const view = await edit();
    await view.choose('Attic');
    /** Takes a wall (4: right, 3: left) sideways by some metres. */
    const pull = (handle: number, dx: number) => {
      fireEvent.pointerDown(view.container.querySelector(`[data-handle="${handle}"]`)!, { pointerId: 1, button: 0, clientX: 0, clientY: 0 });
      view.move(dx, 0);
      view.up(dx, 0);
    };
    return { ...view, pull };
  }

  /** Refuses the next write of one kind, after a moment in which more can be asked. */
  const refuseNext = (method: 'patch' | 'put', path: string) =>
    server.use(http[method](`*/api/v1${path}`, async () => {
      await new Promise((resolve) => window.setTimeout(resolve, 200));
      return createErrorResponse('internal_error');
    }, { once: true }));

  // Verifies: FR-SPKR-009, FR-ROOM-012 (a speaker change that waits is counted in the new plan also after the page was left)
  it('stores a waiting speaker in the new walls after the page is left', async () => {
    const { pull, drag, unmount } = await attic420();
    server.use(http.patch('*/api/v1/house/places', async () => void (await new Promise((resolve) => window.setTimeout(resolve, 300))), { once: true }));
    pull(3, -1);
    drag(lamp, 0.5, 0);
    unmount();
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 360, y: 170 }), WAIT);
  });

  // Verifies: FR-SPKR-009, FR-APP-006 (a speaker dropped behind a wall that is then refused stays where it was dropped)
  it('counts a waiting speaker in the walls that stayed when a size is refused', async () => {
    const { pull, drag, user } = await attic420();
    refuseNext('patch', '/house/places');
    pull(3, -1);
    drag(lamp, 0.5, 0);
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 260, y: 170 }), WAIT);
    await user.click(undo());
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: 210, y: 170 }), WAIT);
  });

  // Verifies: FR-SPKR-009, FR-APP-006 (a refused drop is not carried along by the drops and sizes behind it)
  it.each([
    { behind: 'another drop and a wall', isDroppedAgain: true, width: -2, stored: 220, back: 360 },
    { behind: 'a wall alone', isDroppedAgain: false, width: -2.2, stored: 200, back: 210 },
  ])('takes a refused drop out of $behind', async ({ isDroppedAgain, width, stored, back }) => {
    const { pull, drag, user } = await attic420();
    refuseNext('put', `/rooms/${attic}/plan/positions/:speakerId`);
    drag(lamp, 0.5, 0);
    if (isDroppedAgain) drag(lamp, 1, 0);
    pull(4, width);
    await waitFor(() => expect(store.getRoomPlan(attic)!.width).toBeLessThan(420), WAIT);
    await waitFor(() => expect(positions().get(lamp)!.x).toBe(stored), WAIT);
    await user.click(undo());
    await waitFor(() => expect(store.getRoomPlan(attic)!.width).toBe(420), WAIT);
    await waitFor(() => expect(positions().get(lamp)).toEqual({ x: back, y: 170 }), WAIT);
  });

  // Verifies: FR-SPKR-009, FR-ROOM-012 (Undo of a wall does not write over a place someone else gave the speaker since)
  it('leaves a speaker that someone moved since a wall pushed it', async () => {
    const { pull, user } = await attic420();
    pull(4, -2.2);
    await waitFor(() => expect(positions().get(lamp)!.x).toBe(200), WAIT);
    await says('Attic has its new size.');
    controls.setSpeakerPositionExternally(lamp, { x: 100, y: 100 });
    await user.click(undo());
    await waitFor(() => expect(store.getRoomPlan(attic)!.width).toBe(420), WAIT);
    await settle();
    expect(positions().get(lamp)).toEqual({ x: 100, y: 100 });
  });
});

describe('A room and its speakers in words', { timeout: 30_000 }, () => {
  const speakersOf = () => within(screen.getByRole('list', { name: 'Speakers' }));

  // Verifies: FR-ROOM-010, FR-SPKR-009, NFR-APP-002 (Use alone and no picture: the size and every position as text)
  it('tells the size and where each speaker stands without a picture', async () => {
    picture.isBroken = true;
    await open(kitchenRoom as typeof attic);
    expect(await screen.findByText('4.5 m wide and 3.5 m deep', undefined, WAIT)).toBeInTheDocument();
    expect(speakersOf().getByRole('button', { name: 'Kitchen' })).toHaveAccessibleDescription('2 m from the left, 1 m from the front');
  });

  // Verifies: FR-ROOM-010, FR-SPKR-009 (a speaker without a place says so; a size that cannot be read says nothing)
  it.each([
    { what: 'one speaker without a place', arrange: () => undefined, described: 'Not placed' },
    { what: 'a plan that cannot be read', arrange: () => server.use(http.get(`*/api/v1/rooms/${attic}/plan`, () => createErrorResponse('internal_error'))), described: '' },
  ])('says what it knows of $what', async ({ arrange, described }) => {
    arrange();
    await open();
    await screen.findByRole('button', { name: /^(Room size|Move speakers)$/ }, WAIT);
    await waitFor(() => expect(speakersOf().getByRole('button', { name: 'Attic radio' })).toHaveAccessibleDescription(described), WAIT);
    expect(screen.queryAllByText(/ m wide and /)).toHaveLength(described ? 1 : 0);
  });

  // Verifies: FR-ROOM-010 (a user with Use alone sees the room in its size)
  it('draws the room in its size for a user who may only use it', async () => {
    await open(kitchenRoom as typeof attic);
    await waitFor(() => expect(model().levels[0]!.rooms.find(({ id }) => id === kitchenRoom)).toMatchObject({ width: 4.5, depth: 3.5 }), WAIT);
    expect(screen.queryByRole('button', { name: /^(Room size|Move speakers)$/ })).toBeNull();
  });
});

describe('What others do while speakers are moved', { timeout: 30_000 }, () => {
  // Verifies: NFR-APP-002, FR-ROOM-010 (the button for the size stays, with the focus, while a new plan is on its way)
  it('keeps the focus on Exact size while someone gives the room a size', async () => {
    await place(attic, 'room-plan-none');
    await isLive();
    const exact = button('Exact size');
    exact.focus();
    server.use(http.get(`*/api/v1/rooms/${attic}/plan`, async () => {
      await delay(600);
    }));
    act(() => void store.putRoomPlanAndEmit(attic, 500, 400));
    act(() => controls.mutateAndEmit(() => undefined, { type: 'resource_changed', resourceType: 'room', resourceId: attic }));
    await act(() => new Promise<void>((resolve) => setTimeout(resolve, 1500)));
    expect(exact).toBeInTheDocument();
    expect(exact).toHaveFocus();
  });

  // Verifies: FR-SPKR-009 (a first place someone else gives a speaker does not take it out of the hand)
  it('goes on with a drag when someone else places the unplaced speaker', async () => {
    const { down, move, up } = await place();
    await isLive();
    const start = drawnSpeaker(radio);
    down(radio);
    move(start.x, start.z - 1);
    act(() => void store.setPositionAndEmit(radio, attic, { x: 50, y: 50 }));
    await settle();
    move(start.x + 0.5, start.z - 1);
    up(start.x + 0.5, start.z - 1);
    await waitFor(() => expect(sent.filter(({ path }) => path.endsWith(`/positions/${radio}`)).map(({ method }) => method)).toEqual(['PUT']), WAIT);
    await waitFor(() => expect(positions().get(radio)).not.toEqual({ x: 50, y: 50 }), WAIT);
  });
});
