import { callApi, noClient, type Room, type Schemas } from '../../api';
import { useLiveRead, type LiveRead } from '../../hooks/useLiveRead';
import { useResource, type Resource } from '../../hooks/useResource';
import { useSession } from '../../session/SessionContext';

export type Floor = Schemas['Floor'];

const NONE: readonly Floor[] = [];

export interface Floors extends Resource<readonly Floor[]> {
  /** The lowest first; empty until they are read, and when they cannot be. */
  readonly floors: readonly Floor[];
  /** A silent re-read failed; the floors shown may be old. */
  readonly stale: LiveRead;
}

/** The floors of the house (listFloors), kept current. */
export function useFloors(): Floors {
  const { api } = useSession();
  const resource = useResource<readonly Floor[]>(async (signal) => {
    if (!api) return noClient();
    const result = await callApi(() => api.client.GET('/floors', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  const stale = useLiveRead({ resourceTypes: ['floor'], read: resource.refresh });
  return { ...resource, floors: resource.state.status === 'ready' ? resource.state.data : NONE, stale };
}

export interface FloorRooms {
  /** Null: the rooms without a floor. */
  readonly floor: Floor | null;
  readonly rooms: readonly Room[];
}

/** Gives the rooms of a floor; null: those without one, and those of a floor that is not known. */
export function roomsOnFloor<TRoom extends Pick<Room, 'floorId'>>(floors: readonly Pick<Floor, 'id'>[], rooms: readonly TRoom[]): (floorId: string | null) => readonly TRoom[] {
  const known = new Set(floors.map(({ id }) => id));
  return (floorId) => rooms.filter((room) => (room.floorId && known.has(room.floorId) ? room.floorId : null) === floorId);
}

/** The rooms floor by floor as they lie in the house, the highest first and those without a floor last. */
export function roomsByFloor(floors: readonly Floor[], rooms: readonly Room[]): readonly FloorRooms[] {
  const on = roomsOnFloor(floors, rooms);
  return [...floors.map((floor) => ({ floor, rooms: on(floor.id) })).reverse(), { floor: null, rooms: on(null) }];
}
