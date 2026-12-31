import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { delay, getResponse, http, HttpResponse, type RequestHandler } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { PlaybackSession, Room } from '../../api';
import { createErrorResponse } from '../../mock/routes/common';
import { MOCK_FLOORS, MOCK_IDS } from '../../mock/scenarios';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { HousePage } from '.';
import type * as Views from './HouseView';

/** jsdom draws nothing. */
vi.mock('./HouseView', async (original) => {
  const none = () => undefined;
  class HouseView {
    hit = () => null;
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

// The scenario `floors`: the Patio plays a file, and the Kitchen and the Living room share its floor.
const { server, store, controls } = mockServerLifecycle('floors');
const { ground } = MOCK_FLOORS;
const { kitchenRoom, livingRoom, patioRoom, studyRoom, atticRoom } = MOCK_IDS;

const open = (room: string = patioRoom) =>
  renderPage(`/house?room=${room}`, { '/house': <HousePage />, '/rooms/:roomId': <h1>The room page</h1> }, { shellLiveViews: true });
const isLive = () => waitFor(() => expect(controls.getStreamObservation().total).toBe(1), WAIT);
const action = () => screen.findByRole('button', { name: 'Whole floor: play the music there too' }, WAIT);
const patio = () => store.playback.sessions.find(({ origin }) => origin.id === patioRoom)!;
/** The names of the speakers in the Patio's playback. */
const playing = () => patio().members.map(({ speaker }) => speaker.name).sort();
const toast = async (title: string) => (await screen.findByText(title, undefined, WAIT)).parentElement!;
const admin = () => store.resolveCaller()!.account;
const floorOf = (room: string, floorId: string | null) => (store.permissions.findRoom(room)!.floorId = floorId);

/** The requests to add a place, as they go out. */
function additions() {
  const sent: { readonly id: string; readonly takeOver: boolean }[] = [];
  server.events.on('request:start', ({ request }) => {
    if (request.method === 'POST' && request.url.endsWith('/targets')) {
      void request.clone().json().then((body: { target: { id: string }; takeOver: boolean }) => sent.push({ id: body.target.id, takeOver: body.takeOver }));
    }
  });
  return sent;
}

/** Answers the addition of one room in another way; the others go to the mock. */
function onAdding(room: string, answer: () => Response | undefined | Promise<Response | undefined>) {
  server.use(http.post('*/api/v1/playback/sessions/:sessionId/targets', async ({ request }) => {
    const { target } = (await request.clone().json()) as { target: { id: string } };
    return target.id === room ? answer() : undefined;
  }));
}

beforeEach(() => {
  server.events.removeAllListeners();
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    disconnect() {}
  });
  return () => vi.unstubAllGlobals();
});

describe('Play on the whole floor', { timeout: 30_000 }, () => {
  // Verifies: FR-APP-018, FR-PLAY-013 (every other room of the floor joins, then the offer is gone)
  it('adds the other rooms of the floor and says where it plays', async () => {
    const user = userEvent.setup();
    const sent = additions();
    open();
    await user.click(await action());
    expect(await screen.findByText('The music plays in Patio, Kitchen and Living room now.', undefined, WAIT)).toBeInTheDocument();
    expect(playing()).toEqual(['Deck', 'Kitchen', 'Living room right']);
    expect(sent).toEqual([{ id: kitchenRoom, takeOver: false }, { id: livingRoom, takeOver: false }]);
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Whole floor: play the music there too' })).not.toBeInTheDocument(), WAIT);
    expect(screen.getByRole('heading', { level: 2, name: 'Patio' })).toHaveFocus();
  });

  // Verifies: FR-APP-018, FR-PLAY-013 (other music ends only after a confirmation)
  it.each([
    { answer: 'Take along', members: ['Deck', 'Kitchen', 'Living room right'], others: 0, title: 'The music plays in Patio, Kitchen and Living room now.', note: null },
    { answer: 'Leave out', members: ['Deck', 'Kitchen'], others: 1, title: 'The music plays in Patio and Kitchen now.', note: 'Left out, something else plays there: Living room.' },
    { answer: 'Cancel', members: ['Deck'], others: 1, title: null, note: null },
  ])('asks once about a busy room and follows "$answer"', async ({ answer, members, others, title, note }) => {
    const user = userEvent.setup();
    controls.startRoomPlayback(livingRoom);
    const sent = additions();
    open();
    await user.click(await action());
    const dialog = await screen.findByRole('alertdialog', { name: 'Play on the whole floor?' }, WAIT);
    expect(dialog).toHaveAccessibleDescription('Living room plays something else. Taken along, that stops there.');
    expect(sent).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: answer }));
    if (title === null) {
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
      expect(sent).toEqual([]);
    } else {
      const told = await toast(title);
      if (note) expect(told).toHaveTextContent(note);
    }
    expect(playing()).toEqual(members);
    expect(store.playback.sessions.filter(({ origin, lifecycle }) => origin.id === livingRoom && lifecycle === 'active')).toHaveLength(others);
  });

  // Verifies: NFR-APP-002, FR-APP-018 (the button may go while its question is open)
  it('keeps the focus in the room when the music ended while it asked', async () => {
    const user = userEvent.setup();
    controls.startRoomPlayback(livingRoom);
    open();
    await isLive();
    await user.click(await action());
    const dialog = await screen.findByRole('alertdialog', undefined, WAIT);
    act(() => void controls.mutateAndEmit(() => store.playback.stop(patio()), { type: 'resource_changed', resourceType: 'playbackSession', resourceId: patio().id }));
    await waitFor(() => expect(screen.queryByText('Whole floor')).not.toBeInTheDocument(), WAIT);
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.getByRole('heading', { level: 2, name: 'Patio' })).toHaveFocus(), WAIT);
  });

  // Verifies: FR-APP-018 (only rooms of the floor get the music)
  it('leaves a room alone that left the floor while it asked', async () => {
    const user = userEvent.setup();
    controls.startRoomPlayback(livingRoom);
    open();
    await isLive();
    await user.click(await action());
    const dialog = await screen.findByRole('alertdialog', undefined, WAIT);
    act(() => void controls.mutateAndEmit(() => floorOf(livingRoom, MOCK_FLOORS.upstairs.id), { type: 'resource_changed', resourceType: 'room', resourceId: livingRoom }));
    await act(() => new Promise<void>((resolve) => setTimeout(resolve, 800)));
    await user.click(within(dialog).getByRole('button', { name: 'Take along' }));
    await toast('The music plays in Patio and Kitchen now.');
    expect(playing()).toEqual(['Deck', 'Kitchen']);
  });

  // Verifies: FR-APP-018 (rooms that cannot take the music are left out and named)
  it('names the rooms without a right or a speaker online, and counts those that have it already', async () => {
    const user = userEvent.setup();
    floorOf(studyRoom, ground.id);
    floorOf(atticRoom, ground.id);
    const handlers = [...server.listHandlers()] as RequestHandler[];
    server.use(http.get('*/api/v1/rooms', async ({ request }) => {
      const { items } = (await (await getResponse(handlers, request))!.json()) as { items: Room[] };
      return HttpResponse.json({ items: items.map((room) => (room.id === atticRoom ? { ...room, rights: { use: false, manage: false } } : room)) });
    }));
    store.playback.targets.add(admin(), patio(), { kind: 'room', id: livingRoom }, false);
    open();
    await user.click(await action());
    const told = await toast('The music plays in Patio, Living room and Kitchen now.');
    expect(told).toHaveTextContent('Left out, no speaker online: Study. Left out, you may not use: Attic.');
  });

  // Verifies: FR-APP-018 (a failure in the middle does not stop the rest)
  it('goes on after a room that fails and names it', async () => {
    const user = userEvent.setup();
    onAdding(kitchenRoom, () => createErrorResponse('audio_engine_unavailable'));
    open();
    await user.click(await action());
    const told = await toast('The music plays in Patio and Living room now.');
    expect(told).toHaveTextContent(/Kitchen was not added: /);
    expect(playing()).toEqual(['Deck', 'Living room right']);
  });

  // Verifies: FR-APP-018 (the playback ends or changes meanwhile)
  it.each([
    { what: 'ends', title: 'The playback ended, so no more rooms were added.', change: () => void store.playback.stop(patio()) },
    {
      what: 'leaves the room',
      title: 'The playback changed, so no more rooms were added.',
      change: () => void store.playback.targets.remove(patio(), { kind: 'room', id: patioRoom }),
    },
  ])('stops and says so when the playback $what', async ({ title, change }) => {
    const user = userEvent.setup();
    const sent = additions();
    onAdding(kitchenRoom, () => {
      // Gone before the next room is asked for.
      const { id } = patio();
      store.playback.targets.add(admin(), store.playback.find(id)!, { kind: 'room', id: kitchenRoom }, false);
      const answer = HttpResponse.json(structuredClone(patio()));
      change();
      return answer;
    });
    open();
    await user.click(await action());
    expect(await toast(title)).toHaveTextContent('Added before that: Kitchen.');
    expect(sent).toEqual([{ id: kitchenRoom, takeOver: false }]);
  });

  /** Changes the Patio's playback as this user reads it. */
  const readAs = (change: (session: PlaybackSession) => PlaybackSession) =>
    server.use(http.get('*/api/v1/playback/sessions', () =>
      HttpResponse.json({ items: store.playback.sessions.map((session) => change(store.playback.viewFor(admin(), session))) })));

  // Verifies: FR-APP-018, FR-AUDIO-004 (no offer where it cannot work)
  it.each([
    { why: 'Spotify plays', room: patioRoom, name: 'Patio', shows: /Stadium Lights/, arrange: () => readAs((session) => ({ ...session, source: { kind: 'spotify', displayName: 'Spotify' } })) },
    { why: 'the user may not control the music', room: patioRoom, name: 'Patio', shows: /Stadium Lights/, arrange: () => readAs((session) => ({ ...session, canControl: false })) },
    { why: 'no other room can take it', room: patioRoom, name: 'Patio', shows: /Stadium Lights/, arrange: () => [kitchenRoom, livingRoom].forEach((room) => floorOf(room, MOCK_FLOORS.upstairs.id)) },
    { why: 'the room has no floor', room: atticRoom, name: 'Attic', shows: /Bluetooth|phone/i, arrange: () => void (controls.startRoomPlayback(atticRoom), floorOf(studyRoom, null), floorOf(patioRoom, null)) },
    { why: 'the room is quiet', room: kitchenRoom, name: 'Kitchen', shows: /Kitchen/, arrange: () => undefined },
  ])('is not there when $why', async ({ room, name, shows, arrange }) => {
    arrange();
    open(room);
    await screen.findByRole('link', { name: `Open ${name}` }, WAIT);
    await isLive();
    // What plays there is read.
    await screen.findAllByText(shows, undefined, WAIT);
    expect(screen.queryByRole('button', { name: 'Whole floor: play the music there too' })).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-018 (the button shows the run, takes no second press, and the result is told after the page is left)
  it('runs once and tells the result on another page', async () => {
    const user = userEvent.setup();
    const sent = additions();
    onAdding(kitchenRoom, async () => {
      await delay(800);
      return undefined;
    });
    open();
    const button = await action();
    await user.click(button);
    expect(button).toHaveAttribute('aria-busy', 'true');
    expect(button).toHaveAttribute('aria-disabled', 'true');
    await user.click(button);
    await user.click(screen.getByRole('link', { name: 'Open Patio' }));
    expect(screen.getByRole('heading', { name: 'The room page' })).toBeInTheDocument();
    expect(await screen.findByText('The music plays in Patio, Kitchen and Living room now.', undefined, WAIT)).toBeInTheDocument();
    expect(sent.map(({ id }) => id)).toEqual([kitchenRoom, livingRoom]);
  });
});
