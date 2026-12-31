import { useCallback, useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject } from 'react';
import { flushSync } from 'react-dom';
import { useIntl } from 'react-intl';
import type { Speaker } from '../../api';
import { clampToPlan, type PlanSize } from './planGeometry';
import { formatMetres } from './planUnits';
import type { PositionSaveOutcome } from './RoomPlanPositionDialog';
import { useLateNotice } from '../shared/useLateNotice';
import type { HouseModel, HouseView } from './HouseView';
import { boundedSpot, pointInRoom, spotInRoom, type PlacedRoom, type Spot } from './packing';
import { arrowStep, cm } from './snapping';
import { isSamePoint, positionsOf, type Placement, type PlanSpot } from './steps';
import type { Arranging } from './useArranging';
import type { Point } from './useRoomInHand';

/** Keys move a speaker by 10 cm, with Shift by 50 cm. */
const STEP_CM = 10;
const FAR_STEPS = 5;

/** A speaker someone has in hand: under a finger, or moved by keys and not saved yet. */
interface SpeakerGrasp {
  readonly by: 'finger' | 'keys';
  readonly roomId: string;
  readonly speakerId: string;
  readonly name: string;
  /** Where it was saved when the move began, and whether that change was still this user's own. */
  saved: PlanSpot | null;
  readonly hadPlan: boolean;
  /** The speaker from the floor point the finger took it at. */
  readonly grip: Spot;
  /** Where the finger has it, from the middle of the room; null: it has not moved it. */
  spot: Spot | null;
  /** Where the keys have it. */
  point: PlanSpot | null;
}

export interface SpeakerInHand {
  /** The speakers of the room that this user may move. */
  readonly ids: readonly string[];
  readonly pickedId: string | null;
  readonly pick: (id: string | null) => void;
  readonly heldBy: SpeakerGrasp['by'] | null;
  /** A finger has one, also before the page is drawn again. */
  readonly holds: () => boolean;
  /** The room has a size that cannot be read: nothing is moved in it. */
  readonly isUnreadable: boolean;
  /** The plan of the room, or the size it is drawn in. */
  readonly plan: PlanSize | null;
  /** Where a speaker stands on it, with what is in hand; null: it has no place. */
  readonly pointOf: (speakerId: string) => PlanSpot | null;
  readonly take: (at: Point, speakerId: string) => boolean;
  readonly carry: (at: Point) => void;
  readonly drop: (isPut: boolean) => void;
  /** Puts back what is moved; false: nothing is. */
  readonly escape: () => boolean;
  readonly onKeyDown: (speakerId: string, event: KeyboardEvent<HTMLElement>) => void;
  /** The focus leaves a speaker: what the keys moved is saved. */
  readonly onBlur: () => void;
  /** By numbers. */
  readonly saveExact: (speakerId: string, point: PlanSpot) => Promise<PositionSaveOutcome>;
  readonly clear: (speakerId: string) => void;
}

/**
 * Moving the speakers of one room inside its walls (D-289), one at a time. While a finger has one, the picture follows by
 * itself; keys show their steps as a change that is not saved yet.
 */
