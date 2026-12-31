import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { callApi, noClient, type Room, type RoomPlan, type Speaker } from '../../api';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource, type Resource } from '../../hooks/useResource';
import { useSession } from '../../session/SessionContext';
import type { HomePlaces } from '../rooms/useHomePlaces';
import { roomsOnFloor } from '../shared/useFloors';
import type { HouseLevel, HouseModel, HouseSpeaker } from './HouseView';
import { around, boxAround, clamp, DEFAULT_ROOM, drawnSize, facing, packRooms, spotInRoom, tidyRow } from './packing';

export type Plans = ReadonlyMap<string, RoomPlan>;

/** A floor as its list has it, the lowest first. */
export interface HouseFloor {
  readonly id: string;
  readonly name: string;
}

type RoomOfHouse = Pick<Room, 'id' | 'members' | 'floorId' | 'place'>;
type LevelRead = Omit<HouseLevel, 'base'>;

/** The levels stand this far apart: enough to see between them, for the deepest of them too. */
const levelHeight = (levels: readonly LevelRead[]) => clamp(0.35 * Math.max(...levels.map(({ ground }) => ground.depth)), 3.2, 5.5);

/**
 * The house as a stack: the floors in their order, the lowest first, and below them what stands on none of them, so that
 * nothing is lost. That level is left out when it is empty, unless there are no floors.
 */
export function houseModel(floors: readonly HouseFloor[], rooms: readonly RoomOfHouse[], outside: readonly Pick<Speaker, 'id'>[], plans: Plans): HouseModel {
  const roomsOn = roomsOnFloor(floors, rooms);
  const lost = roomsOn(null);
  const levels = floors.map(({ id }) => levelOf(id, roomsOn(id), [], plans));
  if (floors.length === 0 || lost.length + outside.length > 0) levels.unshift(levelOf(null, lost, outside, plans));
  const stacked = onOneGround(levels, new Set(rooms.flatMap(({ id, place }) => (place ? [id] : []))));
  const height = levelHeight(stacked);
  return { levels: stacked.map((level, index) => ({ ...level, base: index * height })) };
}

/**
 * Every level on the same ground, exactly above each other wherever its rooms stand: it reaches around the rooms of all
 * of them. An arranged room keeps its place, and a level nobody arranged goes to where the arranged ones are.
 */
function onOneGround(levels: readonly LevelRead[], arranged: ReadonlySet<string>): readonly LevelRead[] {
  const box = ({ ground }: LevelRead) => boxAround(ground, ground);
  const isFixed = ({ rooms }: LevelRead) => rooms.some(({ id }) => arranged.has(id));
  const fixed = levels.filter(isFixed).map(box);
  const goal = fixed.length > 0 ? fixed.reduce(around) : null;
  const placed = levels.map((level) => {
    if (!goal || isFixed(level)) return level;
    const { left, right, top, bottom } = box(level);
    const [x, z] = [clamp(0, goal.left - left, goal.right - right), clamp(0, goal.top - top, goal.bottom - bottom)];
    const moved = <T extends { readonly x: number; readonly z: number }>(thing: T): T => ({ ...thing, x: thing.x + x, z: thing.z + z });
    return { ...level, rooms: level.rooms.map(moved), speakers: level.speakers.map(moved), ground: moved(level.ground) };
  });
  const { left, right, top, bottom } = placed.map(box).reduce(around);
  const ground = { x: (left + right) / 2, z: (top + bottom) / 2, width: right - left, depth: bottom - top };
  return placed.map((level) => ({ ...level, ground }));
}

