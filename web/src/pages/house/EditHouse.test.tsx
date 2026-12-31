import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { delay, getResponse, http, type RequestHandler } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createErrorResponse } from '../../mock/routes/common';
import { MOCK_FLOORS, MOCK_IDS, MOCK_TEST_PASSWORDS } from '../../mock/scenarios';
import { useSession } from '../../session/SessionContext';
import { findFailure, mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { HousePage } from '.';
import type * as Views from './HouseView';
import type { HeldRoom, HouseModel } from './HouseView';

/** jsdom draws nothing: 100 px are a metre, 0, 0 is the axis of the house, and `hit` lies under every point. */
const picture = vi.hoisted(() => ({ hit: null as unknown, held: null as unknown, marks: null as unknown, model: null as unknown, arranging: false, onLeft: null as (() => void) | null, pans: 0 }));
vi.mock('./HouseView', async (original) => {
  const none = () => undefined;
  class HouseView {
    hit = () => picture.hit;
    hold = (held: unknown) => void (picture.held = held);
    setModel = (model: unknown) => void (picture.model = model);
    setArranging = (isOn: boolean) => {
      picture.arranging = isOn;
      if (!isOn) picture.onLeft?.();
    };
    floorPoint = ({ x, y }: { x: number; y: number }) => ({ x: x / 100, z: y / 100 });
    metreAt = () => 100;
    yaw = () => 0;
    pan = () => void (picture.pans += 1);
    zoom = () => (picture.pans += 1) > 0;
    setMarks = (marks: unknown) => void (picture.marks = marks);
    draw = none;
    dispose = none;
    refit = none;
    setStage = none;
    setLevel = none;
    choose = none;
    setPicked = none;
    setRoomToDraw = none;
    holdSpeaker = none;
    setStill = none;
    setSounding = none;
    setLook = none;
    setScheme = none;
  }
  return { ...(await original<typeof Views>()), HouseView };
});

const { server, store, controls } = mockServerLifecycle('floors');
const { ground, upstairs } = MOCK_FLOORS;
const { kitchenRoom, kitchenSpeaker, livingRoom, patioRoom, studyRoom } = MOCK_IDS;

interface Sent {
  readonly path: string;
  readonly body: { floorId: string | null; places?: { roomId: string; place: { x: number; z: number } | null; size?: { width: number; height: number } }[]; x?: number; y?: number };
}
let sent: Sent[] = [];

const room = (id: string) => store.permissions.findRoom(id)!;
const drawn = (id: string) => (picture.model as HouseModel).levels.flatMap(({ rooms }) => rooms).find((each) => each.id === id)!;
const held = () => picture.held as HeldRoom | null;
const isLive = () => waitFor(() => expect(controls.getStreamObservation().total).toBe(1), WAIT);
const status = () => document.querySelector<HTMLElement>('main p[role="status"]')!;
const undo = () => screen.getByRole('button', { name: 'Undo' });

beforeEach(() => {
  Object.assign(picture, { hit: null, held: null, marks: null, model: null, arranging: false, onLeft: null, pans: 0 });
  sent = [];
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    unobserve() {}
    disconnect() {}
  });
  HTMLElement.prototype.setPointerCapture = () => undefined;
  const onRequest = ({ request }: { request: Request }) => {
    if (request.method !== 'PATCH' && request.method !== 'PUT' && request.method !== 'POST') return;
    const path = new URL(request.url).pathname.replace('/api/v1', '');
    // Signing in and out is not of the house.
    if (path.startsWith('/auth')) return;
    void request.clone().json().then((body: Sent['body']) => sent.push({ path, body }));
  };
  server.events.on('request:start', onRequest);
  return () => {
    server.events.removeAllListeners();
    vi.unstubAllGlobals();
  };
});

/** Places for the three rooms of the ground floor, 6 m apart. */
function arrangeGround() {
  [kitchenRoom, livingRoom, patioRoom].forEach((id, index) => (room(id).place = { x: index * 600, z: 0 }));
}

function AnotherLogin() {
  const { signOut, signIn } = useSession();
  return <button type="button" onClick={() => void signOut().then(() => signIn('Lena', MOCK_TEST_PASSWORDS.lena))}>Another login</button>;
}

async function edit() {
  const user = userEvent.setup();
  const view = renderPage('/house', { '/house': <><HousePage /><AnotherLogin /></> }, { shellLiveViews: true });
  await user.click(await screen.findByRole('button', { name: 'Edit house' }, WAIT));
  await screen.findByRole('heading', { level: 1, name: 'Ground floor' }, WAIT);
  await waitFor(() => expect(picture.model).not.toBeNull(), WAIT);
  const box = view.container.querySelector<HTMLElement>('[data-house-picture]')!;
  const finger = (type: 'pointerDown' | 'pointerMove' | 'pointerUp', x: number, z: number) =>
    fireEvent[type](box, { pointerId: 1, button: 0, isPrimary: true, clientX: x * 100, clientY: z * 100 });
  /** Takes a room in its middle and carries it by some metres. */
  const take = (id: string, dx: number, dz: number) => {
    const { x, z } = drawn(id);
    picture.hit = { kind: 'room', id };
    finger('pointerDown', x, z);
    finger('pointerMove', x + dx, z + dz);
  };
  const drag = (id: string, dx: number, dz: number) => {
    const { x, z } = drawn(id);
    take(id, dx, dz);
    finger('pointerUp', x + dx, z + dz);
  };
  /** Takes a wall or a corner of the chosen room, numbered as HANDLES, and carries it by some metres. */
  const pull = (index: number, dx: number, dz: number, isPut = true) => {
    const handle = view.container.querySelector<HTMLElement>(`[data-handle="${index}"]`)!;
    fireEvent.pointerDown(handle, { pointerId: 1, button: 0, isPrimary: true, clientX: 0, clientY: 0 });
    finger('pointerMove', dx, dz);
    if (isPut) finger('pointerUp', dx, dz);
  };
  /** Chooses a room of the floor in the list beside the picture. */
  const choose = (name: string) => user.click(within(screen.getByRole('list', { name: 'Rooms on this floor' })).getByRole('button', { name }));
  const measured = () => view.container.querySelector('[data-house-measure]')?.textContent;
  return { user, finger, take, drag, pull, choose, measured, ...view };
}

/** The switch lies at -5 to -4 m, and all of it is this floor. */
async function holdOver(finger: Awaited<ReturnType<typeof edit>>['finger'], floor: { id: string; name: string }) {
  const box = screen.getByRole('radiogroup', { name: 'Floors' });
  box.getBoundingClientRect = () => new DOMRect(-500, 0, 100, 100);
  document.elementFromPoint = () => box.querySelector(`[data-level="${floor.id}"]`);
  finger('pointerMove', -4.5, 0.5);
  await screen.findByRole('heading', { level: 1, name: floor.name }, WAIT);
}

