import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { delay, http } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createErrorResponse } from '../../mock/routes/common';
import { MOCK_FLOORS, MOCK_IDS } from '../../mock/scenarios';
import { latestLocation, mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { HousePage } from '.';
import { DWELL_MS } from './FloorSwitch';
import type * as Views from './HouseView';

/** What lies under every point of the picture; jsdom draws nothing. */
const picture = vi.hoisted(() => ({ hit: null as unknown }));
vi.mock('./HouseView', async (original) => {
  const none = () => undefined;
  class HouseView {
    hit = () => picture.hit;
    dispose = none;
    setStage = none;
    setLevel = none;
    setModel = none;
    choose = none;
    setStill = none;
    setSounding = none;
    setLook = none;
    setScheme = none;
  }
  return { ...(await original<typeof Views>()), HouseView };
});

const { server, store, controls } = mockServerLifecycle('floors');
const { basement, ground, upstairs } = MOCK_FLOORS;

const open = (query = '') => renderPage(`/house${query}`, { '/house': <HousePage /> }, { track: true, shellLiveViews: true });
const isLive = () => waitFor(() => expect(controls.getStreamObservation().total).toBe(1), WAIT);
const floors = () => screen.findByRole('radiogroup', { name: 'Floors' }, WAIT);
const entries = async () => within(await floors()).getAllByRole('radio').map((entry) => entry.getAttribute('aria-label'));
const current = async () => within(await floors()).getByRole<HTMLInputElement>('radio', { checked: true }).value;

beforeEach(() => {
  picture.hit = null;
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    disconnect() {}
  });
  HTMLElement.prototype.setPointerCapture = () => undefined;
  return () => vi.unstubAllGlobals();
});

