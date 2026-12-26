import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { EntitySymbol } from '../api';
import { HouseholdProvider, useOriginEntity, usePlaceIds } from './Household';
import { usePlaceFigure, usePlaceLight } from './light';
import { placeColourLight, placeFigure } from './light/placeColour';

type Items = { id: string; symbol?: EntitySymbol | null }[];
const lists: { rooms: Items; groups: Items; fail: readonly string[] } = { rooms: [], groups: [], fail: [] };

vi.mock('../session/SessionContext', () => ({
  useSession: () => ({
    api: {
      client: {
        GET: async (path: string) => {
          if (path !== '/rooms') await gate.groups;
          return (
            lists.fail.includes(path)
              ? { response: { ok: false, status: 500 }, error: { code: 'internal' } }
              : {
                  response: { ok: true, status: 200 },
                  data: { items: path === '/rooms' ? lists.rooms : lists.groups },
                }
          );
        },
      },
    },
  }),
}));

const gate: { groups: Promise<void> } = { groups: Promise.resolve() };
const liveReads: { resourceTypes: readonly string[]; read: () => Promise<unknown> }[] = [];
vi.mock('../hooks/useLiveRead', () => ({
  useLiveRead: (options: { resourceTypes: readonly string[]; read: () => Promise<unknown> }) => {
    liveReads.push(options);
    return { failure: null, retry: undefined };
  },
}));

const usePlaces = () => ({
  ids: usePlaceIds(),
  room: useOriginEntity({ kind: 'room', id: 'room-b' }, 'Bath'),
  speaker: useOriginEntity({ kind: 'speaker', id: 'room-b' }, 'Shelf'),
});

beforeEach(() => {
  lists.rooms = [{ id: 'room-b', symbol: 'bath' }, { id: 'room-a' }];
  lists.groups = [{ id: 'group-a' }];
  lists.fail = [];
  gate.groups = Promise.resolve();
  liveReads.length = 0;
});
afterEach(cleanup);

describe('HouseholdProvider', () => {
  // Verifies: FR-APP-016
  it('lists the rooms and speaker groups with their symbols, and follows a live change', async () => {
    const { result } = renderHook(usePlaces, { wrapper: HouseholdProvider });
    expect(result.current).toEqual({ ids: null, room: { name: 'Bath', symbol: undefined }, speaker: undefined });
    await waitFor(() => expect(result.current.ids).toEqual(['group-a', 'room-a', 'room-b']));
    expect(result.current.room).toEqual({ name: 'Bath', symbol: 'bath' });
    expect(result.current.speaker).toBeUndefined();

    // The same places again keep the same list, so no light is computed anew.
    const before = result.current.ids;
    const rooms = liveReads.find(({ resourceTypes }) => resourceTypes.includes('room'));
    lists.rooms = [...lists.rooms];
    await act(async () => void (await rooms?.read()));
    expect(result.current.ids).toBe(before);
    lists.rooms = [...lists.rooms, { id: 'room-c' }];
    await act(async () => void (await rooms?.read()));
    await waitFor(() => expect(result.current.ids).toContain('room-c'));
  });

  // Verifies: FR-APP-016
  it('gives a room without a cover one colour and figure, not another one when the groups arrive after the rooms', async () => {
    let release = () => {};
    gate.groups = new Promise((resolve) => (release = resolve));
    // Groups that sort before the rooms take their colours first.
    lists.groups = Array.from({ length: 12 }, (_, i) => ({ id: `group-${i}` }));
    const all = [...lists.groups, ...lists.rooms].map(({ id }) => id);
    const changed = lists.rooms.find(({ id }) => placeColourLight(id, all) !== placeColourLight(id, ['room-a', 'room-b']));
    expect(changed).toBeDefined();
    const seen = new Set<unknown>();
    const { result } = renderHook(
      () => {
        const { light } = usePlaceLight(changed?.id ?? '', { coverUrl: null });
        if (light) seen.add(light);
        return { light, figure: usePlaceFigure(changed?.id), room: useOriginEntity({ kind: 'room', id: 'room-b' }, 'Bath') };
      },
      { wrapper: HouseholdProvider },
    );
    await waitFor(() => expect(result.current.room?.symbol).toBe('bath'));
    expect(result.current.light).toBeNull();
    expect(result.current.figure).toBeNull();
    await act(async () => release());
    await waitFor(() => expect(result.current.light).not.toBeNull());
    expect([...seen]).toEqual([placeColourLight(changed?.id ?? '', all)]);
    expect(result.current.figure).toBe(placeFigure(changed?.id ?? '', all));
  });

  // Verifies: FR-APP-016
  it('stays empty when the lists cannot be read', async () => {
    lists.fail = ['/rooms', '/speaker-groups'];
    const { result } = renderHook(usePlaces, { wrapper: HouseholdProvider });
    await act(async () => {
      await Promise.resolve();
    });
    expect(result.current.ids).toEqual([]);
  });

  // Verifies: FR-APP-016
  it.each([
    ['/speaker-groups', 'room-b', ['room-a', 'room-b']],
    ['/rooms', 'group-a', ['group-a']],
  ])('gives a playing place its colour from the other list when %s fails', async (failed, id, listed) => {
    lists.fail = [failed];
    const { result } = renderHook(() => usePlaceLight(id, { coverUrl: null }).light, { wrapper: HouseholdProvider });
    await waitFor(() => expect(result.current).toEqual(placeColourLight(id, listed)));
  });
});