describe('Rooms moved in the house', { timeout: 30_000 }, () => {
  // Verifies: FR-ROOM-012, FR-APP-018 (the first drop stores all rooms as they stand, later ones the moved room; whole centimetres; one finger on empty floor moves the picture)
  it('saves each drop, the first one with the rooms beside it', async () => {
    const { drag, finger } = await edit();
    const before = { living: drawn(livingRoom), patio: drawn(patioRoom) };
    drag(kitchenRoom, -10.004, 0.003);
    await waitFor(() => expect(room(kitchenRoom).place).toBeTruthy(), WAIT);
    expect(sent).toHaveLength(1);
    expect(sent[0]).toMatchObject({ path: '/house/places', body: { floorId: ground.id } });
    expect(sent[0]!.body.places!.map(({ roomId }) => roomId).sort()).toEqual([kitchenRoom, livingRoom, patioRoom].sort());
    for (const { place } of sent[0]!.body.places!) expect([place!.x, place!.z].every(Number.isInteger)).toBe(true);
    expect(room(livingRoom).place!.x / 100).toBeCloseTo(before.living.x, 2);
    expect(drawn(patioRoom).x).toBeCloseTo(before.patio.x, 1);

    drag(kitchenRoom, 0, 5);
    await waitFor(() => expect(sent).toHaveLength(2), WAIT);
    expect(sent[1]!.body.places!.map(({ roomId }) => roomId)).toEqual([kitchenRoom]);
    expect(held()).toBeNull();

    expect(picture.pans).toBe(0);
    picture.hit = null;
    finger('pointerDown', 5, 5);
    finger('pointerMove', 6, 5);
    finger('pointerMove', 7, 5);
    finger('pointerUp', 7, 5);
    expect(picture.pans).toBeGreaterThan(0);
    expect(sent).toHaveLength(2);
  });

  // Verifies: FR-ROOM-012 (quick drops keep their order, the last one stands; a re-read meanwhile throws nothing back)
  it('sends two quick drops one after the other', async () => {
    arrangeGround();
    const { drag } = await edit();
    await isLive();
    store.setDelayMs(150);
    drag(kitchenRoom, 0, 7);
    drag(kitchenRoom, 0, 5);
    act(() => controls.mutateAndEmit(() => undefined, { type: 'resource_changed', resourceType: 'room', resourceId: patioRoom }));
    await waitFor(() => expect(sent).toHaveLength(1), WAIT);
    expect(drawn(kitchenRoom).z).toBe(12);
    await waitFor(() => expect(room(kitchenRoom).place).toEqual({ x: 0, z: 1200 }), WAIT);
    expect(sent.map(({ body }) => body.places![0]!.place!.z)).toEqual([700, 1200]);
    expect(drawn(kitchenRoom).z).toBe(12);
  });

  // Verifies: FR-ROOM-012 (a refused save goes back and says why, and leaves nothing to undo)
  it('puts a room back when its save is refused', async () => {
    arrangeGround();
    const { drag } = await edit();
    server.use(http.patch('*/api/v1/house/places', () => createErrorResponse('internal_error')));
    drag(kitchenRoom, 0, 7);
    expect(drawn(kitchenRoom).z).toBe(7);
    await findFailure('Kitchen could not be moved.');
    await waitFor(() => expect(drawn(kitchenRoom).z).toBe(0), WAIT);
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-ROOM-012 (a change from elsewhere does not disturb a drag; a room that is taken away ends it)
  it('keeps the room in hand while others change the house, unless they take it away', async () => {
    arrangeGround();
    const { finger, take, drag } = await edit();
    await isLive();
    take(kitchenRoom, 0, 7);
    const move = (id: string, change: () => void) => act(() => controls.mutateAndEmit(change, { type: 'resource_changed', resourceType: 'room', resourceId: id }));
    move(patioRoom, () => (room(patioRoom).place = { x: 2000, z: 0 }));
    await waitFor(() => expect(drawn(patioRoom).x).toBe(20), WAIT);
    expect(held()).toMatchObject({ id: kitchenRoom, z: 7, spot: { x: 0, z: 7 } });
    move(kitchenRoom, () => Object.assign(room(kitchenRoom), { floorId: upstairs.id, place: null }));
    expect(await screen.findByText('Someone else put Kitchen on another floor.', undefined, WAIT)).toBeInTheDocument();
    expect(held()).toBeNull();
    finger('pointerMove', 3, 3);
    finger('pointerUp', 3, 3);
    expect(sent).toEqual([]);

    // Their change to a room this user moved stays when this user takes the own one back.
    drag(livingRoom, 0, 7);
    await waitFor(() => expect(room(livingRoom).place).toEqual({ x: 600, z: 700 }), WAIT);
    move(livingRoom, () => (room(livingRoom).place = { x: 600, z: 900 }));
    await waitFor(() => expect(drawn(livingRoom).z).toBe(9), WAIT);
    fireEvent.click(undo());
    expect(await screen.findByText('Someone else moved Living room meanwhile. It stays there.', undefined, WAIT)).toBeInTheDocument();
    expect(room(livingRoom).place).toEqual({ x: 600, z: 900 });
  });

  // Verifies: FR-ROOM-011, FR-ROOM-012 (held over the switch it goes to that floor; undo brings back floor and place, from any floor)
  it('carries a room to another floor and back by undo', async () => {
    arrangeGround();
    const { user, finger, take, drag } = await edit();
    drag(kitchenRoom, 0, 7);
    await waitFor(() => expect(sent).toHaveLength(1), WAIT);
    take(kitchenRoom, 1, 1);
    await holdOver(finger, upstairs);
    expect(held()).toMatchObject({ id: kitchenRoom, spot: null });
    expect(sent).toHaveLength(1);
    finger('pointerMove', 8, 3);
    finger('pointerUp', 8, 3);
    await waitFor(() => expect(room(kitchenRoom).place).toEqual({ x: 800, z: 300 }), WAIT);
    expect(room(kitchenRoom).floorId).toBe(upstairs.id);
    expect(sent.slice(1).map(({ path }) => path)).toEqual([`/rooms/${kitchenRoom}`, '/house/places']);
    expect(sent[1]!.body).toEqual({ floorId: upstairs.id });
    expect(sent[2]!.body.places!.map(({ roomId }) => roomId).sort()).toEqual([kitchenRoom, studyRoom].sort());

    await user.click(undo());
    await waitFor(() => expect(room(kitchenRoom)).toMatchObject({ floorId: ground.id, place: { x: 0, z: 700 } }), WAIT);
    await user.click(undo());
    await waitFor(() => expect(room(kitchenRoom).place).toEqual({ x: 0, z: 0 }), WAIT);
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
    expect(undo()).toHaveFocus();
  });

  // Verifies: FR-ROOM-012 (the floor is stored and the place is not: the room is there without one, and the message says so)
  it('says when a room is on its new floor without a place', async () => {
    arrangeGround();
    const { finger, take } = await edit();
    server.use(http.patch('*/api/v1/house/places', () => createErrorResponse('internal_error')));
    take(kitchenRoom, 1, 1);
    await holdOver(finger, upstairs);
    finger('pointerMove', 8, 3);
    finger('pointerUp', 8, 3);
    await findFailure('Kitchen is on another floor now (Upstairs), but has no place there yet.');
    expect(room(kitchenRoom)).toMatchObject({ floorId: upstairs.id, place: null });
    server.resetHandlers();
    fireEvent.click(undo());
    await waitFor(() => expect(room(kitchenRoom)).toMatchObject({ floorId: ground.id, place: { x: 0, z: 0 } }), WAIT);
  });

  // Verifies: NFR-APP-002, FR-ROOM-012 (chosen in the list, moved by arrows, saved by Enter, put back by Escape, and told once)
  it('moves a room by keyboard', async () => {
    arrangeGround();
    const { user } = await edit();
    const list = screen.getByRole('list', { name: 'Rooms on this floor' });
    const row = within(list).getByRole('button', { name: 'Kitchen' });
    row.focus();
    await user.keyboard('{Enter}');
    expect(row).toHaveAttribute('aria-pressed', 'true');
    await user.keyboard('{ArrowDown}{ArrowDown}{Shift>}{ArrowLeft}{/Shift}');
    expect(held()).toMatchObject({ id: kitchenRoom, spot: { x: -1, z: 0.2 } });
    expect(status()).toBeEmptyDOMElement();
    await waitFor(() => expect(status()).toHaveTextContent('Kitchen: 1 m to the left, 0.2 m to the front.'), WAIT);
    await user.keyboard('{Escape}');
    expect(held()).toBeNull();
    expect(status()).toHaveTextContent('Kitchen is back where it was.');
    expect(sent).toEqual([]);

    // Against the wall of the next room it stays, and says what it touches.
    await user.keyboard('{Shift>}{ArrowRight}{ArrowRight}{/Shift}');
    expect(held()!.spot!.x).toBeCloseTo(1.54, 5);
    await waitFor(() => expect(status()).toHaveTextContent('It touches Living room.'), WAIT);
    await user.keyboard('{Enter}');
    await waitFor(() => expect(room(kitchenRoom).place).toEqual({ x: 154, z: 0 }), WAIT);
    // Pushed on it gets to the free place behind the neighbour, and leaving its row saves.
    await user.keyboard('{Shift>}{ArrowRight}{ArrowRight}{ArrowRight}{ArrowRight}{ArrowRight}{/Shift}');
    expect(held()!.spot!.x).toBeGreaterThan(6);
    await user.tab();
    await waitFor(() => expect(room(kitchenRoom).place!.x).toBeGreaterThan(600), WAIT);
    row.focus();
    await user.keyboard('{Escape}');
    expect(await screen.findByRole('button', { name: 'Edit house' })).toHaveFocus();
  });

  // Verifies: FR-ROOM-012 (a second finger does nothing while a room is held, a cancelled one takes the drop back, and close
  // to the wall of a neighbour a dragged room takes it)
  it('lets only the first finger move, and drops nothing that is cancelled', async () => {
    arrangeGround();
    const { finger, take, drag, container } = await edit();
    take(kitchenRoom, 0, 7);
    const box = container.querySelector<HTMLElement>('[data-house-picture]')!;
    for (const type of ['pointerDown', 'pointerMove', 'pointerUp'] as const) fireEvent[type](box, { pointerId: 2, button: 0, clientX: 900, clientY: 900 });
    expect(held()).toMatchObject({ id: kitchenRoom, z: 7 });
    // Nor does it zoom the picture away under the first one.
    expect(picture.pans).toBe(0);
    fireEvent.pointerCancel(box, { pointerId: 1, clientX: 300, clientY: 700 });
    expect(held()).toBeNull();
    expect(drawn(kitchenRoom).z).toBe(0);
    finger('pointerUp', 0, 7);
    expect(sent).toEqual([]);

    drag(patioRoom, -1.7, 0.05);
    await waitFor(() => expect(room(patioRoom).place).toEqual({ x: 1046, z: 0 }), WAIT);
  });

  // Verifies: FR-ROOM-012, FR-APP-018 (Escape drops nothing, a second one leaves; who loses the role loses the mode)
  it('is left by Escape, and with the role', async () => {
    arrangeGround();
    const { user, finger, take } = await edit();
    expect(picture.arranging).toBe(true);
    take(kitchenRoom, 0, 7);
    await user.keyboard('{Escape}');
    finger('pointerMove', 3, 3);
    expect(held()).toBeNull();
    finger('pointerUp', 3, 3);
    expect(picture.arranging).toBe(true);
    await user.keyboard('{Escape}');
    expect(await screen.findByRole('heading', { level: 1, name: 'House' })).toBeInTheDocument();
    expect(picture.arranging).toBe(false);
    expect(sent).toEqual([]);

    await user.click(await screen.findByRole('button', { name: 'Edit house' }));
    take(kitchenRoom, 0, 7);
    await isLive();
    act(() =>
      controls.mutateAndEmit(() => (store.getWorld().accountById(MOCK_IDS.lenaUser)!.isAdmin = false), { type: 'resource_changed', resourceType: 'rights', resourceId: MOCK_IDS.lenaUser }),
    );
    expect(await screen.findByRole('heading', { level: 1, name: 'House' }, WAIT)).toBeInTheDocument();
    expect(held()).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit house' })).not.toBeInTheDocument();
    finger('pointerUp', 3, 3);
    expect(sent).toEqual([]);
  });

  // Verifies: FR-ROOM-012 (a finger that lifts just as the mode ends saves nothing)
  it('saves nothing of a finger that lifts while the role goes', async () => {
    arrangeGround();
    const { finger, take } = await edit();
    await isLive();
    take(kitchenRoom, 0, 7);
    // After the page is drawn without the mode, and before anything else runs.
    const lifted = new Promise<void>((resolve) => {
      picture.onLeft = () => queueMicrotask(() => {
        finger('pointerUp', 3, 3);
        resolve();
      });
    });
    controls.mutateAndEmit(() => (store.getWorld().accountById(MOCK_IDS.lenaUser)!.isAdmin = false), { type: 'resource_changed', resourceType: 'rights', resourceId: MOCK_IDS.lenaUser });
    await screen.findByRole('heading', { level: 1, name: 'House' }, WAIT);
    await lifted;
    await rest();
    expect(sent).toEqual([]);
  });
});

/** The wall on the right, the front one and the corner between them, as HANDLES numbers them. */
const RIGHT = 4;
const FRONT = 6;

/** The kitchen with a plan of 4 by 3 m and its speaker close to the right wall. */
function planKitchen(x = 390) {
  arrangeGround();
  store.putRoomPlanAndEmit(kitchenRoom, 400, 300);
  store.getRoomPlan(kitchenRoom)!.positions.set(kitchenSpeaker, { x, y: 60 });
}

const plan = () => store.getRoomPlan(kitchenRoom)!;
const speaker = () => (picture.model as HouseModel).levels.flatMap((level) => level.speakers).find(({ id }) => id === kitchenSpeaker)!;
const patches = () => sent.filter(({ path }) => path === '/house/places');

describe('Rooms sized and drawn in the house', { timeout: 30_000 }, () => {
  // Verifies: FR-ROOM-010, FR-ROOM-012 (the wall across stays, place and size go together, the speaker goes to the wall in the
  // picture as on the server, and undo brings back size, place and the speaker)
  it('drags a wall, and takes it back with the speaker', async () => {
    planKitchen();
    const { user, pull, choose, measured } = await edit();
    await choose('Kitchen');
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4), WAIT);
    pull(RIGHT, -1.02, 2, false);
    await waitFor(() => expect(drawn(kitchenRoom)).toMatchObject({ width: 3, depth: 3, x: -0.5, z: 0 }), WAIT);
    expect(measured()).toBe('3 × 3 m');
    const inHand = speaker().x;
    expect(inHand).toBeCloseTo(0.7, 5);
    expect(sent).toEqual([]);
    // A second finger neither ends nor moves what the first one holds.
    const box = document.querySelector<HTMLElement>('[data-house-picture]')!;
    for (const type of ['pointerDown', 'pointerMove', 'pointerUp'] as const) fireEvent[type](box, { pointerId: 2, button: 0, clientX: 900, clientY: 900 });
    expect(drawn(kitchenRoom).width).toBe(3);
    fireEvent.pointerUp(box, { pointerId: 1, clientX: -102, clientY: 200 });
    await waitFor(() => expect(plan()).toMatchObject({ width: 300, height: 300 }), WAIT);
    expect(measured()).toBeUndefined();
    expect(patches()).toHaveLength(1);
    expect(patches()[0]!.body.places).toEqual([{ roomId: kitchenRoom, place: { x: -50, z: 0 }, size: { width: 300, height: 300 } }]);
    expect(plan().positions.get(kitchenSpeaker)).toEqual({ x: 300, y: 60 });
    await waitFor(() => expect(status()).toHaveTextContent('Kitchen has its new size.'), WAIT);
    expect(speaker().x).toBeCloseTo(inHand, 5);

    await user.click(undo());
    await waitFor(() => expect(plan().positions.get(kitchenSpeaker)).toEqual({ x: 390, y: 60 }), WAIT);
    expect(plan()).toMatchObject({ width: 400, height: 300 });
    expect(room(kitchenRoom).place).toEqual({ x: 0, z: 0 });
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4), WAIT);
    expect(speaker().x).toBeCloseTo(1.7, 5);
  });

  // Verifies: FR-ROOM-012 (a corner sizes both ways and stops at the neighbour; a room nobody arranged is stored where it
  // stands before it grows)
  it('stops at a neighbour, and stores a loose room first', async () => {
    arrangeGround();
    const { pull, choose } = await edit();
    await choose('Kitchen');
    pull(7, 5, 1);
    await waitFor(() => expect(patches()).toHaveLength(1), WAIT);
    const [change] = patches()[0]!.body.places!;
    expect(change!.size).toEqual({ width: 574, height: 440 });
    expect(change!.place).toEqual({ x: 77, z: 50 });

    await isLive();
    await waitFor(() => expect(status()).toHaveTextContent('Kitchen has its new size.'), WAIT);
    const arranged = drawn(livingRoom).x;
    act(() => controls.mutateAndEmit(() => (room(livingRoom).place = null), { type: 'resource_changed', resourceType: 'room', resourceId: livingRoom }));
    await waitFor(() => expect(drawn(livingRoom).x).not.toBe(arranged), WAIT);
    const loose = drawn(livingRoom);
    await choose('Living room');
    sent = [];
    pull(FRONT, 0, 1);
    await waitFor(() => expect(patches()).toHaveLength(2), WAIT);
    expect(patches()[0]!.body.places!.find(({ roomId }) => roomId === livingRoom)).not.toHaveProperty('size');
    expect(patches()[0]!.body.places!.find(({ roomId }) => roomId === livingRoom)!.place!.z).toBeCloseTo(loose.z * 100, 0);
    expect(patches()[1]!.body.places![0]).toHaveProperty('size');
  });

  // Verifies: FR-ROOM-012 (a refused size goes back and says why)
  it('puts a wall back when its save is refused', async () => {
    planKitchen(100);
    const { pull, choose } = await edit();
    await choose('Kitchen');
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4), WAIT);
    server.use(http.patch('*/api/v1/house/places', () => createErrorResponse('internal_error')));
    pull(RIGHT, 1, 0);
    expect(drawn(kitchenRoom).width).toBe(5);
    await findFailure('Kitchen could not be resized.');
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4), WAIT);
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-ROOM-012 (others change the house while a wall is in hand: it stays in hand unless its room is taken away,
  // and a size someone set meanwhile is not taken back over)
  it('keeps the wall in hand while others change the house', async () => {
    planKitchen(100);
    const { user, pull, choose, finger } = await edit();
    await isLive();
    await choose('Kitchen');
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4), WAIT);
    pull(RIGHT, 1, 0, false);
    const move = (id: string, change: () => void) => act(() => controls.mutateAndEmit(change, { type: 'resource_changed', resourceType: 'room', resourceId: id }));
    move(patioRoom, () => (room(patioRoom).place = { x: 2000, z: 0 }));
    await waitFor(() => expect(drawn(patioRoom).x).toBe(20), WAIT);
    expect(drawn(kitchenRoom).width).toBe(5);
    finger('pointerUp', 1, 0);
    await waitFor(() => expect(plan().width).toBe(500), WAIT);
    await waitFor(() => expect(status()).toHaveTextContent('Kitchen has its new size.'), WAIT);
    act(() => void store.putRoomPlanAndEmit(kitchenRoom, 450, 300));
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4.5), WAIT);
    await user.click(undo());
    expect(await screen.findByText('Someone else changed Kitchen meanwhile. It stays as it is.', undefined, WAIT)).toBeInTheDocument();
    expect(plan().width).toBe(450);

    sent = [];
    pull(RIGHT, 1, 0, false);
    move(kitchenRoom, () => Object.assign(room(kitchenRoom), { floorId: upstairs.id, place: null }));
    expect(await screen.findByText('Someone else put Kitchen on another floor.', undefined, WAIT)).toBeInTheDocument();
    finger('pointerUp', 1, 0);
    expect(sent).toEqual([]);
  });

  // Verifies: NFR-APP-002, FR-ROOM-012 (Alt with the arrows moves the right and front wall, Enter saves, Escape puts back, told)
  it('sizes a room by keyboard', async () => {
    planKitchen(100);
    const { user } = await edit();
    const row = within(screen.getByRole('list', { name: 'Rooms on this floor' })).getByRole('button', { name: 'Kitchen' });
    row.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4), WAIT);
    await user.keyboard('{Alt>}{ArrowRight}{Shift>}{ArrowDown}{/Shift}{ArrowUp}{/Alt}');
    await waitFor(() => expect(status()).toHaveTextContent('Kitchen: 4.1 × 3.9 m.'), WAIT);
    await user.keyboard('{Escape}');
    expect(status()).toHaveTextContent('Kitchen is back where it was.');
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4), WAIT);
    expect(sent).toEqual([]);
    await user.keyboard('{Alt>}{ArrowLeft}{ArrowLeft}{ArrowDown}{/Alt}{Enter}');
    await waitFor(() => expect(plan()).toMatchObject({ width: 380, height: 310 }), WAIT);
    expect(room(kitchenRoom).place).toEqual({ x: -10, z: 5 });
    expect(row).toHaveAttribute('aria-pressed', 'true');
  });

  // Verifies: FR-ROOM-001, FR-ROOM-012 (a drawn rectangle gets a name and stands there in that size; Undo leaves it)
  it('draws a new room', async () => {
    arrangeGround();
    const { user, finger, measured } = await edit();
    const button = screen.getByRole('button', { name: 'New room' });
    await user.click(button);
    expect(button).toHaveAttribute('aria-pressed', 'true');
    finger('pointerDown', -1, 4);
    finger('pointerMove', 1, 5);
    finger('pointerMove', 2.5, 7);
    expect(measured()).toBe('3.5 × 3 m');
    expect(picture.marks).toMatchObject({ box: { x: 0.75, z: 5.5, width: 3.5, depth: 3 } });
    finger('pointerUp', 2.5, 7);
    const dialog = await screen.findByRole('alertdialog', { name: 'Create room' }, WAIT);
    expect(within(dialog).queryByRole('button', { name: /Floor/ })).not.toBeInTheDocument();
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Study two');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(patches()).toHaveLength(1), WAIT);
    const made = store.rooms.find(({ name }) => name === 'Study two')!;
    await waitFor(() => expect(store.getRoomPlan(made.id)).toMatchObject({ width: 350, height: 300 }), WAIT);
    expect(made).toMatchObject({ floorId: ground.id, place: { x: 75, z: 550 } });
    await waitFor(() => expect(drawn(made.id)).toMatchObject({ width: 3.5, depth: 3, x: 0.75, z: 5.5 }), WAIT);
    expect(measured()).toBeUndefined();

    await user.click(undo());
    expect(await screen.findByText('Undo does not delete a new room. Choose Study two and then "Delete room" for that.', undefined, WAIT)).toBeInTheDocument();
    expect(store.permissions.findRoom(made.id)).toBeDefined();
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-ROOM-012 (Cancel and Escape leave nothing behind; a tap alone asks for a room of the usual size)
  it('leaves nothing behind when drawing is given up', async () => {
    arrangeGround();
    const { user, finger } = await edit();
    const before = store.rooms.length;
    const button = screen.getByRole('button', { name: 'New room' });
    await user.click(button);
    finger('pointerDown', -1, 4);
    finger('pointerMove', 2, 6);
    await user.keyboard('{Escape}');
    finger('pointerUp', 2, 6);
    expect(button).toHaveAttribute('aria-pressed', 'false');
    expect(picture.marks).toBeNull();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();

    await user.click(button);
    finger('pointerDown', 0, 5);
    finger('pointerUp', 0, 5);
    await screen.findByRole('alertdialog', { name: 'Create room' }, WAIT);
    expect(picture.marks).toMatchObject({ box: { x: 0, z: 5, width: 4.2, depth: 3.4 } });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument(), WAIT);
    expect(picture.marks).toBeNull();
    expect(screen.getByRole('button', { name: 'Done' })).toBeInTheDocument();
    expect(store.rooms).toHaveLength(before);
    expect(sent).toEqual([]);
  });

  // Verifies: NFR-APP-002, FR-ROOM-001 (New room by keyboard asks for the name at once; a room that cannot be placed stays)
  it('makes a room by keyboard, and keeps it when placing fails', async () => {
    arrangeGround();
    const { user } = await edit();
    server.use(http.patch('*/api/v1/house/places', () => createErrorResponse('internal_error')));
    screen.getByRole('button', { name: 'New room' }).focus();
    await user.keyboard('{Enter}');
    const dialog = await screen.findByRole('alertdialog', { name: 'Create room' }, WAIT);
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Loft{Tab}');
    await user.click(within(dialog).getByRole('button', { name: 'Create' }));
    await findFailure('Loft was created, but could not be given its place and size.');
    expect(store.rooms.find(({ name }) => name === 'Loft')).toMatchObject({ floorId: ground.id });
    expect(within(screen.getByRole('list', { name: 'Rooms on this floor' })).getByRole('button', { name: 'Loft' })).toBeInTheDocument();
  });

  // Verifies: FR-ROOM-010 (Exact size is the dialog with numbers of the room plan)
  it('sizes the chosen room with numbers', async () => {
    planKitchen(100);
    const { user, choose } = await edit();
    await choose('Kitchen');
    await user.click(screen.getByRole('button', { name: 'Exact size' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Change size of the plan' }, WAIT);
    expect(within(dialog).queryByRole('button', { name: 'Delete plan' })).not.toBeInTheDocument();
    const width = within(dialog).getByRole('textbox', { name: 'Width in metres' });
    await user.clear(width);
    await user.type(width, '4.35');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4.35), WAIT);
    expect(plan()).toMatchObject({ width: 435, height: 300 });
  });
});

