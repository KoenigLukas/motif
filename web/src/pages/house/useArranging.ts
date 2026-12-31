import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, noClient, type ApiResult, type Room, type RoomPlan } from '../../api';
import { isMissingError } from '../../errors';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import type { Resource } from '../../hooks/useResource';
import { useTurns } from '../../hooks/useTurns';
import { useSession } from '../../session/SessionContext';
import type { PlanSize } from './planGeometry';
import { positionFailure } from './positionRequests';
import type { PositionSaveOutcome } from './RoomPlanPositionDialog';
import { useLateNotice } from '../shared/useLateNotice';
import type { HouseLevel } from './HouseView';
import { landing } from './snapping';
import { drawnSize } from './packing';
import { nameList } from './planUnits';
import { readPlan as readPlanOf, storePlacement, type StoredPlacement } from './placements';
import {
  floorOf, isPlacement, isSamePlacing, isSamePoint, isSameSize, isSameSpot, keptInHouse, leftBy, placeAt, positionsOf, rebased, standing, standsOn,
  withSizes, withSteps, type Change, type Placement, type PlaceChange, type Placing, type PlanSpot, type Stands, type Start, type Step,
} from './steps';
import type { Plans } from './useHouse';

const NONE: readonly never[] = [];
/** A move by keys is said once it rests. */
const SAY_LATER_MS = 500;
/** A request that failed like this fails again: an undo that met it is not offered once more. */
const FINAL = new Set<string>(['validation_failed', 'not_found']);

/** A room's size and place, as a speaker's point is counted. */
interface Geometry {
  readonly size: PlanSize;
  readonly place: Placement['place'];
}

/** A size a plan got by numbers while speakers are moved (putRoomPlan), to be taken back. */
interface Resize {
  readonly roomId: string;
  readonly name: string;
  /** The plan before it: its size, and where the speakers it cleared were. */
  readonly before: RoomPlan;
  readonly to: PlanSize;
}

export interface Arranging {
  /** The rooms as they stand once everything on its way is stored, and with the one that is carried to another floor. */
  readonly rooms: readonly Room[];
  /** The same without the one that is carried. */
  readonly settled: readonly Room[];
  /** Saves a change. Changes are sent one after the other, in their order. */
  readonly change: (step: Step) => void;
  /** Shows a change while it is still in hand: a room carried to another floor or sized, a speaker moved by keys; nothing is saved. */
  readonly preview: (change: Change | null) => void;
  /** Saves where a speaker stands, in its turn. With `isQuiet` a refusal is only answered, not told. */
  readonly place: (placement: Placement, isQuiet?: boolean) => Promise<PositionSaveOutcome>;
  /** A change of this user for this speaker is still on its way. */
  readonly waits: (speakerId: string) => boolean;
  /** Writes a size by numbers (putRoomPlan) in its turn among the changes; what it stored can be taken back. */
  readonly resize: (roomId: string, name: string, write: () => Promise<ApiResult<RoomPlan>>) => Promise<ApiResult<RoomPlan>>;
  /** Deletes a room's plan (deleteRoomPlan) in its turn among the changes; nothing of it is taken back. */
  readonly removePlan: (roomId: string, name: string, write: () => Promise<ApiResult<void>>) => Promise<ApiResult<void>>;
  /** Deletes a room (deleteRoom) behind what is still on its way; nothing of it is taken back. */
  readonly removeRoom: <T>(roomId: string, write: () => Promise<ApiResult<T>>) => Promise<ApiResult<T>>;
  /** Stores a change that is not one to take back. */
  readonly keep: (step: Step) => void;
  /** Gives a room that was just made its place and size. Undo leaves the room. */
  readonly add: (room: Room, step: Step) => void;
  /** The plans with everything on its way, and with what is in hand. */
  readonly plans: Plans | null;
  /** The same without what is in hand. */
  readonly settledPlans: Plans | null;
  /** The rooms beside a change on these levels, as they stand now. */
  readonly standsOn: (levels: readonly HouseLevel[], floorIds: readonly (string | null)[], exceptId: string) => Stands;
  readonly canUndo: boolean;
  /** Takes back the last change of this visit. */
  readonly undo: (levels: readonly HouseLevel[]) => void;
  /** Forgets what could be undone: the next visit begins. */
  readonly forget: () => void;
  /** Told to screen readers, politely. */
  readonly status: string;
  readonly say: (text: string, later?: boolean) => void;
}