describe('The floors of the house', { timeout: 30_000 }, () => {
  // Verifies: FR-APP-018, NFR-APP-002 (the floor with music first; the arrow up goes up; the floor stays in the address)
  it('opens where music plays and goes from floor to floor by keyboard', async () => {
    const user = userEvent.setup();
    open('?floor=gone');
    expect(await entries()).toEqual(['Upstairs', 'Ground floor, music plays here', 'Basement', 'Without a floor']);
    expect(await current()).toBe(ground.id);
    within(await floors()).getByRole('radio', { checked: true }).focus();
    await user.keyboard('{ArrowUp}');
    expect(await current()).toBe(upstairs.id);
    expect(latestLocation().search).toBe(`?floor=${upstairs.id}`);
    await user.keyboard('{ArrowDown}{ArrowDown}');
    expect(latestLocation().search).toBe(`?floor=${basement.id}`);
    expect(screen.getByText('This floor has no rooms yet.')).toBeInTheDocument();
    await user.keyboard('{ArrowDown}');
    expect(latestLocation().search).toBe('?floor=none');
  });

  // Verifies: FR-APP-018 (an open room wins over the floor, and the picture stays on its floor when it closes)
  it('shows the floor of an open room and stays there', async () => {
    const user = userEvent.setup();
    open(`?room=${MOCK_IDS.studyRoom}`);
    expect(await current()).toBe(upstairs.id);
    await user.click(await screen.findByRole('button', { name: 'Back to the whole house' }, WAIT));
    expect(await current()).toBe(upstairs.id);
    expect(latestLocation().search).toBe(`?floor=${upstairs.id}`);
  });

  // Verifies: FR-APP-018 (music that starts elsewhere moves nobody)
  it('stays where it opened when music starts on another floor', async () => {
    store.playback.sessions.splice(0);
    store.permissions.findRoom(MOCK_IDS.atticRoom)!.floorId = upstairs.id;
    open();
    expect(await current()).toBe(ground.id);
    await isLive();
    act(() => void controls.startRoomPlayback(MOCK_IDS.atticRoom));
    await waitFor(async () => expect(await entries()).toContain('Upstairs, music plays here'), WAIT);
    expect(await current()).toBe(ground.id);
  });

  /** The floor with the music has fewer rooms than the ground floor. */
  const playUpstairs = () => {
    store.permissions.findRoom(MOCK_IDS.patioRoom)!.floorId = upstairs.id;
    store.permissions.findRoom(MOCK_IDS.studyRoom)!.floorId = ground.id;
  };

  // Verifies: FR-APP-018 (music counts before the number of rooms, also when it is read last)
  it('waits for what plays before it chooses its floor', async () => {
    playUpstairs();
    server.use(http.get('*/api/v1/playback/sessions', async () => {
      await delay(1500);
    }));
    open();
    expect(await current()).toBe(upstairs.id);
    expect(await entries()).toContain('Upstairs, music plays here');
  });

  // Verifies: FR-APP-018 (floors that could not be read at first)
  it('opens where music plays once the floors can be read', async () => {
    const user = userEvent.setup();
    playUpstairs();
    server.use(http.get('*/api/v1/floors', () => createErrorResponse('internal_error'), { once: true }));
    open();
    await screen.findByRole('button', { name: /^Kitchen/ }, WAIT);
    await user.click(await screen.findByRole('button', { name: /try again|retry/i }, WAIT));
    expect(await current()).toBe(upstairs.id);
  });

  // Verifies: FR-APP-018 (a tap on a gray floor goes there)
  it('goes to the gray floor that is tapped', async () => {
    const { container } = open();
    expect(await current()).toBe(ground.id);
    picture.hit = { kind: 'floor', id: basement.id };
    const box = container.querySelector('[data-house-picture]')!;
    fireEvent.pointerDown(box, { pointerId: 1, isPrimary: true, button: 0, clientX: 300, clientY: 300 });
    fireEvent.pointerUp(box, { pointerId: 1, clientX: 300, clientY: 300 });
    expect(await current()).toBe(basement.id);
    expect(latestLocation().search).toBe(`?floor=${basement.id}`);
  });

  // Verifies: FR-APP-018 (a floor of an old address that comes back moves nobody, but can be chosen again)
  it('stays when the floor of its address is there again', async () => {
    open(`?floor=${upstairs.id}`);
    expect(await current()).toBe(upstairs.id);
    await isLive();
    const setFloors = (floorsNow: typeof store.floors) => act(() => {
      store.floors = floorsNow;
      controls.emitEvent({ type: 'resource_changed', resourceType: 'floor', resourceId: upstairs.id });
    });
    const all = store.floors;
    setFloors(all.filter(({ id }) => id !== upstairs.id));
    await waitFor(async () => expect(await current()).toBe(ground.id), WAIT);
    setFloors(all);
    await waitFor(async () => expect(await entries()).toContain('Upstairs'), WAIT);
    expect(await current()).toBe(ground.id);
    await userEvent.setup().click(within(await floors()).getByRole('radio', { name: 'Upstairs' }));
    expect(await current()).toBe(upstairs.id);
  });

  // Verifies: FR-APP-018 (only floors with a room the user sees; one level needs no switch)
  it('leaves out floors without a room to see, and the switch with a single level', async () => {
    store.reset('rooms');
    store.floors = Object.values(MOCK_FLOORS).map((floor) => ({ ...floor }));
    // Anna does not see the Living room.
    store.permissions.findRoom(MOCK_IDS.livingRoom)!.floorId = upstairs.id;
    store.permissions.findRoom(MOCK_IDS.kitchenRoom)!.floorId = ground.id;
    const { unmount } = open();
    expect(await entries()).toEqual(['Ground floor, music plays here', 'Without a floor']);
    unmount();
    store.floors = [];
    const { container } = open();
    await screen.findByRole('button', { name: /^Kitchen/ }, WAIT);
    await waitFor(() => expect(container.querySelector('[data-house-picture]')).not.toBeNull(), WAIT);
    expect(screen.queryByRole('radiogroup', { name: 'Floors' })).not.toBeInTheDocument();
  });
});

