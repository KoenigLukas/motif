import { useCallback, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { useIntl } from 'react-intl';
import type { Room } from '../../api';
import type { HouseLevel, HouseModel, HouseView } from './HouseView';
import { DEFAULT_ROOM, type Spot } from './packing';
import { cm, drawnRoom, isFreeFloor, snapReach, type Outline } from './snapping';
import { placeAt, type Step } from './steps';
import type { Arranging } from './useArranging';
import type { Point } from './useRoomInHand';

/** A room that was drawn and has no name yet. */
export interface DrawnRoom {
  readonly floorId: string | null;
  readonly outline: Outline;
  /** The rooms beside it as they stood when it was drawn. */
  readonly stands: Step['stands'];
}

export interface Drawing {
  /** The next finger on free floor draws. */
  readonly isOn: boolean;
  /** The size that is drawn right now. */
  readonly measure: Outline | null;
  /** Waits for its name. */
  readonly drawn: DrawnRoom | null;
  /** "New room": by keys it takes the nearest free place in the usual size; else the finger draws it. Again: nothing. */
  readonly start: (byKeys: boolean) => void;
  readonly isDrawing: () => boolean;
  readonly take: (at: Point) => boolean;
  readonly carry: (at: Point) => void;
  /** Lets go; false: nothing is made. */
  readonly drop: (isPut: boolean) => void;
  readonly tap: (at: Point) => void;
  /** Ends it and leaves nothing behind; false: nothing was drawn. */
  readonly cancel: () => boolean;
  /** The room got its name: it is put on the floor. */
  readonly made: (room: Room) => void;
}

/** Drawing a new room on the shown level. */
export function useDrawRoom({ isOn: isEditing, viewRef, arranging, model, level }: {
  readonly isOn: boolean;
  readonly viewRef: RefObject<HouseView | null>;
  readonly arranging: Arranging;
  readonly model: HouseModel | null;
  readonly level: HouseLevel | undefined;
}): Drawing {
  const intl = useIntl();
  const [isOn, setIsOn] = useState(false);
  const [measure, setMeasure] = useState<Outline | null>(null);
  const [drawn, setDrawn] = useState<DrawnRoom | null>(null);
  const stroke = useRef<{ readonly start: Spot; outline: Outline } | null>(null);
  const latest = useRef({ arranging, model, level });
  useLayoutEffect(() => {
    latest.current = { arranging, model, level };
  });
  const rooms = () => latest.current.level?.rooms ?? [];

  const show = useCallback((outline: Outline | null) => {
    setMeasure(outline);
    viewRef.current?.setMarks(outline && { box: outline, guides: outline.guides });
  }, [viewRef]);

  const cancel = useCallback(() => {
    const was = stroke.current;
    stroke.current = null;
    setIsOn(false);
    setDrawn(null);
    show(null);
    return was !== null;
  }, [show]);

  /** The room waits for its name, where it was drawn. */
  function ask(outline: Outline) {
    const { arranging: now, model: house, level: here } = latest.current;
    if (!here) return;
    stroke.current = null;
    setIsOn(false);
    show(outline);
    setDrawn({ floorId: here.id, outline, stands: now.standsOn(house?.levels ?? [], [here.id], '') });
  }

  // What was begun on one floor is not finished on another.
  const levelId = level?.id;
  useLayoutEffect(() => {
    if (!stroke.current) return;
    stroke.current = null;
    show(null);
  }, [levelId, show]);
  useLayoutEffect(() => {
    if (!isEditing) return undefined;
    return () => void cancel();
  }, [isEditing, cancel]);

  return {
    isOn,
    measure,
    drawn,
    start: (byKeys) => {
      if (isOn) {
        cancel();
        return;
      }
      const here = latest.current.level;
      if (!here) return;
      if (byKeys) {
        ask(drawnRoom(here.ground, null, here.rooms, 0));
        return;
      }
      setIsOn(true);
      arranging.say(intl.formatMessage({ id: 'house.edit.draw' }));
    },
    isDrawing: () => stroke.current !== null,
    take: (at) => {
      const spot = viewRef.current?.floorPoint(at);
      if (!isOn || !spot || !isFreeFloor(spot, rooms())) return false;
      const outline = drawnRoom(spot, { x: spot.x + 0.01, z: spot.z + 0.01 }, rooms(), snapReach(viewRef.current, spot));
      stroke.current = { start: spot, outline };
      return true;
    },
    carry: (at) => {
      const held = stroke.current;
      const spot = viewRef.current?.floorPoint(at);
      if (!held || !spot) return;
      held.outline = drawnRoom(held.start, spot, rooms(), snapReach(viewRef.current, spot));
      show(held.outline);
    },
    drop: (isPut) => {
      const held = stroke.current;
      if (!held) return;
      if (isPut) {
        ask(held.outline);
        return;
      }
      stroke.current = null;
      show(null);
    },
    tap: (at) => {
      const spot = viewRef.current?.floorPoint(at);
      if (spot) ask(drawnRoom(spot, null, rooms(), 0));
    },
    cancel: () => {
      const was = isOn || stroke.current !== null;
      cancel();
      return was;
    },
    made: (room) => {
      if (!drawn) return;
      const { floorId, outline, stands } = drawn;
      const to = { width: cm(outline.width), height: cm(outline.depth) };
      const usual = { width: cm(DEFAULT_ROOM.width), height: cm(DEFAULT_ROOM.depth) };
      latest.current.arranging.add(room, {
        roomId: room.id, name: room.name, isNew: true, stands,
        from: { floorId, place: null }, to: { floorId, place: placeAt(outline) },
        size: { from: usual, to, positions: new Map() },
      });
    },
  };
}
