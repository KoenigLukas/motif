import { useEffect, useId, useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react';
import { useIntl } from 'react-intl';
import type { Room } from '../../api';
import { Button, EntityIcon, PageHeader, RowMenu, SpeakerCabinet } from '../../components';
import { formatMetres } from './planUnits';
import { joinClasses } from '../../components/classNames';
import { ChevronDownIcon, TrashIcon } from '../../icons';
import type { Dwell } from './FloorSwitch';
import { followFingers } from './fingers';
import type { HouseView } from './HouseView';
import type { Drawing } from './useDrawRoom';
import type { RoomInHand } from './useRoomInHand';
import type { SpeakerInHand } from './useSpeakerInHand';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './House.module.css';

/** What the picture needs to know while only the speakers of one room are moved. */
export interface MovedSpeakers {
  readonly speakers: SpeakerInHand;
  readonly viewRef: RoomInHand['viewRef'];
}

/** What the picture needs to know while the house is edited. */
export interface Editing extends MovedSpeakers {
  readonly hand: RoomInHand;
  readonly draw: Drawing;
  /** The rooms without walls to take: only the dialog with numbers sizes them, or their plan is not read. */
  readonly unsizable: ReadonlySet<string>;
  readonly onLeave: () => void;
}

/** In place of the heading: the floor, and what is done with the whole of it. */
export function EditBar({ kicker, floorName, canUndo, onUndo, onDone, status, tools }: {
  /** What is done here; without it, the house is edited. */
  readonly kicker?: string;
  readonly floorName: string;
  readonly canUndo: boolean;
  readonly onUndo: () => void;
  readonly onDone: () => void;
  readonly status: string;
  /** Between Undo and Done. */
  readonly tools?: ReactNode;
}) {
  const intl = useIntl();
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => headingRef.current?.focus({ preventScroll: true }), []);
  return (
    <>
      <PageHeader
        ref={headingRef}
        className={joinClasses(styles.header, styles.editHeader)}
        kicker={kicker ?? intl.formatMessage({ id: 'house.edit.open' })}
        title={floorName}
        action={
          <>
            {/* Not disabled: the focus stays on it when the last step is taken back. */}
            <Button type="button" variant="secondary" className={styles.undo} aria-disabled={!canUndo || undefined} onPress={() => canUndo && onUndo()}>
              {intl.formatMessage({ id: 'house.edit.undo' })}
            </Button>
            {tools}
            <Button type="button" variant="primary" className={styles.done} onPress={onDone}>{intl.formatMessage({ id: 'house.edit.done' })}</Button>
          </>
        }
      />
      <p role="status" className={vhStyles.visuallyHidden}>{status}</p>
    </>
  );
}

const NO_FLOOR = 'none';

/** The rooms of the floor: one is chosen here, and the arrow keys move it. */
export function EditList({ rooms, floors, onFloor, hand, unsized, onExactSize, onDelete }: {
  readonly rooms: readonly Room[];
  /** The other floors a room can go to, the highest first; null: none of them. */
  readonly floors: readonly { readonly id: string | null; readonly name: string }[];
  readonly onFloor: (roomId: string, floorId: string | null) => void;
  readonly hand: RoomInHand;
  /** Rooms whose size cannot be read. */
  readonly unsized: ReadonlySet<string>;
  readonly onExactSize: (id: string) => void;
  readonly onDelete: (room: Room) => void;
}) {
  const intl = useIntl();
  const hintId = useId();
  const { pickedId } = hand;
  if (rooms.length === 0) return null;
  const picked = rooms.find(({ id }) => id === pickedId);
  return (
    <div className={styles.editList}>
      {/* eslint-disable-next-line jsx-a11y/no-redundant-roles -- Safari drops the role of a list without markers. */}
      <ul role="list" className={styles.list} aria-label={intl.formatMessage({ id: 'house.edit.list' })}>
        {rooms.map((room) => (
          <li key={room.id}>
            <button
              type="button"
              className={styles.row}
              aria-pressed={room.id === pickedId}
              aria-describedby={hintId}
              data-edit-room={room.id}
              onClick={() => hand.pick(room.id === pickedId ? null : room.id)}
              onKeyDown={(event) => hand.onKeyDown(room.id, event)}
              onBlur={hand.onBlur}
            >
              <EntityIcon kind="room" entity={{ name: room.name, symbol: room.symbol ?? null }} size="sm" />
              <span className={styles.rowName}>{room.name}</span>
            </button>
          </li>
        ))}
      </ul>
      {picked ? (
        <div className={styles.pickedActions}>
          {unsized.has(picked.id) ? null : (
            <Button type="button" variant="secondary" onPress={() => onExactSize(picked.id)}>{intl.formatMessage({ id: 'house.edit.exactSize' })}</Button>
          )}
          {floors.length > 0 ? (
            <RowMenu
              label={intl.formatMessage({ id: picked.floorId ? 'house.edit.otherFloor' : 'house.edit.toFloor' })}
              icon={<ChevronDownIcon size="sm" />}
              isWorded
              items={floors.map(({ id, name }) => ({ id: id ?? NO_FLOOR, label: name }))}
              onAction={(key) => onFloor(picked.id, key === NO_FLOOR ? null : key)}
            />
          ) : null}
          {picked.rights.manage ? (
            <Button type="button" variant="destructiveQuiet" className={styles.deleteRoom} data-delete-room="" onPress={() => onDelete(picked)}>
              <TrashIcon size="sm" />
              <span className={styles.deleteWords}>{intl.formatMessage({ id: 'rooms.delete.action' })}</span>
            </Button>
          ) : null}
        </div>
      ) : null}
      <p id={hintId} className={joinClasses(vhStyles.visuallyHidden, styles.editHint)}>{intl.formatMessage({ id: 'house.edit.keys' })}</p>
    </div>
  );
}

