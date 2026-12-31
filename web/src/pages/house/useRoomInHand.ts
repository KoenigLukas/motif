import { useCallback, useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject } from 'react';
import { flushSync } from 'react-dom';
import { useIntl } from 'react-intl';
import type { PlanSize } from './planGeometry';
import { formatMetres, nameList } from './planUnits';
import { useLateNotice } from '../shared/useLateNotice';
import type { Hit } from './camera';
import type { HouseLevel, HouseModel, HouseView } from './HouseView';
import { LONGEST, type PlacedRoom, type Spot } from './packing';
import { arrowStep, cm, landing, resized, snapReach, wallsOnScreen, wayOnScreen, type Handle, type Landing, type Outline } from './snapping';
import { floorOf, isPlanUnread, isSamePlacing, isSameSize, placeAt, positionsOf, type Placing, type Step } from './steps';
import type { Arranging } from './useArranging';

export interface Point {
  readonly x: number;
  readonly y: number;
}

/** A room someone sizes: a wall or a corner of it under a finger, or its walls by keys. */
interface Sized {
  readonly kind: 'size';
  readonly room: PlacedRoom;
  readonly name: string;
  readonly by: 'finger' | 'keys';
  readonly home: Placing;
  readonly storedFloor: string | null;
  /** Its stored place when the hand took it. */
  readonly seen: Step['seen'];
  /** The floor point the finger took the wall at, and the walls it has; by keys none. */
  readonly start: Spot;
  readonly handle: Handle;
  /** The rooms beside it as they stood before. */
  readonly stands: Step['stands'];
  outline: Outline;
}

/** A room someone moves: under a finger, or by keys. */
interface Moved {
  readonly kind: 'move';
  readonly room: PlacedRoom;
  readonly name: string;
  readonly by: 'finger' | 'keys';
  /** Where it stood, on the level it was drawn on. */
  readonly home: Placing;
  /** Its floor as it is stored: another one means that someone else moved it. */
  readonly storedFloor: string | null;
  /** The middle of the room from the point the finger took it at. */
  readonly grip: Spot;
  floorId: string | null;
  /** Where the hand has it. */
  wish: Spot;
  /** Where it lands; null: nowhere, over the switch. */
  landing: Landing | null;
}

type Hand = Moved | Sized;

/** A side of a plan that is drawn shorter than it is: a hall. Its size is changed with numbers only. */
export const isHall = (plan: PlanSize | undefined): boolean => plan !== undefined && Math.max(plan.width, plan.height) > LONGEST * 100;

export interface RoomInHand {
  /** The picture while the house is edited. */
  readonly viewRef: RefObject<HouseView | null>;
  readonly pickedId: string | null;
  readonly pick: (id: string | null) => void;
  /** Puts a room on another floor (null: on none), where it stands now or on the nearest free place. */
  readonly toFloor: (id: string, floorId: string | null) => void;
  readonly heldBy: Hand['by'] | null;
  /** A wall or a corner is in hand, not the whole room. */
  readonly isSizing: boolean;
  /** The size that changes right now. */
  readonly measure: Outline | null;
  /** Takes the room under a point of the picture, or the wall or corner of the chosen one; false: there is none. */
  readonly take: (at: Point, handle?: Handle) => boolean;
  /** Over the switch it lands nowhere. After an Escape the finger has nothing, and the switch is not asked. */
  readonly carry: (at: Point, isOnSwitch: (at: Point) => boolean) => void;
  /** A tap in the picture chooses a room, or none. */
  readonly tap: (hit: Hit | null) => void;
  /** Lets go; false: it goes back to where it stood. */
  readonly drop: (isPut: boolean) => void;
  /** Puts back what is moved; false: nothing is. */
  readonly escape: () => boolean;
  readonly onKeyDown: (id: string, event: KeyboardEvent<HTMLElement>) => void;
  /** The focus leaves a room: what the keys moved is saved. */
  readonly onBlur: () => void;
}