/** The next request of this kind fails, after a while so that others queue behind it. */
function failOnce(path = '*/api/v1/house/places', code: 'internal_error' | 'validation_failed' = 'internal_error') {
  let failed = 0;
  server.use(
    http.patch(path, async () => {
      if (failed++ > 0) return undefined;
      await new Promise((resolve) => setTimeout(resolve, 100));
      return createErrorResponse(code);
    }),
  );
}

/** Someone else gives the Kitchen a plan. */
function newPlan(width: number, height: number) {
  act(() => void store.putRoomPlanAndEmit(kitchenRoom, width, height));
  act(() => controls.mutateAndEmit(() => undefined, { type: 'resource_changed', resourceType: 'room', resourceId: kitchenRoom }));
}

const rest = () => act(() => new Promise<void>((resolve) => setTimeout(resolve, 500)));

describe('Changes of the house that fail or wait', { timeout: 30_000 }, () => {
  // Verifies: FR-ROOM-012, FR-ROOM-011 (without the floors nothing is arranged, so no room is taken off its floor)
  it('does not open the mode while the floors cannot be read', async () => {
    server.use(http.get('*/api/v1/floors', () => createErrorResponse('internal_error')));
    renderPage('/house', { '/house': <HousePage /> }, { shellLiveViews: true });
    expect(await screen.findByRole('button', { name: /try again|retry/i }, WAIT)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit house' })).not.toBeInTheDocument();
  });

  // Verifies: FR-ROOM-012 (a refused place is not stored by the drop that waits behind it)
  it('leaves a refused place out of the next drop', async () => {
    const { drag } = await edit();
    const before = drawn(kitchenRoom).x;
    failOnce();
    drag(kitchenRoom, -10, 0);
    drag(livingRoom, 0, 9);
    await findFailure('Kitchen could not be moved.');
    await waitFor(() => expect(room(livingRoom).place).toBeTruthy(), WAIT);
    await waitFor(() => expect(Math.abs(room(kitchenRoom).place!.x - before * 100)).toBeLessThan(1), WAIT);
  });

  // Verifies: FR-ROOM-012 (after a refused drop, Undo of the next one goes to where the room stood, not to the refused place)
  it('takes back the drop after a refused one to the stored place', async () => {
    arrangeGround();
    const { drag } = await edit();
    failOnce();
    drag(kitchenRoom, 0, 7);
    drag(kitchenRoom, 0, 5);
    await waitFor(() => expect(room(kitchenRoom).place).toEqual({ x: 0, z: 1200 }), WAIT);
    fireEvent.click(undo());
    await waitFor(() => expect(room(kitchenRoom).place).toEqual({ x: 0, z: 0 }), WAIT);
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-ROOM-012 (a size made while another one was refused keeps its own change and drops the refused one)
  it('leaves a refused width out of the depth set after it', async () => {
    planKitchen(100);
    const { pull, choose } = await edit();
    await choose('Kitchen');
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4), WAIT);
    failOnce();
    pull(RIGHT, 1, 0);
    pull(FRONT, 0, 1);
    await waitFor(() => expect(plan().height).toBe(400), WAIT);
    expect(plan().width).toBe(400);
    expect(room(kitchenRoom).place).toEqual({ x: 0, z: 50 });
  });

  // Verifies: FR-ROOM-012 (an undo that failed for the moment is offered again; two quick ones are both kept; one that can never succeed is not)
  it('keeps what can still be taken back after an undo fails', async () => {
    arrangeGround();
    const { drag } = await edit();
    drag(kitchenRoom, 0, 7);
    drag(kitchenRoom, 0, 5);
    await waitFor(() => expect(room(kitchenRoom).place!.z).toBe(1200), WAIT);
    await rest();
    failOnce();
    fireEvent.click(undo());
    fireEvent.click(undo());
    await findFailure('Kitchen could not be moved.');
    await rest();
    expect(screen.queryByText(/Someone else moved Kitchen/)).not.toBeInTheDocument();
    fireEvent.click(undo());
    await waitFor(() => expect(room(kitchenRoom).place!.z).toBe(700), WAIT);
    server.resetHandlers();
    failOnce(undefined, 'validation_failed');
    fireEvent.click(undo());
    await rest();
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-ROOM-012 (an undo that fails after Done is not offered in the next visit)
  it('starts the next visit with nothing to undo', async () => {
    arrangeGround();
    const { drag, user } = await edit();
    drag(kitchenRoom, 0, 7);
    await waitFor(() => expect(room(kitchenRoom).place!.z).toBe(700), WAIT);
    await rest();
    failOnce();
    fireEvent.click(undo());
    fireEvent.click(screen.getByRole('button', { name: 'Done' }));
    await findFailure('Kitchen could not be moved.');
    await user.click(await screen.findByRole('button', { name: 'Edit house' }));
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-ROOM-012 (undo goes beside a room that was put on its old spot meanwhile)
  it('takes a room back beside one that stands on its old spot', async () => {
    arrangeGround();
    const { drag } = await edit();
    await isLive();
    drag(kitchenRoom, 0, 7);
    await waitFor(() => expect(room(kitchenRoom).place!.z).toBe(700), WAIT);
    act(() => controls.mutateAndEmit(() => (room(patioRoom).place = { x: 0, z: 0 }), { type: 'resource_changed', resourceType: 'room', resourceId: patioRoom }));
    await waitFor(() => expect(drawn(patioRoom).x).toBe(0), WAIT);
    fireEvent.click(undo());
    await waitFor(() => expect(room(kitchenRoom).place!.z).not.toBe(700), WAIT);
    const { x, z } = room(kitchenRoom).place!;
    expect(Math.abs(x) >= 400 || Math.abs(z) >= 340).toBe(true);
  });

  // Verifies: FR-ROOM-012 (the other rooms of a floor nobody arranged are stored where they stand before one leaves it)
  it('keeps the rooms of the floor a room is carried away from', async () => {
    const { finger, take } = await edit();
    const patio = drawn(patioRoom);
    take(kitchenRoom, 1, 1);
    await holdOver(finger, upstairs);
    finger('pointerMove', 8, 3);
    finger('pointerUp', 8, 3);
    await waitFor(() => expect(room(kitchenRoom).floorId).toBe(upstairs.id), WAIT);
    expect(sent[0]!.body).toMatchObject({ floorId: ground.id });
    expect(sent[0]!.body.places!.map(({ roomId }) => roomId).sort()).toEqual([livingRoom, patioRoom].sort());
    expect(room(patioRoom).place!.x).toBeCloseTo(patio.x * 100, 0);
  });

  // Verifies: FR-ROOM-012, FR-APP-006 (what waits is not sent in the name of the next user of the tab)
  it('sends nothing that waited once another login holds the tab', async () => {
    arrangeGround();
    const { drag } = await edit();
    store.setDelayMs(300);
    drag(kitchenRoom, 0, 7);
    drag(kitchenRoom, 0, 5);
    await waitFor(() => expect(sent).toHaveLength(1), WAIT);
    fireEvent.click(screen.getByRole('button', { name: 'Another login' }));
    await rest();
    await rest();
    await rest();
    expect(patches()).toHaveLength(1);
  });
});

describe('Rooms put on a floor and deleted while the house is edited', { timeout: 30_000 }, () => {
  // Verifies: FR-ROOM-011, FR-ROOM-012 (a room without a floor gets one from the list, the highest floor first, and undo takes it back)
  it('puts a room without a floor on one', async () => {
    const { user, choose } = await edit();
    await user.click(screen.getByRole('radio', { name: /^Without a floor/ }));
    await choose('Attic');
    await user.click(screen.getByRole('button', { name: 'Put on a floor' }));
    const menu = await screen.findByRole('menu');
    expect(within(menu).getAllByRole('menuitem').map((item) => item.textContent)).toEqual(['Upstairs', 'Ground floor', 'Basement']);
    await user.click(within(menu).getByRole('menuitem', { name: 'Ground floor' }));
    await waitFor(() => expect(room(MOCK_IDS.atticRoom).floorId).toBe(ground.id), WAIT);
    await user.click(undo());
    await waitFor(() => expect(room(MOCK_IDS.atticRoom).floorId).toBeNull(), WAIT);
  });

  // Verifies: FR-ROOM-001, FR-ROOM-012 (the question of the room's page; the house stays open, and nothing of the room can be taken back)
  it('deletes the chosen room and stays in the house', async () => {
    arrangeGround();
    const { user, drag } = await edit();
    drag(patioRoom, 0, 9);
    await waitFor(() => expect(sent).toHaveLength(1), WAIT);
    // The dropped room is the chosen one.
    await user.click(screen.getByRole('button', { name: 'Delete room' }));
    let question = await screen.findByRole('alertdialog', { name: 'Delete room Patio?' }, WAIT);
    await user.click(within(question).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Delete room' })).toHaveFocus());
    await user.click(screen.getByRole('button', { name: 'Delete room' }));
    question = await screen.findByRole('alertdialog', { name: 'Delete room Patio?' }, WAIT);
    // Music plays there, so the question says that it stops.
    await waitFor(() => expect(question).toHaveTextContent(/stop/), WAIT);
    await user.click(within(question).getByRole('button', { name: /^Delete|^Stop/ }));
    await waitFor(() => expect(store.permissions.findRoom(patioRoom)).toBeUndefined(), WAIT);
    await waitFor(() => expect(drawn(patioRoom)).toBeUndefined(), WAIT);
    const heading = screen.getByRole('heading', { level: 1, name: 'Ground floor' });
    await waitFor(() => expect(heading).toHaveFocus());
    expect(screen.queryByRole('button', { name: 'Delete room' })).not.toBeInTheDocument();
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });
});

describe('Sizes and drawing in quick succession', { timeout: 30_000 }, () => {
  async function chosen() {
    const view = await edit();
    await isLive();
    await view.choose('Kitchen');
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4), WAIT);
    return view;
  }
  const kitchenRow = () => within(screen.getByRole('list', { name: 'Rooms on this floor' })).getByRole('button', { name: 'Kitchen' });
  const stored = () => ({ place: room(kitchenRoom).place, width: plan().width, height: plan().height });

  // Verifies: FR-ROOM-010, FR-ROOM-012 (a move and a size made at once are both kept, whichever way they are made)
  it.each([
    { how: 'keys: a move, then a wall', keys: '{ArrowDown}{ArrowDown}{Alt>}{ArrowDown}{/Alt}{Enter}', pull: false, place: { x: 0, z: 25 }, width: 400, height: 310 },
    { how: 'keys: a wall, then a move', keys: '{Alt>}{ArrowRight}{ArrowRight}{/Alt}{ArrowDown}{Enter}', pull: false, place: { x: 10, z: 10 }, width: 420, height: 300 },
    { how: 'keys, then a handle', keys: '{ArrowDown}{ArrowDown}', pull: true, place: { x: 50, z: 20 }, width: 500, height: 300 },
  ])('keeps both changes of $how', async ({ keys, pull: thenPull, place, width, height }) => {
    planKitchen(100);
    const { user, pull } = await chosen();
    kitchenRow().focus();
    await user.keyboard(keys);
    if (thenPull) pull(RIGHT, 1, 0);
    await waitFor(() => expect(stored()).toEqual({ place, width, height }), WAIT);
  });

  // Verifies: FR-ROOM-010, FR-APP-006 (after a refused size the later ones are made again: walls nobody took stay where they are)
  it.each([
    { later: 'the same wall', walls: [RIGHT, RIGHT], by: 0.5, width: 450, height: 300 },
    { later: 'two more walls', walls: [RIGHT, FRONT, FRONT], by: 1, width: 400, height: 500 },
  ])('rebuilds $later after a refused size', async ({ walls, by, width, height }) => {
    planKitchen(100);
    const { pull } = await chosen();
    failOnce();
    for (const wall of walls) pull(wall, wall === RIGHT ? by : 0, wall === FRONT ? by : 0);
    await waitFor(() => expect(plan()).toMatchObject({ width, height }), WAIT);
    await rest();
    expect(room(kitchenRoom).place!.x - plan().width / 2).toBe(-200);
    expect(room(kitchenRoom).place!.z - plan().height / 2).toBe(-150);
  });

  // Verifies: FR-ROOM-010, FR-APP-006 (an undo that put the size back but not a speaker can be tried again, and blames nobody)
  it('puts the speaker back when undo is tried again', async () => {
    planKitchen();
    const { pull } = await chosen();
    pull(RIGHT, -1, 0);
    await waitFor(() => expect(plan().width).toBe(300), WAIT);
    await rest();
    server.use(http.put('*/api/v1/rooms/:roomId/plan/positions/:speakerId', () => createErrorResponse('internal_error'), { once: true }));
    fireEvent.click(undo());
    await findFailure('Kitchen could not be resized.');
    await rest();
    expect(plan().width).toBe(400);
    fireEvent.click(undo());
    await waitFor(() => expect(plan().positions.get(kitchenSpeaker)).toEqual({ x: 390, y: 60 }), WAIT);
    expect(screen.queryByText(/Someone else/)).not.toBeInTheDocument();
  });

  // Verifies: FR-ROOM-010 (undo leaves a speaker someone else moved, and one that left the room does not stop it)
  it.each([
    { what: 'moved', change: () => store.getRoomPlan(kitchenRoom)!.positions.set(kitchenSpeaker, { x: 10, y: 10 }), left: { x: 10, y: 10 } },
    { what: 'taken away', change: () => void server.use(http.put('*/api/v1/rooms/:roomId/plan/positions/:speakerId', () => createErrorResponse('speaker_not_in_room'))), left: { x: 300, y: 60 } },
  ])('takes a size back around a speaker that was $what', async ({ change, left }) => {
    planKitchen();
    const { pull } = await chosen();
    pull(RIGHT, -1, 0);
    await waitFor(() => expect(plan().width).toBe(300), WAIT);
    await rest();
    change();
    fireEvent.click(undo());
    await waitFor(() => expect(status()).toHaveTextContent('Kitchen is back where it was.'), WAIT);
    expect(plan().width).toBe(400);
    expect(plan().positions.get(kitchenSpeaker)).toEqual(left);
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-ROOM-010, FR-ROOM-012 (a size by numbers waits for the drag before it, and both can be taken back)
  it('sends an exact size in its turn', async () => {
    planKitchen(100);
    const { user, pull } = await chosen();
    let isFirst = true;
    server.use(http.patch('*/api/v1/house/places', async () => {
      if (!isFirst) return undefined;
      isFirst = false;
      await new Promise((resolve) => setTimeout(resolve, 1500));
      return undefined;
    }));
    pull(RIGHT, 1, 0);
    await user.click(screen.getByRole('button', { name: 'Exact size' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Change size of the plan' }, WAIT);
    const width = within(dialog).getByRole('textbox', { name: 'Width in metres' });
    await user.clear(width);
    await user.type(width, '4.35');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    // Longer than the drag is held back.
    await act(() => new Promise<void>((resolve) => setTimeout(resolve, 2000)));
    await waitFor(() => expect(plan().width).toBe(435), WAIT);
    fireEvent.click(undo());
    await waitFor(() => expect(plan().width).toBe(500), WAIT);
    fireEvent.click(undo());
    await waitFor(() => expect(plan().width).toBe(400), WAIT);
    expect(screen.queryByText(/Someone else/)).not.toBeInTheDocument();
  });

  // Verifies: FR-ROOM-012 (rooms nobody arranged are stored where they stand before an exact size pushes them aside)
  it('keeps loose rooms in place around an exact size', async () => {
    const { user, choose } = await edit();
    await choose('Kitchen');
    await waitFor(() => expect(drawn(kitchenRoom).width).toBeGreaterThan(0), WAIT);
    const patio = drawn(patioRoom);
    await user.click(screen.getByRole('button', { name: 'Exact size' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Create plan for Kitchen' }, WAIT);
    await user.type(within(dialog).getByRole('textbox', { name: 'Width in metres' }), '6');
    await user.type(within(dialog).getByRole('textbox', { name: 'Depth in metres' }), '3');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(store.getRoomPlan(kitchenRoom)).toMatchObject({ width: 600, height: 300 }), WAIT);
    expect(room(patioRoom).place!.x).toBeCloseTo(patio.x * 100, 0);
  });

  // Verifies: FR-ROOM-010, FR-APP-006 (a room someone moved while its wall is in hand is sized where it stands now)
  it('takes a size along to where someone moved the room', async () => {
    planKitchen(100);
    const { pull, finger } = await chosen();
    pull(RIGHT, 1, 0, false);
    act(() => controls.mutateAndEmit(() => (room(kitchenRoom).place = { x: 0, z: 900 }), { type: 'resource_changed', resourceType: 'room', resourceId: kitchenRoom }));
    await rest();
    finger('pointerUp', 1, 0);
    await waitFor(() => expect(stored()).toEqual({ place: { x: 50, z: 900 }, width: 500, height: 300 }), WAIT);
  });

  // Verifies: FR-ROOM-010, FR-APP-006 (an undo of a size that can never succeed is not offered again)
  it.each(['validation_failed', 'not_found'] as const)('gives up an undo that answers %s', async (code) => {
    planKitchen(100);
    const { pull } = await chosen();
    pull(RIGHT, 1, 0);
    await waitFor(() => expect(plan().width).toBe(500), WAIT);
    await rest();
    server.use(http.patch('*/api/v1/house/places', () => createErrorResponse(code)));
    fireEvent.click(undo());
    await findFailure('Kitchen could not be resized.');
    await rest();
    expect(undo()).toHaveAttribute('aria-disabled', 'true');
  });

  // Verifies: FR-ROOM-010 (a tap on a handle keeps its room; a hall is sized with numbers only)
  it('keeps the room a handle was tapped on, and gives a hall none', async () => {
    planKitchen(100);
    store.putRoomPlanAndEmit(livingRoom, 3000, 300);
    const { choose, container } = await chosen();
    const handle = container.querySelector<HTMLElement>(`[data-handle="${RIGHT}"]`)!;
    picture.hit = null;
    fireEvent.pointerDown(handle, { pointerId: 1, button: 0, isPrimary: true, clientX: 0, clientY: 0 });
    fireEvent.pointerUp(handle, { pointerId: 1, button: 0, isPrimary: true, clientX: 0, clientY: 0 });
    expect(kitchenRow()).toHaveAttribute('aria-pressed', 'true');
    await choose('Living room');
    expect(container.querySelector('[data-handle]')).toBeNull();
    const hall = within(screen.getByRole('list', { name: 'Rooms on this floor' })).getByRole('button', { name: 'Living room' });
    fireEvent.keyDown(hall, { key: 'ArrowLeft', altKey: true });
    fireEvent.keyDown(hall, { key: 'Enter' });
    await rest();
    expect(sent).toEqual([]);
  });

  // Verifies: FR-ROOM-001, FR-ROOM-012 (drawing starts on free floor only, and a stroke ends with its floor and with the mode)
  it('draws neither inside a room nor across floors', async () => {
    arrangeGround();
    const { user, finger, measured } = await edit();
    await user.click(screen.getByRole('button', { name: 'New room' }));
    finger('pointerDown', drawn(kitchenRoom).x, drawn(kitchenRoom).z);
    finger('pointerMove', 2, 8);
    expect(measured()).toBeUndefined();
    finger('pointerUp', 2, 8);

    finger('pointerDown', -1, 4);
    finger('pointerMove', 2, 6);
    expect(measured()).toBeDefined();
    fireEvent.click(screen.getByRole('radio', { name: /^Upstairs/ }));
    await screen.findByRole('heading', { level: 1, name: 'Upstairs' }, WAIT);
    expect(measured()).toBeUndefined();
    finger('pointerUp', 2, 6);
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });

  // Verifies: FR-ROOM-001 (a drawing that was begun is over when the mode is left)
  it('does not keep drawing for the next time', async () => {
    const { user } = await edit();
    await user.click(screen.getByRole('button', { name: 'New room' }));
    await user.click(screen.getByRole('button', { name: 'Done' }));
    await user.click(await screen.findByRole('button', { name: 'Edit house' }, WAIT));
    expect(screen.getByRole('button', { name: 'New room' })).toHaveAttribute('aria-pressed', 'false');
  });

  // Verifies: FR-ROOM-001, FR-APP-018 (the question for a name ends with the right, and does not come back with it)
  it('drops the question for a name with the mode', async () => {
    arrangeGround();
    const { user, finger } = await edit();
    await user.click(screen.getByRole('button', { name: 'New room' }));
    finger('pointerDown', -1, 4);
    finger('pointerUp', -1, 4);
    await screen.findByRole('alertdialog', { name: 'Create room' }, WAIT);
    const lena = (isAdmin: boolean) =>
      act(() =>
        controls.mutateAndEmit(() => (store.getWorld().accountById(MOCK_IDS.lenaUser)!.isAdmin = isAdmin), { type: 'resource_changed', resourceType: 'rights', resourceId: MOCK_IDS.lenaUser }),
      );
    lena(false);
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument(), WAIT);
    lena(true);
    await user.click(await screen.findByRole('button', { name: 'Edit house' }, WAIT));
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });
});

describe('From rooms moved by keys to a speaker', { timeout: 30_000 }, () => {
  // Verifies: FR-ROOM-012, FR-SPKR-009 (what keys moved is saved before a finger takes a speaker)
  it('saves the moved room before a speaker is picked', async () => {
    planKitchen(100);
    const { user, choose, finger, container } = await edit();
    await isLive();
    await choose('Kitchen');
    await waitFor(() => expect(container.querySelector(`[data-speaker-grip="${kitchenSpeaker}"]`)).not.toBeNull(), WAIT);
    within(screen.getByRole('list', { name: 'Rooms on this floor' })).getByRole('button', { name: 'Kitchen' }).focus();
    await user.keyboard('{ArrowDown}{ArrowDown}');
    expect(patches()).toHaveLength(0);
    // The focus stays on the row, so nothing but the finger saves it.
    fireEvent.pointerDown(container.querySelector(`[data-speaker-grip="${kitchenSpeaker}"]`)!, { pointerId: 1, button: 0, isPrimary: true, clientX: 0, clientY: 0 });
    finger('pointerMove', 1, 1);
    await waitFor(() => expect(patches().map(({ body }) => body.places?.[0]?.roomId)).toEqual([kitchenRoom]), WAIT);
  });

  // Verifies: FR-ROOM-010 (a plan that was just made is not overwritten before it is read)
  it('has no wall to take while the new plan of the room is on its way', async () => {
    arrangeGround();
    const { choose, container } = await edit();
    await isLive();
    await choose('Kitchen');
    expect(container.querySelector('[data-handle]')).not.toBeNull();
    server.use(http.get(`*/api/v1/rooms/${kitchenRoom}/plan`, async () => {
      await delay(1500);
    }));
    newPlan(400, 300);
    await waitFor(() => expect(container.querySelector('[data-handle]')).toBeNull(), WAIT);
    await waitFor(() => expect(container.querySelector('[data-handle]')).not.toBeNull(), WAIT);
    expect(drawn(kitchenRoom)).toMatchObject({ width: 4, depth: 3 });
    expect(patches()).toHaveLength(0);
  });

  // Verifies: FR-ROOM-010 (a wall in the hand does not overwrite a plan someone else makes meanwhile)
  it('stores nothing of a wall whose room gets a plan that is not read yet', async () => {
    arrangeGround();
    const { choose, pull, finger } = await edit();
    await isLive();
    await choose('Kitchen');
    server.use(http.get(`*/api/v1/rooms/${kitchenRoom}/plan`, async () => {
      await delay(3000);
    }));
    pull(RIGHT, 1, 0, false);
    newPlan(400, 300);
    expect(await screen.findByText('Someone else changed the size of Kitchen.', undefined, WAIT)).toBeInTheDocument();
    finger('pointerUp', 1, 0);
    await rest();
    expect(patches()).toHaveLength(0);
  });

  // Verifies: FR-ROOM-010 (a change that is stored does not lose the new plan of another room)
  it('reads a new plan again whose read a stored change has overtaken', async () => {
    arrangeGround();
    const { choose, pull } = await edit();
    await isLive();
    await choose('Living room');
    // The answer to the wall comes after the read its own event has started, and before that ends: no event asks again.
    const handlers = [...server.listHandlers()] as RequestHandler[];
    server.use(
      http.get(`*/api/v1/rooms/${kitchenRoom}/plan`, async () => {
        await delay(1200);
      }),
      http.patch('*/api/v1/house/places', async ({ request }) => {
        const answer = await getResponse(handlers, request);
        await delay(900);
        return answer!;
      }),
    );
    newPlan(450, 330);
    await rest();
    pull(RIGHT, 1, 0);
    await waitFor(() => expect(patches()).toHaveLength(1), WAIT);
    await waitFor(() => expect(drawn(kitchenRoom)).toMatchObject({ width: 4.5, depth: 3.3 }), WAIT);
  });

  // Verifies: FR-ROOM-010 (Exact size opens with the size that is stored, also when that is still on its way)
  it('opens Exact size once the new plan of the room is read', async () => {
    arrangeGround();
    const { user, choose } = await edit();
    await isLive();
    await choose('Kitchen');
    server.use(http.get(`*/api/v1/rooms/${kitchenRoom}/plan`, async () => {
      await delay(1500);
    }));
    newPlan(450, 330);
    await rest();
    await user.click(screen.getByRole('button', { name: 'Exact size' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    const dialog = await screen.findByRole('alertdialog', { name: 'Change size of the plan' }, WAIT);
    expect(within(dialog).getByRole('textbox', { name: 'Width in metres' })).toHaveValue('4.5');
  });

  // Verifies: FR-ROOM-010 (a dialog that waits does not open for a room that is not chosen any more)
  it('forgets Exact size when another room is chosen before the plan is read', async () => {
    arrangeGround();
    const { user, choose } = await edit();
    await isLive();
    await choose('Kitchen');
    server.use(http.get(`*/api/v1/rooms/${kitchenRoom}/plan`, async () => {
      await delay(1500);
    }));
    newPlan(450, 330);
    await rest();
    await user.click(screen.getByRole('button', { name: 'Exact size' }));
    await choose('Living room');
    await waitFor(() => expect(drawn(kitchenRoom).width).toBe(4.5), WAIT);
    await choose('Kitchen');
    await rest();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  // Verifies: FR-ROOM-010, NFR-APP-002 (a size that is not saved is said, and the focus stays in the page)
  it('says that a typed size was not saved when the new plan cannot be read', async () => {
    arrangeGround();
    const { user, choose } = await edit();
    await isLive();
    await choose('Kitchen');
    await user.click(screen.getByRole('button', { name: 'Exact size' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Create plan for Kitchen' }, WAIT);
    server.use(http.get(`*/api/v1/rooms/${kitchenRoom}/plan`, () => createErrorResponse('internal_error')));
    newPlan(450, 330);
    await waitFor(() => expect(screen.queryByText('Exact size')).toBeNull(), WAIT);
    for (const field of within(dialog).getAllByRole('textbox')) await user.type(field, '2');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('The size of Kitchen cannot be read, so it stays as it is.', undefined, WAIT)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('heading', { level: 1 })).toHaveFocus(), WAIT);
    expect(patches()).toHaveLength(0);
  });

  // Verifies: FR-ROOM-010 (a size typed before someone else made the plan does not overwrite it unseen)
  it('opens Exact size again when the room got a plan meanwhile', async () => {
    arrangeGround();
    const { user, choose } = await edit();
    await isLive();
    await choose('Kitchen');
    server.use(http.get(`*/api/v1/rooms/${kitchenRoom}/plan`, async () => {
      await delay(2500);
    }));
    await user.click(screen.getByRole('button', { name: 'Exact size' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Create plan for Kitchen' }, WAIT);
    newPlan(450, 330);
    await rest();
    for (const field of within(dialog).getAllByRole('textbox')) await user.type(field, '2');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    const again = await screen.findByRole('alertdialog', { name: 'Change size of the plan' }, WAIT);
    expect(within(again).getByRole('textbox', { name: 'Width in metres' })).toHaveValue('4.5');
    expect(patches()).toHaveLength(0);
  });
});