/** The speakers of the open room that may be moved: one is chosen here, for the arrow keys, its numbers or to clear it. */
export function PlacingList({ room, speakers, onExact, add }: {
  readonly room: Room;
  readonly speakers: SpeakerInHand;
  readonly onExact: (speakerId: string) => void;
  /** The way to more speakers. */
  readonly add: ReactNode;
}) {
  const intl = useIntl();
  const hintId = useId();
  const { ids, pickedId } = speakers;
  const picked = pickedId === null ? null : speakers.pointOf(pickedId);
  const nameOf = (id: string) => room.members.find((member) => member.id === id)?.name ?? '';
  if (ids.length === 0) {
    return (
      <div className={styles.placing}>
        <div className={styles.picked}>
          <p>{intl.formatMessage({ id: speakers.isUnreadable ? 'house.speakers.unreadable' : room.members.length === 0 ? 'house.speakers.empty' : 'house.speakers.none' }, { room: room.name })}</p>
        </div>
        {add}
      </div>
    );
  }
  return (
    <div className={styles.placing}>
      {/* eslint-disable-next-line jsx-a11y/no-redundant-roles -- Safari drops the role of a list without markers. */}
      <ul role="list" className={styles.members} aria-label={intl.formatMessage({ id: 'house.speakers.list' }, { room: room.name })}>
        {ids.map((id) => (
          <li key={id}>
            <button
              type="button"
              className={styles.member}
              aria-pressed={id === pickedId}
              aria-describedby={hintId}
              data-edit-speaker={id}
              onClick={() => speakers.pick(id === pickedId ? null : id)}
              onKeyDown={(event) => speakers.onKeyDown(id, event)}
              onBlur={speakers.onBlur}
            >
              <SpeakerCabinet size="sm" />
              {nameOf(id)}
            </button>
          </li>
        ))}
      </ul>
      {pickedId !== null ? (
        <div className={styles.picked}>
          <p>
            {picked
              ? intl.formatMessage({ id: 'house.speakers.at' }, { name: nameOf(pickedId), x: formatMetres(intl, picked.x), y: formatMetres(intl, picked.y) })
              : intl.formatMessage({ id: 'house.speakers.free' }, { name: nameOf(pickedId) })}
          </p>
          <Button type="button" variant="secondary" onPress={() => onExact(pickedId)}>{intl.formatMessage({ id: 'house.speakers.exact' })}</Button>
          {picked ? <Button type="button" variant="secondary" onPress={() => speakers.clear(pickedId)}>{intl.formatMessage({ id: 'house.speakers.clear' })}</Button> : null}
        </div>
      ) : null}
      {add}
      <p id={hintId} className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: 'house.speakers.keys' })}</p>
    </div>
  );
}