/** Moving or sizing a room of the shown level, one at a time. Nothing is drawn by React while it moves: the picture follows by itself. */
export function useRoomInHand({ isOn, arranging, model, level }: {
  readonly isOn: boolean;
  readonly arranging: Arranging;
  readonly model: HouseModel | null;
  readonly level: HouseLevel | undefined;
}): RoomInHand {
  const intl = useIntl();
  const { tell } = useLateNotice();
  const viewRef = useRef<HouseView | null>(null);
  const hand = useRef<Hand | null>(null);
  const [heldBy, setHeldBy] = useState<Hand['by'] | null>(null);
  const [isSizing, setIsSizing] = useState(false);
  const [measure, setMeasure] = useState<Outline | null>(null);
  const [picked, setPicked] = useState<string | null>(null);
  const latest = useRef({ arranging, model, level });
  useLayoutEffect(() => {
    latest.current = { arranging, model, level };
  });

  const others = (id: string) => latest.current.level?.rooms.filter((room) => room.id !== id) ?? [];
  const yaw = () => viewRef.current?.yaw() ?? 0;

  function begin(id: string, by: Hand['by'], at: Spot | null): boolean {
    const { arranging: { settled }, level: here } = latest.current;
    const room = here?.rooms.find((each) => each.id === id);
    const stored = settled.find((each) => each.id === id);
    if (!here || !room || !stored) return false;
    const spot = { x: room.x, z: room.z };
    hand.current = {
      kind: 'move', room, by, name: stored.name,
      home: { floorId: here.id, place: placeAt(room) }, storedFloor: floorOf(stored),
      grip: at ? { x: room.x - at.x, z: room.z - at.z } : { x: 0, z: 0 },
      floorId: here.id, wish: spot, landing: { spot, guides: [], touches: [] },
    };
    setHeldBy(by);
    setPicked(id);
    return true;
  }

  function beginSize(id: string, by: Hand['by'], handle: Handle, start: Spot): boolean {
    const { arranging: { settled, settledPlans, standsOn }, model: house, level: here } = latest.current;
    const room = here?.rooms.find((each) => each.id === id);
    const stored = settled.find((each) => each.id === id);
    // A size that cannot be read, or not yet, is not overwritten.
    if (!here || !room || !stored || isHall(settledPlans?.get(id)) || isPlanUnread(stored, settledPlans)) return false;
    hand.current = {
      kind: 'size', room, by, handle, start, name: stored.name,
      home: { floorId: here.id, place: placeAt(room) }, storedFloor: floorOf(stored), seen: stored.place ?? null,
      stands: standsOn(house?.levels ?? [], [here.id], id),
      outline: { x: room.x, z: room.z, width: room.width, depth: room.depth, guides: [], touches: [] },
    };
    setHeldBy(by);
    setIsSizing(true);
    setPicked(id);
    return true;
  }

  /** What a size in hand would store; null: nothing changes. */
  function sizeStep({ room, name, home, seen, stands, outline }: Sized): Step | null {
    const plan = latest.current.arranging.settledPlans?.get(room.id);
    const from = plan ? { width: plan.width, height: plan.height } : { width: cm(room.width), height: cm(room.depth) };
    // A side nobody took stays as it is stored, also where it is drawn longer than that.
    const to = { width: outline.width === room.width ? from.width : cm(outline.width), height: outline.depth === room.depth ? from.height : cm(outline.depth) };
    if (isSameSize(from, to)) return null;
    return { roomId: room.id, name, seen, from: home, to: { floorId: home.floorId, place: placeAt(outline) }, stands, size: { from, to, positions: positionsOf(plan) } };
  }

  /** The picture and the size at the room follow a size in hand. */
  function showSize(held: Sized, outline: Outline) {
    const before = held.outline;
    held.outline = outline;
    viewRef.current?.setMarks({ guides: outline.guides });
    if (before.width !== outline.width || before.depth !== outline.depth || before.x !== outline.x || before.z !== outline.z) latest.current.arranging.preview(sizeStep(held));
    setMeasure(outline);
  }

  function show({ room, wish, landing: to }: Moved) {
    viewRef.current?.hold({ id: room.id, x: wish.x, z: wish.z, spot: to?.spot ?? null, guides: to?.guides ?? [] });
  }

  const reach = (at: Spot) => snapReach(viewRef.current, at);

  function stepTo({ room, name, home, floorId }: Moved, { spot }: Landing): Step {
    const { arranging: now, model: house } = latest.current;
    return { roomId: room.id, name, from: home, to: { floorId, place: placeAt(spot) }, stands: now.standsOn(house?.levels ?? [], [home.floorId, floorId], room.id) };
  }

  const end = useCallback((step: Step | null) => {
    hand.current = null;
    setHeldBy(null);
    setIsSizing(false);
    setMeasure(null);
    viewRef.current?.hold(null);
    viewRef.current?.setMarks(null);
    latest.current.arranging.preview(null);
    // What is taken up next, perhaps in the same event, starts from the house with this step in it.
    if (step) flushSync(() => latest.current.arranging.change(step));
  }, []);

  function drop(isPut: boolean) {
    const held = hand.current;
    if (!held) return;
    if (held.kind === 'size') {
      end(isPut ? sizeStep(held) : null);
      return;
    }
    const step = isPut && held.landing ? stepTo(held, held.landing) : null;
    end(step && !isSamePlacing(step.from, step.to) ? step : null);
  }

  function escape(): boolean {
    const held = hand.current;
    if (!held) return false;
    end(null);
    arranging.say(intl.formatMessage({ id: 'house.edit.back' }, { name: held.name }));
    return true;
  }

  const touchesText = (where: string, touches: readonly string[]) => {
    const names = arranging.settled.filter(({ id }) => touches.includes(id)).map((each) => each.name);
    return names.length > 0 ? `${where} ${intl.formatMessage({ id: 'house.edit.touches' }, { names: nameList(intl, names) })}` : where;
  };

  function tellSize({ name, outline }: Sized) {
    const size = intl.formatMessage({ id: 'house.edit.measure' }, { width: formatMetres(intl, cm(outline.width)), depth: formatMetres(intl, cm(outline.depth)) });
    arranging.say(touchesText(intl.formatMessage({ id: 'house.edit.measured' }, { name, size }), outline.touches), true);
  }

  function tellPlace({ room, name, landing: to }: Moved) {
    const { right, near } = wayOnScreen(room, to!.spot, yaw());
    const way = (id: 'right' | 'left' | 'front' | 'back', length: number) => intl.formatMessage({ id: `house.edit.way.${id}` }, { metres: formatMetres(intl, Math.abs(length)) });
    const ways = [...(right === 0 ? [] : [way(right > 0 ? 'right' : 'left', right)]), ...(near === 0 ? [] : [way(near > 0 ? 'front' : 'back', near)])];
    const where = intl.formatMessage({ id: 'house.edit.at' }, { name, way: ways.length > 0 ? nameList(intl, ways) : intl.formatMessage({ id: 'house.edit.home' }) });
    arranging.say(touchesText(where, to!.touches), true);
  }

  // Held over the switch, the house goes to another floor: the room comes along.
  const levelId = level?.id;
  useLayoutEffect(() => {
    const held = hand.current;
    if (held?.kind !== 'move' || levelId === undefined || held.floorId === levelId) return;
    held.floorId = levelId;
    const isHome = levelId === held.home.floorId;
    latest.current.arranging.preview(isHome ? null : stepTo(held, landing(held.wish, held.room, others(held.room.id), null)));
  }, [levelId]);

  // Someone else put the room on another floor, deleted it or made its plan: nobody has it in hand any more.
  useLayoutEffect(() => {
    const held = hand.current;
    if (!held) return;
    const room = arranging.settled.find(({ id }) => id === held.room.id);
    const isLeft = room !== undefined && floorOf(room) !== held.storedFloor;
    if (room && !isLeft && !(held.kind === 'size' && isPlanUnread(room, arranging.settledPlans))) return;
    end(null);
    tell({ variant: 'info', title: intl.formatMessage({ id: !room ? 'house.edit.gone' : isLeft ? 'house.edit.left' : 'house.edit.sizedByOther' }, { name: held.name }) });
  }, [arranging.settled, arranging.settledPlans, end, intl, tell]);

  function pick(id: string | null) {
    if (hand.current?.by === 'keys') drop(true);
    setPicked(id);
  }
  const roomAt = (hit: Hit | null) => (hit?.kind === 'speaker' ? level?.speakers.find(({ id }) => id === hit.id)?.roomId : hit?.id) ?? null;
  const pickedId = isOn && level?.rooms.some(({ id }) => id === picked) ? picked : null;

  const { forget } = arranging;
  // At once: a finger that lifts before the next task would still save what it holds.
  useLayoutEffect(() => {
    if (!isOn) return undefined;
    return () => {
      if (hand.current) end(null);
      setPicked(null);
      forget();
    };
  }, [isOn, end, forget]);

  /** Alt with an arrow takes the wall that is on the right, or the one in front, as the eye sees them. */
  function sizeByKeys(id: string, event: KeyboardEvent<HTMLElement>) {
    const arrow = arrowStep(event.key, event.shiftKey, yaw());
    if (!arrow || picked !== id) return;
    // Alt with the left arrow also means Back to the browser.
    event.preventDefault();
    if (hand.current && hand.current.kind !== 'size') drop(true);
    if (!hand.current && !beginSize(id, 'keys', { x: 0, z: 0 }, { x: 0, z: 0 })) return;
    const held = hand.current as Sized;
    const { right, front } = wallsOnScreen(yaw());
    const wall = event.key === 'ArrowRight' || event.key === 'ArrowLeft' ? right : front;
    showSize(held, resized(held.outline, wall, arrow, others(id), null));
    tellSize(held);
  }

  return {
    viewRef,
    isSizing,
    measure,
    pickedId,
    pick,
    toFloor: (id, floorId) => {
      drop(true);
      const there = latest.current.model?.levels.find((each) => each.id === floorId);
      if (!there || !begin(id, 'keys', null)) return;
      const held = hand.current as unknown as Moved;
      held.floorId = floorId;
      end(stepTo(held, landing(held.wish, held.room, there.rooms, null)));
    },
    tap: (hit) => {
      const id = roomAt(hit);
      pick(id === pickedId ? null : id);
    },
    heldBy,
    take: (at, handle) => {
      const view = viewRef.current;
      const hit = view?.hit(at.x, at.y);
      const spot = view?.floorPoint(at);
      if (handle) {
        if (!spot || pickedId === null) return false;
        drop(true);
        return beginSize(pickedId, 'finger', handle, spot);
      }
      const id = hit && hit.kind !== 'floor' ? roomAt(hit) : null;
      if (!spot || id === null) return false;
      drop(true);
      return begin(id, 'finger', spot);
    },
    carry: (at, isOnSwitch) => {
      const held = hand.current;
      const spot = viewRef.current?.floorPoint(at);
      if (held?.by !== 'finger' || !spot) return;
      if (held.kind === 'size') {
        showSize(held, resized(held.room, held.handle, { x: spot.x - held.start.x, z: spot.z - held.start.z }, others(held.room.id), reach(spot)));
        return;
      }
      held.wish = { x: spot.x + held.grip.x, z: spot.z + held.grip.z };
      held.landing = isOnSwitch(at) ? null : landing(held.wish, held.room, others(held.room.id), reach(held.wish));
      show(held);
    },
    drop,
    escape,
    onKeyDown: (id, event) => {
      if (hand.current?.by === 'finger' || event.ctrlKey || event.metaKey) return;
      if (event.altKey) {
        sizeByKeys(id, event);
        return;
      }
      if (event.key === 'Enter' && hand.current) {
        event.preventDefault();
        drop(true);
        return;
      }
      const step = arrowStep(event.key, event.shiftKey, yaw());
      if (!step || picked !== id) return;
      event.preventDefault();
      if (hand.current?.kind === 'size') drop(true);
      if (!hand.current && !begin(id, 'keys', null)) return;
      const held = hand.current as unknown as Moved;
      const { spot } = held.landing!;
      const from = (start: Spot) => ({ x: start.x + step.x, z: start.z + step.z });
      const next = landing(from(spot), held.room, others(id), null);
      // Pushed against another room it stays, until it has been pushed to the free place behind it.
      const isStuck = next.spot.x === spot.x && next.spot.z === spot.z;
      held.wish = from(isStuck ? held.wish : spot);
      held.landing = isStuck ? landing(held.wish, held.room, others(id), null) : next;
      show(held);
      tellPlace(held);
    },
    onBlur: () => {
      // Another window that takes the focus saves nothing.
      if (hand.current?.by === 'keys' && document.hasFocus()) drop(true);
    },
  };
}