/**
 * Changes where rooms stand and stores it at once (setRoomPlaces, updateRoom). The picture shows a change right away;
 * one that is refused goes back and says why. Each step of this visit can be taken back, as long as nobody else moved
 * that room meanwhile.
 */
export function useArranging(
  list: Pick<Resource<readonly Room[]>, 'setData' | 'refresh'>, rooms: readonly Room[], floorName: (id: string | null) => string,
  stored: Pick<Resource<Plans>, 'state' | 'setData' | 'refresh'>, refreshSpeakers: () => Promise<unknown>,
): Arranging {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const late = useLateNotice();
  const inTurn = useTurns();
  const [pending, setPending] = useState<readonly Change[]>(NONE);
  const [carried, setCarried] = useState<Change | null>(null);
  const [done, setDone] = useState<readonly (Change | Resize)[]>(NONE);
  const [status, setStatus] = useState('');
  const timer = useRef(0);
  const known = useRef(rooms);
  /** Where a step has left its room; null: nowhere, it was refused. */
  const reached = useRef(new WeakMap<Step, Placing | null>());
  /** Rooms whose last change failed: they may stand elsewhere than a waiting change expects, until they are read again. */
  const refused = useRef(new Set<string>());
  /** The changes that are sent or wait, in their order. */
  const waiting = useRef<Change[]>([]);
  /** Where a placement has left its speaker; a refused one is in the set, one whose answer was lost in neither. */
  const spots = useRef(new WeakMap<Placement, PlanSpot | null>());
  const unmade = useRef(new WeakSet<Placement>());
  /** By a placement that takes another back: that one. */
  const undoes = useRef(new WeakMap<Placement, Placement>());
  /** Every `stands` of this visit, for a refused place to be taken out of. */
  const allStands = useRef(new Set<Stands>());
  /** The visit of the mode: what failed of an earlier one is not offered again. */
  const visit = useRef(0);
  /** The number of the last undo, and by room the last one that a failed undo took along. */
  const undos = useRef(0);
  const broken = useRef(new Map<string, number>());
  // Before a waiting change starts, which is after the next drawing.
  useLayoutEffect(() => {
    known.current = rooms;
  }, [rooms]);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  const settled = useMemo(() => (pending.length > 0 ? withSteps(rooms, pending) : rooms), [rooms, pending]);
  const shown = useMemo(() => (carried ? withSteps(settled, [carried]) : settled), [settled, carried]);
  const read = stored.state.status === 'ready' ? stored.state.data : null;
  const settledPlans = useMemo(() => read && withSizes(read, pending), [read, pending]);
  const plans = useMemo(() => (settledPlans && carried ? withSizes(settledPlans, [carried]) : settledPlans), [settledPlans, carried]);
  const knownPlans = useRef(read);
  useLayoutEffect(() => {
    knownPlans.current = read;
  }, [read]);

  const say = useCallback((text: string, later = false) => {
    window.clearTimeout(timer.current);
    if (later) timer.current = window.setTimeout(() => setStatus(text), SAY_LATER_MS);
    else setStatus(text);
  }, []);

  function hold(answer: readonly Room[]) {
    const news = new Map(answer.map((room) => [room.id, room]));
    const had = new Set(known.current.map(({ id }) => id));
    known.current = [...known.current.map((room) => news.get(room.id) ?? room), ...answer.filter(({ id }) => !had.has(id))];
    if (late.isHere()) list.setData(known.current);
  }

  /** Writes what was stored into the plans that were read; the event of the change reads them again. */
  function holdPlans(change: (all: Plans) => Plans) {
    if (!knownPlans.current) return;
    // What still waits counts in these plans, also when the page is gone.
    knownPlans.current = change(knownPlans.current);
    if (late.isHere()) stored.setData(knownPlans.current);
  }

  const readPlan = (roomId: string) => callApi(() => api!.client.GET('/rooms/{roomId}/plan', { params: { path: { roomId } } }));

  /** A right that is gone ends the mode and its dialog with it: the refusal of a write from there is told beside them. */
  function tellForbidden(result: ApiResult<unknown>, title: (reason: string) => string) {
    if (result.ok || result.error.code !== 'forbidden') return;
    const { message, recovery } = apiErrorTexts(intl, result.error);
    late.tell({ variant: 'danger', title: title(message), ...(recovery ? { body: recovery } : {}) });
  }

  /**
   * Puts the speakers where they were before a size that is taken back, unless someone moved them since. One that this
   * user may not place stays without, and is named; the others are put back.
   */
  async function restore(roomId: string, moved: ReadonlyMap<string, PlanSpot>): Promise<NormalizedApiError | null> {
    const denied: string[] = [];
    for (const [speakerId, { x, y }] of moved) {
      const put = await callApi(() => api!.client.PUT('/rooms/{roomId}/plan/positions/{speakerId}', { params: { path: { roomId, speakerId } }, body: { x, y } }));
      // One that left the room meanwhile has no position any more.
      if (put.ok) {
        holdPlans((all) => {
          const plan = all.get(roomId);
          return plan ? new Map(all).set(roomId, { ...plan, positions: plan.positions.map((each) => (each.speakerId === speakerId ? { speakerId, x, y } : each)) }) : all;
        });
      }
      else if (put.error.code === 'forbidden') denied.push(speakerId);
      else if (!isMissingError(put.error) && put.error.status !== 409) return put.error;
    }
    if (denied.length > 0) {
      const room = known.current.find(({ id }) => id === roomId);
      const speakers = nameList(intl, denied.map((id) => room?.members.find((member) => member.id === id)?.name ?? ''));
      late.tell({ variant: 'danger', title: intl.formatMessage({ id: 'house.edit.notPutBack' }, { name: room?.name ?? '', speakers, count: denied.length }) });
      void refreshSpeakers();
      void refreshMe();
    }
    return null;
  }

  /** Which speakers to put back: those that stand where the size being taken back left them. Null: the plan cannot be read. */
  async function toRestore(step: Step): Promise<{ readonly moved: ReadonlyMap<string, PlanSpot>; readonly isSized: boolean } | { readonly error: NormalizedApiError } | 'changed'> {
    const { roomId, from, to, size } = step;
    const plan = await readPlan(roomId);
    if (!plan.ok) return { error: plan.error };
    // Room and size may be back already, from an undo that failed at the speakers: only those are left to do.
    const isSized = isSameSize(plan.data, size!.to) && isSameSpot(known.current.find(({ id }) => id === roomId)?.place, to.place);
    if (!isSized && !isSameSize(plan.data, size!.from)) return 'changed';
    const now = positionsOf(plan.data);
    const moved = new Map<string, PlanSpot>();
    const resize = (at: PlanSpot) => keptInHouse(at, size!.from, size!.to, from.place, to.place);
    for (const [speakerId, { to: before, expected }] of size!.restore ?? []) {
      const at = now.get(speakerId);
      // Only one that stands where the size left it.
      const left = isSized ? resize(expected) : expected;
      if (!at || at.x !== left.x || at.y !== left.y) continue;
      const lands = isSized ? at : resize(at);
      if (lands.x !== before.x || lands.y !== before.y) moved.set(speakerId, before);
    }
    return { moved, isSized };
  }

  const patch = (floorId: string | null, places: readonly PlaceChange[]) =>
    callApi(() => api!.client.PATCH('/house/places', { body: { floorId, places: [...places] } }));

  /** Stores a step. Null: it is done; else what keeps it from that, told already or to be told. */
  async function store(step: Step): Promise<{ readonly error?: NormalizedApiError; readonly text?: string } | null> {
    const { roomId, name } = step;
    const room = known.current.find(({ id }) => id === roomId);
    if (!room) return { text: intl.formatMessage({ id: 'house.edit.gone' }, { name }) };
    const stored = room.place ?? null;
    // Someone else moved the room since this size was made: it is sized where it stands now.
    if (step.size && !step.isNew && step.seen !== undefined && stored && !isSameSpot(stored, step.seen) && !isSameSpot(stored, step.from.place)) {
      // The step itself is changed: the list of what can be undone holds it.
      Object.assign(step, rebased(step, { from: { floorId: step.from.floorId, place: stored }, seen: stored }));
    }
    const { to } = step;
    const left = intl.formatMessage({ id: 'house.edit.left' }, { name });
    const floorId = floorOf(room);
    const isNewFloor = floorId !== to.floorId;
    if (isNewFloor) {
      if (floorId !== step.from.floorId && !refused.current.has(roomId)) return { text: left };
      // Without the room the others would be packed anew: they are stored where they stand first.
      const stay = standing(known.current, step, floorId);
      const stayed = stay.length > 0 ? await patch(floorId, stay) : null;
      if (stayed?.ok === false) return { error: stayed.error };
      if (stayed?.ok) hold(stayed.data.items);
      const moved = await callApi(() => api!.client.PATCH('/rooms/{roomId}', { params: { path: { roomId } }, body: { floorId: to.floorId } }));
      if (!moved.ok) return { error: moved.error };
      hold([moved.data]);
      reached.current.set(step, { floorId: to.floorId, place: null });
    }
    const { size } = step;
    // The speakers stay where they stand in the house only from a stored place: it is stored first where it differs.
    const at = known.current.find(({ id }) => id === roomId)!;
    if (size && !step.isNew && !isSameSpot(at.place, step.from.place)) {
      const first = await patch(to.floorId, [...standing(known.current, step, to.floorId), { roomId, place: step.from.place }]);
      if (!first.ok) return { error: first.error };
      hold(first.data.items);
    }
    const placed = await patch(to.floorId, [...standing(known.current, step, to.floorId), { roomId, place: to.place, ...(size ? { size: size.to } : {}) }]);
    if (!placed.ok) return { error: placed.error };
    hold(placed.data.items);
    if (!placed.data.items.some(({ id }) => id === roomId)) return { text: left };
    if (size) holdPlans((all) => withSizes(all, [step]));
    reached.current.set(step, to);
    return null;
  }

  /** What is told once a step is stored. */
  function saved(step: Step, isUndo: boolean): string {
    const { name, from, to, size, isNew } = step;
    if (isUndo) return intl.formatMessage({ id: 'house.edit.back' }, { name });
    if (from.floorId !== to.floorId) return intl.formatMessage({ id: 'house.edit.onFloor' }, { name, floor: floorName(to.floorId) });
    return intl.formatMessage({ id: isNew ? 'house.edit.drawn' : size ? 'house.edit.sized' : 'house.edit.saved' }, { name });
  }

  /**
   * Speakers dropped while the room showed a size that does not come, counted in the one it has: they stay where they
   * were dropped in the house. Without a stored place nothing else tells where that was.
   */
  function recount(placement: Placement, shown: Geometry, is: Geometry) {
    const { basis, place, from, to } = placement;
    if (!isSameSize(basis, shown.size) || !isSameSpot(place, shown.place) || (isSameSize(shown.size, is.size) && isSameSpot(shown.place, is.place))) return;
    const count = (at: PlanSpot | null) => at && keptInHouse(at, shown.size, is.size, shown.place, is.place);
    Object.assign(placement, { basis: is.size, place: is.place, from: count(from), to: count(to) });
  }

  /** Takes what a refused change made out of those that wait behind it. */
  function unmake(step: Step) {
    const { roomId, from, to, size } = step;
    for (const stands of allStands.current) {
      const stand = stands.get(roomId);
      if (!stand || !isSameSpot(stand.drawn, to.place)) continue;
      if (from.place) stands.set(roomId, { ...stand, drawn: from.place });
      else stands.delete(roomId);
    }
    if (step.isNew) return;
    let start: Start = { from, size: size?.from, positions: size?.positions, seen: step.seen };
    /** The room as the next dropped speaker saw it, and as it is instead. */
    let geometry = size && { shown: { size: size.to, place: to.place }, is: { size: size.from, place: from.place } };
    for (const later of waiting.current) {
      if (later === step || later.roomId !== roomId) continue;
      if (isPlacement(later)) {
        if (geometry) recount(later, geometry.shown, geometry.is);
        continue;
      }
      const shown = later.size && { size: later.size.to, place: later.to.place };
      // Each is made again from the one before; the steps themselves are changed, the list of what can be undone holds them too.
      Object.assign(later, rebased(later, start));
      start = leftBy(later, start);
      if (shown) geometry = { shown, is: { size: later.size!.to, place: later.to.place } };
    }
  }

  const finishChange = (done: Change) => {
    waiting.current = waiting.current.filter((each) => each !== done);
    setPending((all) => all.filter((each) => each !== done));
  };
  /** Back into the list of what can be undone, before the later changes of its room. */
  const offer = (again: Change | Resize, isBefore: boolean, ofVisit: number) => {
    if (visit.current !== ofVisit) return;
    setDone((all) => {
      const at = isBefore ? all.findIndex(({ roomId }) => roomId === again.roomId) : -1;
      return at < 0 ? [...all, again] : all.toSpliced(at, 0, again);
    });
  };

  /** A refused placement is taken out of what waits behind it: a later size does not carry it along. */
  function unplace(placement: Placement) {
    const { roomId, speakerId, from, to } = placement;
    /** A later drop of this speaker waits in between: sizes behind it count from that one. */
    let isPlacedAgain = false;
    for (const each of waiting.current) {
      if (each === placement || each.roomId !== roomId) continue;
      if (isPlacement(each)) {
        // Its undo keeps where it wanted the speaker: with the answer lost it may stand there, and nobody else moved it.
        if (each.speakerId !== speakerId || undoes.current.get(each) === placement) continue;
        if (isSamePoint(each.from, to)) Object.assign(each, { from });
        isPlacedAgain = true;
      } else if (each.size && !isPlacedAgain) {
        const positions = new Map(each.size.positions);
        if (from) positions.set(speakerId, from);
        else positions.delete(speakerId);
        Object.assign(each, { size: { ...each.size, positions } });
      }
    }
  }

  /** Writes a plan that was read or written; null: none. A room that got its first one says so in the list. */
  function holdPlan(roomId: string, plan: RoomPlan | null) {
    holdPlans((all) => {
      const next = new Map(all);
      if (plan) next.set(roomId, plan);
      else next.delete(roomId);
      return next;
    });
    const room = known.current.find(({ id }) => id === roomId);
    if (room && plan && !room.hasPlan) hold([{ ...room, hasPlan: true }]);
  }

  /** What a failed placement says; it reads the room, its plan and the speakers again. */
  async function failure(placement: Placement, { error, point }: Extract<StoredPlacement, { kind: 'failed' }>) {
    const { roomId, name } = placement;
    const roomName = known.current.find(({ id }) => id === roomId)?.name ?? '';
    return positionFailure(intl, error, {
      name, roomName, point,
      readAgain: async () => {
        void list.refresh();
        const read = api ? await readPlanOf(api, roomId) : null;
        void stored.refresh();
        if (read?.ok) return { ok: true, data: { room: { name: roomName }, plan: read.data, planError: null } };
        return read?.error.code === 'not_found' ? { ok: true, data: { room: { name: roomName }, plan: null, planError: null } } : { ok: false };
      },
      onForbidden: () => {
        void refreshSpeakers();
        void refreshMe();
      },
    });
  }

  function placeSpeaker(placement: Placement, isQuiet: boolean, undone?: Placement): Promise<PositionSaveOutcome> {
    waiting.current.push(placement);
    if (undone) undoes.current.set(placement, undone);
    const mine = { visit: visit.current, undo: undone ? (undos.current += 1) : 0 };
    setPending((all) => [...all, placement]);
    return inTurn(async (): Promise<PositionSaveOutcome> => {
      const { roomId, name } = placement;
      const roomName = () => known.current.find(({ id }) => id === roomId)?.name ?? '';
      const finish = () => finishChange(placement);
      if (!api || !late.isSameUser()) {
        finish();
        return { ok: true };
      }
      if (undone && mine.undo <= (broken.current.get(roomId) ?? 0)) {
        finish();
        offer(undone, true, mine.visit);
        return { ok: true };
      }
      // A refused change has told so, and there is nothing to take back.
      if (undone && unmade.current.has(undone)) {
        finish();
        return { ok: true };
      }
      const result = await storePlacement(
        { api, rooms: () => known.current, plan: (id) => knownPlans.current?.get(id), holdPlan },
        placement,
        undone && { point: spots.current.get(undone) },
      );
      if (result.kind === 'placed' || result.kind === 'same') {
        finish();
        if (result.kind === 'placed') spots.current.set(placement, result.point);
        say(undone
          ? intl.formatMessage({ id: 'house.speakers.back' }, { name })
          : result.kind === 'placed' && result.point === null
            ? intl.formatMessage({ id: 'house.speakers.cleared' }, { name, room: roomName() })
            : intl.formatMessage({ id: 'house.speakers.placed' }, { name }));
        return { ok: true };
      }
      unmade.current.add(placement);
      unplace(placement);
      finish();
      setDone((all) => all.filter((each) => each !== placement));
      if (result.kind !== 'failed') {
        const text = intl.formatMessage(
          { id: result.kind === 'changed' ? 'house.speakers.changed' : result.kind === 'left' ? 'house.speakers.gone' : 'house.speakers.noSize' },
          { name, room: roomName() },
        );
        late.tell({ variant: 'info', title: text });
        return { ok: false, message: text };
      }
      // The answer may be lost and the change stored: an undo finds out.
      if (result.error.kind === 'network' || result.error.code === 'internal_error') unmade.current.delete(placement);
      const told = await failure(placement, result);
      if (undone && !told.final && !told.blocked && result.error.code !== 'validation_failed') {
        broken.current.set(roomId, undos.current);
        offer(undone, false, mine.visit);
      }
      if (!isQuiet) {
        late.tell({ variant: 'danger', title: intl.formatMessage({ id: 'rooms.plan.failed' }, { name, reason: told.reason }), ...(told.recovery ? { body: told.recovery } : {}) });
      }
      return { ok: false, message: told.recovery ? `${told.reason} ${told.recovery}` : told.reason, details: told.details, blocked: told.blocked };
    });
  }

  /** Takes a size by numbers back: the size the plan had, and the speakers it cleared and nobody placed since. */
  function unsize(resize: Resize) {
    const { roomId, name, before, to } = resize;
    const mine = { visit: visit.current, undo: (undos.current += 1) };
    void inTurn(async () => {
      if (!api || !late.isSameUser()) return;
      if (mine.undo <= (broken.current.get(roomId) ?? 0)) return offer(resize, true, mine.visit);
      const fail = (error: NormalizedApiError) => {
        if (!FINAL.has(error.code ?? '')) {
          broken.current.set(roomId, undos.current);
          offer(resize, false, mine.visit);
        }
        const { message, recovery } = apiErrorTexts(intl, error);
        late.tell({ variant: 'danger', title: intl.formatMessage({ id: 'house.edit.notSized' }, { name, reason: message }), ...(recovery ? { body: recovery } : {}) });
        if (error.code === 'forbidden') void refreshMe();
        if (late.isHere()) void stored.refresh();
      };
      const read = await readPlan(roomId);
      if (!read.ok) return fail(read.error);
      let plan = read.data;
      // It may be back already, from an undo that failed at the speakers: only those are left to do.
      if (!isSameSize(plan, before)) {
        if (!isSameSize(plan, to)) {
          holdPlan(roomId, plan);
          late.tell({ variant: 'info', title: intl.formatMessage({ id: 'house.edit.changedSize' }, { name }) });
          return;
        }
        const put = await callApi(() => api.client.PUT('/rooms/{roomId}/plan', { params: { path: { roomId } }, body: { width: before.width, height: before.height } }));
        if (!put.ok) return fail(put.error);
        plan = put.data;
      }
      holdPlan(roomId, plan);
      const now = positionsOf(plan);
      const cleared = new Map([...positionsOf(before)].filter(([speakerId]) => !now.has(speakerId)));
      const error = await restore(roomId, cleared);
      if (error) return fail(error);
      refused.current.delete(roomId);
      say(intl.formatMessage({ id: 'house.edit.back' }, { name }));
      return undefined;
    });
  }

  function send(step: Step, undone?: Step) {
    waiting.current.push(step);
    const mine = { visit: visit.current, undo: undone ? (undos.current += 1) : 0 };
    setPending((all) => [...all, step]);
    const changed = () => {
      finishChange(step);
      late.tell({ variant: 'info', title: intl.formatMessage({ id: step.size ? 'house.edit.changedSize' : 'house.edit.changed' }, { name: step.name }) });
      return undefined;
    };
    const offerAgain = (again: Step, isBefore: boolean) => offer(again, isBefore, mine.visit);
    void inTurn(async () => {
      const finish = () => finishChange(step);
      const { roomId, name, to } = step;
      // What waited is not sent in the name of the next user of this tab.
      if (!api || !late.isSameUser()) return finish();
      // Taken back right after an undo of the same room that failed: it stays undoable, and nothing is told.
      if (undone && mine.undo <= (broken.current.get(roomId) ?? 0)) {
        finish();
        return offerAgain(undone, true);
      }
      if (undone) {
        const last = reached.current.get(undone);
        const room = known.current.find(({ id }) => id === roomId);
        // A refused change has told so, and there is nothing to take back.
        if (last === null) return finish();
        if (room && last && !isSamePlacing({ floorId: floorOf(room), place: room.place ?? null }, last)) return changed();
      }
      let moved: ReadonlyMap<string, PlanSpot> = new Map();
      let isSized = false;
      let problem: Awaited<ReturnType<typeof store>> = null;
      if (step.size?.restore) {
        const read = await toRestore(step);
        if (read === 'changed') return changed();
        if ('error' in read) problem = { error: read.error };
        else ({ moved, isSized } = read);
      }
      reached.current.set(step, isSized ? step.to : null);
      if (!isSized) problem ??= await store(step);
      if (problem === null) {
        const error = await restore(roomId, moved);
        if (error) problem = { error };
      }
      const isHalf = problem !== null && reached.current.get(step) !== null;
      if (problem && !isHalf) unmake(step);
      finish();
      if (problem === null) {
        refused.current.delete(roomId);
        say(saved(step, undone !== undefined));
        return undefined;
      }
      const { error, text } = problem;
      if (error) refused.current.add(roomId);
      // On its new floor it can still be taken back from there; a new room stays in the way of Undo, to say so.
      if (!isHalf && !step.isNew) setDone((all) => all.filter((each) => each !== step));
      if (undone && error && !FINAL.has(error.code ?? '')) {
        broken.current.set(roomId, undos.current);
        // A size that is back stays one step; what is left of it is done from where the room stands now.
        if (isHalf && step.size) reached.current.set(undone, reached.current.get(step)!);
        offerAgain(isHalf && !step.size ? { ...undone, to: reached.current.get(step)! } : undone, false);
      }
      if (text !== undefined) late.tell({ variant: 'info', title: text });
      if (error) {
        const { message, recovery } = apiErrorTexts(intl, error);
        late.tell({
          variant: 'danger',
          title: step.isNew
            ? intl.formatMessage({ id: 'house.edit.notDrawn' }, { name, reason: message })
            : isHalf && step.from.floorId !== to.floorId
              ? intl.formatMessage({ id: 'house.edit.noPlace' }, { name, floor: floorName(to.floorId), reason: message })
              : intl.formatMessage({ id: step.size ? 'house.edit.notSized' : 'house.edit.failed' }, { name, reason: message }),
          ...(recovery ? { body: recovery } : {}),
        });
        if (error.code === 'forbidden') void refreshMe();
      }
      // The answer may be lost and the change stored: the rooms are read again.
      if (late.isHere()) {
        void list.refresh().then((read) => {
          if (read.ok && !read.superseded) refused.current.delete(roomId);
        });
        if (step.size) void stored.refresh();
      }
      return undefined;
    });
  }

  const stands = (levels: readonly HouseLevel[], floorIds: readonly (string | null)[], exceptId: string) => {
    const made = standsOn(levels, settled, floorIds, exceptId);
    allStands.current.add(made);
    return made;
  };

  return {
    standsOn: stands,
    rooms: shown,
    settled,
    plans,
    settledPlans,
    change: (step) => {
      setDone((all) => [...all, step]);
      send(step);
    },
    preview: setCarried,
    place: (placement, isQuiet = false) => {
      setDone((all) => [...all, placement]);
      return placeSpeaker(placement, isQuiet);
    },
    waits: (speakerId) => pending.some((each) => isPlacement(each) && each.speakerId === speakerId),
    resize: (roomId, name, write) => {
      const ofVisit = visit.current;
      return inTurn(async () => {
        // What waited is not sent in the name of the next user of this tab.
        if (!late.isSameUser()) return noClient();
        const before = knownPlans.current?.get(roomId);
        const result = await write();
        tellForbidden(result, (reason) => intl.formatMessage({ id: 'house.edit.notSized' }, { name, reason }));
        if (!result.ok) return result;
        holdPlan(roomId, result.data);
        // A plan that was just created stays, as one that the first speaker made.
        if (before && !isSameSize(before, result.data) && visit.current === ofVisit) {
          setDone((all) => [...all, { roomId, name, before, to: { width: result.data.width, height: result.data.height } }]);
        }
        return result;
      });
    },
    removePlan: (roomId, name, write) => inTurn(async () => {
      if (!late.isSameUser()) return noClient();
      const result = await write();
      tellForbidden(result, (reason) => intl.formatMessage({ id: 'house.speakers.planKept' }, { name, reason }));
      if (!result.ok) return result;
      holdPlan(roomId, null);
      const room = known.current.find(({ id }) => id === roomId);
      if (room) hold([{ ...room, hasPlan: false }]);
      // What was done on the plan is gone with it; where the room stands can still be taken back.
      setDone((all) => all.filter((each) => each.roomId !== roomId || ('stands' in each && !each.size)));
      return result;
    }),
    removeRoom: (roomId, write) => inTurn(async () => {
      if (!late.isSameUser()) return noClient();
      const result = await write();
      if (result.ok) setDone((all) => all.filter((each) => each.roomId !== roomId));
      return result;
    }),
    keep: (step) => send(step),
    add: (room, step) => {
      hold([room]);
      setDone((all) => [...all, step]);
      send(step);
    },
    canUndo: done.length > 0,
    undo: (levels) => {
      const last = done.at(-1);
      if (!last) return;
      setDone((all) => all.slice(0, -1));
      if ('before' in last) {
        unsize(last);
        return;
      }
      if (isPlacement(last)) {
        // Back to where it was, in the plan as it is now.
        void placeSpeaker({ ...last, from: last.to, to: last.from }, false, last);
        return;
      }
      const { roomId, name, from, to, size } = last;
      if (last.isNew) {
        late.tell({ variant: 'info', title: intl.formatMessage({ id: 'house.edit.newStays' }, { name }) });
        return;
      }
      const room = levels.flatMap((level) => level.rooms).find(({ id }) => id === roomId);
      const others = levels.find(({ id }) => id === from.floorId)?.rooms.filter(({ id }) => id !== roomId);
      // Where it stood there may be another room by now.
      const wide = size ? drawnSize(size.from) : room;
      const place = from.place && wide && others ? placeAt(landing({ x: from.place.x / 100, z: from.place.z / 100 }, wide, others, null).spot) : from.place;
      const restore = size && new Map([...size.positions].map(([id, at]) => [id, { to: at, expected: keptInHouse(at, size.from, size.to, from.place, to.place) }]));
      const back = size && { from: size.to, to: size.from, positions: new Map(), restore };
      send({ roomId, name, from: to, to: { floorId: from.floorId, place }, stands: stands(levels, [from.floorId, to.floorId], roomId), ...(back ? { size: back } : {}) }, last);
    },
    forget: useCallback(() => {
      visit.current += 1;
      allStands.current.clear();
      setDone(NONE);
      setStatus('');
    }, []),
    status,
    say,
  };
}