/** Turns the picture into the plan one works on, for as long as it is there. */
export function EditLayer({ view, boxRef, dwell, editing, onLevel }: {
  readonly view: HouseView;
  readonly boxRef: RefObject<HTMLElement | null>;
  readonly dwell: Dwell;
  readonly editing: Editing;
  readonly onLevel: (id: string | null) => void;
}) {
  const latest = useRef({ dwell, editing, onLevel });
  useLayoutEffect(() => {
    latest.current = { dwell, editing, onLevel };
  });
  const { viewRef, pickedId, heldBy } = editing.hand;

  useLayoutEffect(() => {
    viewRef.current = view;
    view.setArranging(true);
    return () => {
      view.hold(null);
      view.setMarks(null);
      view.setArranging(false);
      viewRef.current = null;
    };
  }, [view, viewRef]);
  useLayoutEffect(() => view.setPicked(pickedId), [view, pickedId]);
  const isDrawing = editing.draw.isOn;
  useLayoutEffect(() => view.setRoomToDraw(isDrawing), [view, isDrawing]);
  // However a drag ends, nothing fills in the switch any more.
  const { end } = dwell;
  useEffect(() => {
    if (heldBy === null) end();
  }, [heldBy, end]);

  useEffect(() => {
    const box = boxRef.current!;
    const isOnSwitch = ({ x, y }: { readonly x: number; readonly y: number }) => {
      const { left, top } = box.getBoundingClientRect();
      return latest.current.dwell.carry(left + x, top + y);
    };
    const hand = () => latest.current.editing.hand;
    const draw = () => latest.current.editing.draw;
    const speakers = () => latest.current.editing.speakers;
    // Only a room that is moved goes over the switch to another floor.
    const carry = (at: { readonly x: number; readonly y: number }) => {
      if (draw().isDrawing()) draw().carry(at);
      else if (speakers().holds()) speakers().carry(at);
      else hand().carry(at, hand().isSizing ? () => false : isOnSwitch);
    };
    return followFingers(
      box, view,
      (hit, at, grip) => {
        if (grip && 'speaker' in grip) speakers().pick(grip.speaker);
        else if (hit?.kind === 'floor') latest.current.onLevel(hit.id);
        else if (draw().isOn) draw().tap(at);
        else hand().tap(hit);
      },
      {
        take: (at, grip) => {
          if (draw().isOn) return draw().take(at);
          if (!grip || 'handle' in grip) return hand().take(at, grip?.handle);
          // Rooms that keys have moved are saved first.
          hand().pick(hand().pickedId);
          return speakers().take(at, grip.speaker);
        },
        isDrawing: () => draw().isOn,
        carry,
        drop: (at) => {
          if (at) carry(at);
          latest.current.dwell.end();
          if (draw().isDrawing()) draw().drop(at !== null);
          else if (speakers().holds()) speakers().drop(at !== null);
          else hand().drop(at !== null);
        },
      },
    );
  }, [view, boxRef]);

  useEffect(() => {
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key !== 'Escape' || event.repeat || event.defaultPrevented) return;
      event.preventDefault();
      const { hand, draw, speakers, onLeave } = latest.current.editing;
      if (!speakers.escape() && !hand.escape() && !draw.cancel()) onLeave();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);
  return null;
}

/** The steep view of one room, in which its speakers are dragged; the rest turns the picture. */
export function PlaceLayer({ view, boxRef, placing }: { readonly view: HouseView; readonly boxRef: RefObject<HTMLElement | null>; readonly placing: MovedSpeakers }) {
  const latest = useRef(placing);
  useLayoutEffect(() => {
    latest.current = placing;
  });
  const { viewRef } = placing;
  useLayoutEffect(() => {
    viewRef.current = view;
    // The front of the house is in front: left and front are what the numbers count from.
    view.setArranging(true, 0);
    return () => {
      view.holdSpeaker(null);
      view.setArranging(false);
      viewRef.current = null;
    };
  }, [view, viewRef]);
  useEffect(() => {
    const speakers = () => latest.current.speakers;
    return followFingers(boxRef.current!, view, (_hit, _at, grip) => {
      if (grip && 'speaker' in grip) speakers().pick(grip.speaker);
    }, {
      turns: true,
      take: (at, grip) => grip !== undefined && 'speaker' in grip && speakers().take(at, grip.speaker),
      isDrawing: () => false,
      carry: (at) => speakers().carry(at),
      drop: (at) => {
        if (at) speakers().carry(at);
        speakers().drop(at !== null);
      },
    });
  }, [view, boxRef]);
  return null;
}