describe('Music carried to another floor', { timeout: 30_000 }, () => {
  const plate = (container: HTMLElement) => container.querySelector<HTMLElement>('[data-carries]')!;
  const carried = (container: HTMLElement) => container.querySelector('[data-carrying]');

  /** The cover of the Patio, taken from its plate; the switch lies at 0 to 100 px, and all of it is `Upstairs`. */
  async function takeCover() {
    store.permissions.findRoom(MOCK_IDS.kitchenRoom)!.floorId = upstairs.id;
    const { container } = open();
    const box = await floors();
    box.getBoundingClientRect = () => new DOMRect(0, 0, 100, 100);
    document.elementFromPoint = () => box.querySelector(`[data-level="${upstairs.id}"]`);
    await waitFor(() => expect(plate(container)).not.toBeNull(), WAIT);
    fireEvent.pointerDown(plate(container), { pointerId: 1, isPrimary: true, button: 0, clientX: 300, clientY: 300 });
    fireEvent.pointerMove(plate(container), { pointerId: 1, clientX: 340, clientY: 300 });
    expect(carried(container)).not.toBeNull();
    return container;
  }

  // Verifies: FR-APP-018, FR-PLAY-013 (held over a floor the house goes there; dropped on the switch nothing moves, on a room the music does)
  it('goes to the floor it is held over and plays in the room it is dropped on', async () => {
    const container = await takeCover();
    picture.hit = { kind: 'room', id: MOCK_IDS.kitchenRoom };
    fireEvent.pointerMove(plate(container), { pointerId: 1, clientX: 50, clientY: 50 });
    await waitFor(async () => expect(await current()).toBe(upstairs.id), WAIT);
    fireEvent.pointerUp(plate(container), { pointerId: 1, clientX: 50, clientY: 50 });
    expect(carried(container)).toBeNull();
    expect(store.playback.sessions[0]!.origin.id).toBe(MOCK_IDS.patioRoom);

    fireEvent.pointerDown(plate(container), { pointerId: 1, isPrimary: true, button: 0, clientX: 300, clientY: 300 });
    fireEvent.pointerMove(plate(container), { pointerId: 1, clientX: 340, clientY: 300 });
    picture.hit = { kind: 'floor', id: ground.id };
    fireEvent.pointerMove(plate(container), { pointerId: 1, clientX: 350, clientY: 300 });
    expect(container.querySelector('[data-target]')).toBeNull();
    picture.hit = { kind: 'room', id: MOCK_IDS.kitchenRoom };
    fireEvent.pointerUp(plate(container), { pointerId: 1, clientX: 350, clientY: 300 });
    expect(await screen.findByText('The music plays in Kitchen now.', undefined, WAIT)).toBeInTheDocument();
    expect(store.playback.sessions[0]!.origin.id).toBe(MOCK_IDS.kitchenRoom);
  });

  // Verifies: FR-APP-018 (let go on the switch too early, the house stays also later)
  it('goes nowhere after a short stop on the switch', async () => {
    const container = await takeCover();
    fireEvent.pointerMove(plate(container), { pointerId: 1, clientX: 50, clientY: 50 });
    fireEvent.pointerUp(plate(container), { pointerId: 1, clientX: 50, clientY: 50 });
    await act(() => delay(DWELL_MS + 200));
    expect(await current()).toBe(ground.id);
  });

  // Verifies: FR-PLAY-013 (only the finger that took the cover lets it go)
  it('keeps the cover when a second finger lifts from the plate', async () => {
    const container = await takeCover();
    picture.hit = { kind: 'room', id: MOCK_IDS.kitchenRoom };
    fireEvent.pointerDown(plate(container), { pointerId: 2, isPrimary: false, button: 0, clientX: 310, clientY: 300 });
    fireEvent.pointerUp(plate(container), { pointerId: 2, clientX: 310, clientY: 300 });
    fireEvent.pointerCancel(plate(container), { pointerId: 2 });
    expect(carried(container)).not.toBeNull();
    fireEvent.pointerCancel(plate(container), { pointerId: 1 });
    expect(carried(container)).toBeNull();
    expect(store.playback.sessions[0]!.origin.id).toBe(MOCK_IDS.patioRoom);
  });

  // Verifies: FR-APP-018, FR-PLAY-013 (nothing stays on the screen, and no later move takes it up again)
  it('lets go when the playback ends on the way', async () => {
    const container = await takeCover();
    const held = plate(container);
    await isLive();
    act(() => void controls.stopRoomPlayback(MOCK_IDS.patioRoom));
    await waitFor(() => expect(carried(container)).toBeNull(), WAIT);
    fireEvent.pointerMove(held, { pointerId: 1, clientX: 50, clientY: 50 });
    fireEvent.pointerUp(held, { pointerId: 1, clientX: 50, clientY: 50 });
    expect(carried(container)).toBeNull();
    expect(await current()).toBe(ground.id);
  });
});