/** A level around its rooms, and in front of them the speakers without a room. */
function levelOf(floorId: string | null, rooms: readonly RoomOfHouse[], outside: readonly Pick<Speaker, 'id'>[], plans: Plans): LevelRead {
  const packed = packRooms(rooms.map(({ id, place }) => ({ id, ...drawnSize(plans.get(id)), place: place && { x: place.x / 100, z: place.z / 100 } })));
  const speakers = rooms.flatMap((room, index): HouseSpeaker[] => {
    const at = packed.rooms[index]!;
    const plan = plans.get(room.id);
    const placed = new Map(plan?.positions.map((position) => [position.speakerId, position]));
    const waiting = room.members.filter(({ id }) => !placed.has(id));
    const row = tidyRow(waiting.length, at);
    return room.members.map(({ id }) => {
      const position = placed.get(id);
      const spot = plan && position ? spotInRoom(position, plan, at) : row[waiting.findIndex((other) => other.id === id)]!;
      return { id, roomId: room.id, x: at.x + spot.x, z: at.z + spot.z, turn: facing(spot) };
    });
  });
  const edge = 0.5;
  const width = Math.max(packed.width, 4.5);
  // Outside each has its name below it, so they stand further apart.
  const step = 1.5;
  const perRow = Math.max(1, Math.floor(width / step));
  const rows = Math.ceil(outside.length / perRow);
  const front = packed.z + packed.depth / 2;
  outside.forEach(({ id }, index) => {
    const row = Math.floor(index / perRow);
    const inRow = Math.min(perRow, outside.length - row * perRow);
    speakers.push({ id, roomId: null, x: packed.x + ((index % perRow) - (inRow - 1) / 2) * step, z: front + 1 + row * 1.3, turn: 0 });
  });
  const more = rows * 1.3;
  // A floor without rooms is a plate as deep as one.
  // Also a house with nothing in it has a floor to draw its first room on.
  const depth = rooms.length === 0 && (floorId !== null || outside.length === 0) ? DEFAULT_ROOM.depth : packed.depth;
  return {
    id: floorId,
    rooms: packed.rooms,
    speakers,
    ground: { x: packed.x, z: packed.z + more / 2 + 0.12, width: width + 2 * edge, depth: depth + 2 * edge + 0.24 + more },
  };
}

/**
 * The plans of the rooms that have one; a plan that cannot be read leaves its room in the usual size. `failed` names
 * the rooms whose plan was asked for and did not come, which is not the same as one that was not asked for yet.
 */
export function usePlans(rooms: readonly Room[]): Resource<Plans> & { readonly failed: ReadonlySet<string> } {
  const { api } = useSession();
  const ids = useMemo(() => rooms.filter(({ hasPlan }) => hasPlan).map(({ id }) => id), [rooms]);
  const [failed, setFailed] = useState<ReadonlySet<string>>(new Set());
  const isReading = useRef(false);
  const plans = useResource<Plans>(async (signal) => {
    if (!api) return noClient();
    isReading.current = true;
    const answers = await Promise.all(
      ids.map((roomId) => callApi(() => api.client.GET('/rooms/{roomId}/plan', { params: { path: { roomId } }, signal }))),
    );
    const read = new Map(answers.flatMap((answer, index) => (answer.ok ? [[ids[index]!, answer.data] as const] : [])));
    if (!signal.aborted) {
      isReading.current = false;
      setFailed(new Set(ids.filter((id) => !read.has(id))));
    }
    return { ok: true, status: 200, data: read };
  });
  const { refresh, setData: put } = plans;
  // What is put in drops a read on its way, which may be the only one for the plan of another room.
  const setData = useCallback((data: Plans) => {
    put(data);
    if (isReading.current) void refresh();
  }, [put, refresh]);
  const key = ids.join();
  const readFor = useRef(key);
  useEffect(() => {
    if (readFor.current === key) return;
    readFor.current = key;
    void refresh();
  }, [key, refresh]);
  useLiveRead({ resourceTypes: ['roomPlan', 'rights'], read: refresh });
  return { ...plans, setData, failed };
}

export interface House {
  readonly speakers: readonly Speaker[];
  /** The speakers without a room this user is shown. */
  readonly outside: readonly Speaker[];
  /** Null until the plans are known: rooms that change their size under one's eyes are no house. */
  readonly model: HouseModel | null;
}

/** The floors and the rooms once their lists were read, with the plans that belong to them. */
export function useHouse(floors: readonly HouseFloor[], rooms: readonly Room[], speakerState: HomePlaces['speakers']['state'], plans: Plans | null): House {
  const speakers = useMemo(() => (speakerState.status === 'ready' ? speakerState.data : []), [speakerState]);
  const outside = useMemo(() => {
    const inRooms = new Set(rooms.flatMap(({ members }) => members.map(({ id }) => id)));
    return speakers.filter(({ id }) => !inRooms.has(id));
  }, [rooms, speakers]);
  const isRead = plans !== null && speakerState.status !== 'loading';
  // By value: a new song reads the rooms again, but moves no wall.
  const key = isRead ? JSON.stringify(houseModel(floors, rooms, outside, plans)) : null;
  const model = useMemo(() => (key === null ? null : (JSON.parse(key) as HouseModel)), [key]);
  return { speakers, outside, model };
}