export function useSpeakerInHand({ roomId, arranging, model, speakers, viewRef, canWrite, unread }: {
  /** The room whose speakers are moved; null: none. */
  readonly roomId: string | null;
  readonly arranging: Arranging;
  readonly model: HouseModel | null;
  readonly speakers: readonly Speaker[];
  readonly viewRef: RefObject<HouseView | null>;
  /** The floors and the plans were read. */
  readonly canWrite: boolean;
  /** The rooms whose plan did not come. */
  readonly unread: ReadonlySet<string>;
}): SpeakerInHand {
  const intl = useIntl();
  const { tell } = useLateNotice();
  const hand = useRef<SpeakerGrasp | null>(null);
  const [heldBy, setHeldBy] = useState<SpeakerGrasp['by'] | null>(null);
  const [picked, setPicked] = useState<string | null>(null);

  const room = arranging.settled.find(({ id }) => id === roomId);
  const storedPlan = room && arranging.settledPlans?.get(room.id);
  // A plan someone just made is only on its way: the speaker stays in the hand, in the size the room is drawn in.
  const isUnreadable = room !== undefined && room.hasPlan && !storedPlan && unread.has(room.id);
  const drawnRoom: PlacedRoom | undefined = model?.levels.flatMap((level) => level.rooms).find(({ id }) => id === roomId);
  const plan: PlanSize | null = storedPlan ?? (drawnRoom && !isUnreadable ? { width: cm(drawnRoom.width), height: cm(drawnRoom.depth) } : null);
  const isWritable = canWrite && room?.rights.manage === true && plan !== null;
  const ids = isWritable ? room.members.filter(({ id }) => speakers.find((each) => each.id === id)?.rights.manage).map(({ id }) => id) : [];
  const pickedId = picked !== null && ids.includes(picked) ? picked : null;
  // A choice that a lost right ended does not come back by itself with the right.
  if (picked !== null && room && (!room.members.some(({ id }) => id === picked) || speakers.find(({ id }) => id === picked)?.rights.manage === false)) {
    setPicked(null);
  }

  const latest = useRef({ arranging, model, room, drawnRoom, plan, ids, storedPlan });
  useLayoutEffect(() => {
    latest.current = { arranging, model, room, drawnRoom, plan, ids, storedPlan };
  });

  /** The saved position, without what is in hand. */
  const savedOf = (speakerId: string): PlanSpot | null => positionsOf(latest.current.storedPlan).get(speakerId) ?? null;
  const pointOf = (speakerId: string): PlanSpot | null =>
    positionsOf(room && arranging.plans?.get(room.id)).get(speakerId) ?? null;

  /** Where the speaker is drawn, from the middle of its room. */
  function spotOf(speakerId: string): Spot | null {
    const { model: house, drawnRoom: at } = latest.current;
    const drawn = house?.levels.flatMap((level) => level.speakers).find(({ id }) => id === speakerId);
    return drawn && at ? { x: drawn.x - at.x, z: drawn.z - at.z } : null;
  }

  const placementOf = (speakerId: string, name: string, to: PlanSpot | null): Placement | null => {
    const { room: of, plan: on } = latest.current;
    if (!of || !on) return null;
    return { roomId: of.id, speakerId, name, from: savedOf(speakerId), to, basis: { width: on.width, height: on.height }, place: of.place ?? null };
  };

  function begin(speakerId: string, by: SpeakerGrasp['by'], grip: Spot): boolean {
    const { room: of, ids: movable, storedPlan: on } = latest.current;
    const name = of?.members.find(({ id }) => id === speakerId)?.name;
    if (!of || name === undefined || !movable.includes(speakerId)) return false;
    hand.current = {
      by, speakerId, name, grip, roomId: of.id, hadPlan: on !== undefined, spot: null, point: null,
      // One that is still on its way is this user's own change.
      saved: latest.current.arranging.waits(speakerId) ? null : savedOf(speakerId),
    };
    setHeldBy(by);
    setPicked(speakerId);
    return true;
  }

  const end = useCallback((placement: Placement | null) => {
    hand.current = null;
    setHeldBy(null);
    viewRef.current?.holdSpeaker(null);
    latest.current.arranging.preview(null);
    // What is taken up next, perhaps in the same event, starts from the house with this place in it.
    if (placement) flushSync(() => void latest.current.arranging.place(placement));
  }, [viewRef]);

  function drop(isPut: boolean) {
    const held = hand.current;
    if (!held) return;
    const { drawnRoom: at, plan: on } = latest.current;
    let point = held.point;
    if (!point && held.spot && at && on) {
      const now = pointInRoom(held.spot, on, at);
      // Along a wall nobody moved the other way: a place nearer to the wall than a finger may put it stays.
      const saved = savedOf(held.speakerId);
      const kept = saved && pointInRoom(spotInRoom(saved, on, at), on, at);
      point = { x: kept && now.x === kept.x ? saved!.x : now.x, y: kept && now.y === kept.y ? saved!.y : now.y };
    }
    end(isPut && point && !isSamePoint(point, savedOf(held.speakerId)) ? placementOf(held.speakerId, held.name, point) : null);
  }

  function escape(): boolean {
    const held = hand.current;
    if (!held) return false;
    end(null);
    arranging.say(intl.formatMessage({ id: 'rooms.plan.placing.cancelled' }, { name: held.name }));
    return true;
  }

  const sayAt = (name: string, { x, y }: PlanSpot, isAtWall: boolean) => {
    const text = intl.formatMessage({ id: 'house.speakers.at' }, { name, x: formatMetres(intl, x), y: formatMetres(intl, y) });
    arranging.say(isAtWall ? `${text} ${intl.formatMessage({ id: 'house.speakers.wall' })}` : text, true);
  };

  function moveByKeys(speakerId: string, step: Spot, isFar: boolean) {
    if (hand.current?.speakerId !== speakerId) drop(true);
    const spot = spotOf(speakerId);
    if (!hand.current && !begin(speakerId, 'keys', { x: 0, z: 0 })) return;
    const held = hand.current!;
    const { drawnRoom: at, plan: on } = latest.current;
    if (!at || !on) return;
    const from = held.point ?? savedOf(speakerId) ?? (spot ? pointInRoom(spot, on, at) : null);
    if (!from) return;
    const far = isFar ? FAR_STEPS : 1;
    const raw = { x: from.x + Math.sign(Math.round(step.x * 100)) * STEP_CM * far, y: from.y - Math.sign(Math.round(step.z * 100)) * STEP_CM * far };
    // The walls are the bounds, the same as for a finger; nearer to one, a place stays as long as no key moves it away.
    const bounded = pointInRoom(spotInRoom(raw, on, at), on, at);
    const toward = (axis: 'x' | 'y') =>
      raw[axis] === from[axis] ? from[axis] : raw[axis] < from[axis] ? Math.min(from[axis], bounded[axis]) : Math.max(from[axis], bounded[axis]);
    const next = { x: toward('x'), y: toward('y') };
    held.point = next;
    const placement = placementOf(speakerId, held.name, next);
    arranging.preview(placement);
    sayAt(held.name, next, next.x !== Math.round(raw.x) || next.y !== Math.round(raw.y));
  }

  // Changes from elsewhere while a speaker is in hand.
  useLayoutEffect(() => {
    const held = hand.current;
    if (!held) return;
    const { room: of, ids: movable, storedPlan: on, plan: size } = latest.current;
    const isMember = of?.members.some(({ id }) => id === held.speakerId) === true;
    if (!of || of.id !== held.roomId || !movable.includes(held.speakerId) || (held.hadPlan && !on)) {
      end(null);
      tell({
        variant: 'info',
        title: of && !isMember
          ? intl.formatMessage({ id: 'house.speakers.gone' }, { name: held.name, room: of.name })
          : intl.formatMessage({ id: 'rooms.plan.placing.cancelled' }, { name: held.name }),
      });
      return;
    }
    const saved = savedOf(held.speakerId);
    if (held.saved && saved && !isSamePoint(saved, held.saved)) {
      held.saved = saved;
      tell({ variant: 'info', title: intl.formatMessage({ id: 'rooms.plan.placing.movedElsewhere' }, { name: held.name }) });
    }
    if (held.point && size) {
      const inside = clampToPlan(held.point, size);
      const isMoved = !isSamePoint(inside, held.point);
      held.point = inside;
      // Counted on the plan as it is now, also where it stays: what is shown is what is saved.
      latest.current.arranging.preview(placementOf(held.speakerId, held.name, inside));
      if (isMoved) sayAt(held.name, inside, true);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- runs on what is read, and on the rights
  }, [arranging.settled, arranging.settledPlans, ids.join()]);

  // Another room, or none: what is in hand is given up, unsaved.
  useLayoutEffect(() => {
    if (roomId === null) return undefined;
    return () => {
      if (hand.current) end(null);
      setPicked(null);
    };
  }, [roomId, end]);

  return {
    ids,
    pickedId,
    pick: (id) => {
      if (hand.current?.by === 'keys') drop(true);
      setPicked(id);
    },
    heldBy,
    holds: () => hand.current?.by === 'finger',
    isUnreadable,
    plan,
    pointOf,
    take: (at, speakerId) => {
      const floor = viewRef.current?.floorPoint(at);
      const spot = spotOf(speakerId);
      const { drawnRoom: of } = latest.current;
      if (!floor || !spot || !of) return false;
      drop(true);
      return begin(speakerId, 'finger', { x: of.x + spot.x - floor.x, z: of.z + spot.z - floor.z });
    },
    carry: (at) => {
      const held = hand.current;
      const floor = viewRef.current?.floorPoint(at);
      const { drawnRoom: of } = latest.current;
      if (held?.by !== 'finger' || !floor || !of) return;
      held.spot = boundedSpot({ x: floor.x + held.grip.x - of.x, z: floor.z + held.grip.z - of.z }, of);
      viewRef.current?.holdSpeaker({ id: held.speakerId, x: of.x + held.spot.x, z: of.z + held.spot.z });
    },
    drop,
    escape,
    onKeyDown: (speakerId, event) => {
      if (hand.current?.by === 'finger' || event.ctrlKey || event.metaKey || event.altKey) return;
      if (event.key === 'Escape' && hand.current) {
        event.preventDefault();
        escape();
        return;
      }
      if (event.key === 'Enter' && hand.current) {
        event.preventDefault();
        drop(true);
        return;
      }
      const step = arrowStep(event.key, false, viewRef.current?.yaw() ?? 0);
      if (!step || pickedId !== speakerId) return;
      event.preventDefault();
      moveByKeys(speakerId, step, event.shiftKey);
    },
    onBlur: () => {
      // Another window that takes the focus saves nothing.
      if (hand.current?.by === 'keys' && document.hasFocus()) drop(true);
    },
    saveExact: (speakerId, point) => {
      if (hand.current) end(null);
      const name = room?.members.find(({ id }) => id === speakerId)?.name ?? '';
      const placement = placementOf(speakerId, name, point);
      if (!placement || isSamePoint(savedOf(speakerId), point)) return Promise.resolve({ ok: true });
      return arranging.place(placement, true);
    },
    clear: (speakerId) => {
      if (hand.current) end(null);
      const name = room?.members.find(({ id }) => id === speakerId)?.name ?? '';
      const placement = placementOf(speakerId, name, null);
      if (placement && savedOf(speakerId)) void arranging.place(placement);
    },
  };
}
