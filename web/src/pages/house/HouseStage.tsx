import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from 'react';
import { useIntl } from 'react-intl';
import type { Room, Speaker } from '../../api';
import { IconButton } from '../../components';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { MinusIcon, PlusIcon, RotateIcon } from '../../icons';
import { useAppearance } from '../../theme/appearance';
import { useSoundOf } from '../shared/useSoundOf';
import { SessionCover } from '../shared/SessionCover';
import { speakerPlace, type HomePlace } from '../shared/usePlaceState';
import type { View } from './camera';
import { EditLayer, PlaceLayer, type Editing, type MovedSpeakers } from './EditHouse';
import { followFingers } from './fingers';
import { handlePoints } from './handles';
import { FloorSwitch, useDwell, type FloorEntry } from './FloorSwitch';
import { PlaceProbe, SchemeProbe, useSchemeKey } from './HouseProbe';
import { HouseView, levelWith, type Chosen, type HouseLevel, type HouseModel, type Look, type Scheme } from './HouseView';
import { floorKey } from './levels';
import { SPEAKER, WALL } from './meshes';
import { cm, HANDLES, type Outline } from './snapping';
import { formatMetres } from './planUnits';
import { MusicPlate, type Carried } from './MusicPlate';
import type { MoveMusic } from './useMoveMusic';
import styles from './House.module.css';

export interface HouseStageProps {
  readonly model: HouseModel;
  readonly rooms: readonly Room[];
  readonly outside: readonly Speaker[];
  /** The current level. What is chosen stands on its own level, and that wins. */
  readonly level: string | null;
  /** The levels for the switch, the highest first. */
  readonly entries: readonly FloorEntry[];
  /** A tap on another level, or its entry in the switch. */
  readonly onLevel: (id: string | null) => void;
  readonly chosen: Chosen;
  readonly onChoose: (chosen: Chosen) => void;
  readonly onMove: MoveMusic['move'];
  /** The house is edited: rooms are moved and sized, and nothing opens or is carried away. */
  readonly editing: Editing | null;
  /** The speakers of the open room are moved. */
  readonly placing: MovedSpeakers | null;
  /** What lies over the lower end of the picture, on a phone. */
  readonly sheetRef: RefObject<HTMLElement | null>;
  /** The house cannot be drawn here. */
  readonly onFail: () => void;
}

const TURN = Math.PI / 4;
const ZOOM = 0.72;

/** The part of the picture that names may lie in, and the switch in it. */
interface NameArea {
  readonly from: number;
  readonly to: number;
  readonly taken: { readonly right: number; readonly top: number; readonly bottom: number } | null;
}

/**
 * Names lie on the page, not in the picture: they stay sharp and take the fonts of the app. None lies under the heading
 * or the switch, and those of other levels are hidden but stay: music carried from there is still held by its plate.
 * They are hidden by a mark that only makes them see-through: a plate that is not displayed or not visible may lose the finger.
 */
function layNames(box: HTMLElement, view: View, { base, ground, rooms, speakers }: HouseLevel, { from, to, taken }: NameArea, pickedId: string | null): void {
  const [toX, toZ] = [view.position[0] - ground.x, view.position[2] - ground.z];
  const shown: { x: number; y: number; half: number }[] = [];
  for (const name of box.children as HTMLCollectionOf<HTMLElement>) {
    const { place, kind, inside } = name.dataset;
    let at: { x: number; y: number; scale: number };
    let width: number;
    if (kind === 'room') {
      const room = rooms.find(({ id }) => id === place);
      if (!room) {
        name.toggleAttribute('data-hidden', true);
        continue;
      }
      // On the wall that is nearest to the eye, as a plate with its name; the chosen room of the mode has handles there.
      const isSide = Math.abs(toX) > Math.abs(toZ);
      const out = WALL.thickness / 2;
      at = place === pickedId ? view.toStage([room.x, base, room.z]) : view.toStage([
        room.x + (isSide ? Math.sign(toX) * (room.width / 2 + out) : 0), base + WALL.height * 0.6,
        room.z + (isSide ? 0 : Math.sign(toZ) * (room.depth / 2 + out)),
      ]);
      width = (isSide ? room.depth : room.width) * at.scale;
    } else {
      const speaker = speakers.find(({ id }) => id === place);
      if (!speaker) {
        name.toggleAttribute('data-hidden', true);
        continue;
      }
      at = view.toStage([speaker.x, base + (speaker.roomId === null ? -0.05 : SPEAKER.height + 0.2), speaker.z + (speaker.roomId === null ? 0.3 : 0)]);
      width = 1.45 * at.scale;
    }
    name.style.transform = `translate(${at.x.toFixed(1)}px, ${at.y.toFixed(1)}px)`;
    name.style.setProperty('--room', `${Math.max(56, width).toFixed(0)}px`);
    const half = name.textContent.length * 3.4 + 8;
    let isHidden = at.y > to || at.y < from || (taken !== null && at.x - half < taken.right && at.y > taken.top - 12 && at.y < taken.bottom + 12);
    if (inside !== undefined && !isHidden) {
      // Speakers close together would write over each other; the names of all stand in the panel.
      const { x, y } = at;
      isHidden = shown.some((other) => Math.abs(other.x - x) < other.half + half && Math.abs(other.y - y) < 22);
      if (!isHidden) shown.push({ x, y, half });
    }
    name.toggleAttribute('data-hidden', isHidden);
  }
}

/** The places where speakers are taken, the handles of the chosen room, and under its name the size that changes. */
function layMarks(grips: HTMLElement, handles: HTMLElement | null, label: HTMLElement | null, view: View, { base, rooms, speakers }: HouseLevel, pickedId: string | null, measure: Outline | null): void {
  for (const grip of grips.children as HTMLCollectionOf<HTMLElement>) {
    const speaker = speakers.find(({ id }) => id === grip.dataset.speakerGrip);
    grip.toggleAttribute('data-hidden', !speaker);
    if (!speaker) continue;
    const at = view.toStage([speaker.x, base + SPEAKER.height / 2, speaker.z]);
    grip.style.transform = `translate(${at.x.toFixed(1)}px, ${at.y.toFixed(1)}px)`;
  }
  if (!handles) return;
  const room = rooms.find(({ id }) => id === pickedId);
  const points = room && handlePoints(room, base + WALL.height, view.toStage);
  for (const handle of handles.children as HTMLCollectionOf<HTMLElement>) {
    const point = points?.[Number(handle.dataset.handle)];
    handle.toggleAttribute('data-hidden', !point);
    if (!point) continue;
    handle.style.transform = `translate(${point.x.toFixed(1)}px, ${point.y.toFixed(1)}px)`;
    handle.style.cursor = point.cursor;
    handle.style.setProperty('--dot-x', `${point.dot.x.toFixed(1)}px`);
    handle.style.setProperty('--dot-y', `${point.dot.y.toFixed(1)}px`);
  }
  if (!label || !measure) return;
  const at = view.toStage([measure.x, base, measure.z]);
  label.style.transform = `translate(${at.x.toFixed(1)}px, ${at.y.toFixed(1)}px)`;
}

/** The picture of the house, to turn, to zoom and to tap. For the eye and the finger only: the list beside it does all of it too. */
export function HouseStage({ model, rooms, outside, level, entries, onLevel, chosen, onChoose, onMove, editing, placing, sheetRef, onFail }: HouseStageProps) {
  const intl = useIntl();
  const stageRef = useRef<HTMLDivElement>(null);
  const boxRef = useRef<HTMLDivElement>(null);
  const namesRef = useRef<HTMLDivElement>(null);
  const handlesRef = useRef<HTMLDivElement>(null);
  const gripsRef = useRef<HTMLDivElement>(null);
  const measureRef = useRef<HTMLSpanElement>(null);
  const toolsRef = useRef<HTMLDivElement>(null);
  const marked = useRef<{ picked: string | null; measure: Outline | null }>({ picked: null, measure: null });
  const switchRef = useRef<HTMLDivElement>(null);
  const taken = useRef<NameArea['taken']>(null);
  const [view, setView] = useState<HouseView | null>(null);
  const current = levelWith(model, chosen) ?? model.levels.find(({ id }) => id === level) ?? model.levels[0]!;
  const latest = useRef({ onLevel, onChoose, onFail });
  useLayoutEffect(() => {
    latest.current = { onLevel, onChoose, onFail };
  });

  useEffect(() => {
    const box = boxRef.current!;
    // Its own element each time: a given-up picture leaves nothing behind.
    const canvas = document.createElement('canvas');
    let house: HouseView;
    try {
      house = new HouseView(canvas, {
        onDraw: (drawn, level) => {
          const { picked, measure } = marked.current;
          if (namesRef.current) layNames(namesRef.current, drawn, level, { from: 12 - box.offsetTop, to: box.clientHeight + 20, taken: taken.current }, picked);
          if (gripsRef.current) layMarks(gripsRef.current, handlesRef.current, measureRef.current, drawn, level, picked, measure);
        },
        onLost: () => latest.current.onFail(),
      });
    } catch {
      latest.current.onFail();
      return undefined;
    }
    box.prepend(canvas);
    setView(house);
    return () => {
      house.dispose();
      canvas.remove();
      setView(null);
    };
  }, []);

  const isOpen = chosen !== null;
  const hasSwitch = entries.length > 1 && placing === null;
  const isEditing = editing !== null;
  /** Things are moved: nothing opens or is carried away. */
  const isWorking = isEditing || placing !== null;
  const isNarrow = useMediaQuery('(max-width: 899.98px)');
  // The size comes first, so that the first picture is the right one.
  useLayoutEffect(() => {
    if (!view) return undefined;
    const box = boxRef.current!;
    const measure = () => {
      const { width, height, top, bottom, left, right } = box.getBoundingClientRect();
      const sheet = sheetRef.current?.getBoundingClientRect();
      const isOver = sheet !== undefined && sheet.top < bottom - 1 && sheet.left < right - 1;
      const covered = isOver ? Math.max(0, bottom - sheet.top) : 0;
      const { style } = stageRef.current!;
      style.setProperty('--covered', `${covered}px`);
      // Over an open room the switch only shows while something is carried: the picture keeps its place then.
      const floors = isOver && isOpen ? undefined : switchRef.current?.getBoundingClientRect();
      taken.current = floors && floors.width > 0 ? { right: floors.right - left, top: floors.top - top, bottom: floors.bottom - top } : null;
      style.setProperty('--beside', `${taken.current ? taken.current.right + box.offsetLeft : 0}px`);
      // While a phone edits, the floor has the whole width, under the switch and the buttons.
      const isUnder = isWorking && isNarrow;
      const lowest = isUnder ? Math.max(floors?.bottom ?? 0, toolsRef.current?.getBoundingClientRect().bottom ?? 0) - top : 0;
      view.setStage({ width, height, covered, above: Math.max(0, stageRef.current!.getBoundingClientRect().top - top, lowest), beside: isUnder ? 0 : (taken.current?.right ?? 0) }, window.devicePixelRatio);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(box);
    for (const each of [sheetRef.current, switchRef.current]) if (each) observer.observe(each);
    return () => observer.disconnect();
  }, [view, sheetRef, isOpen, hasSwitch, isWorking, isNarrow]);

  // The level comes before the house, so that the first picture is of it and nothing travels there.
  useLayoutEffect(() => view?.setLevel(current.id), [view, current.id]);
  useLayoutEffect(() => view?.setModel(model), [view, model]);
  useLayoutEffect(() => view?.choose(chosen), [view, chosen]);

  const hand = editing?.hand;
  const pickedId = hand?.pickedId ?? null;
  const measure = hand?.measure ?? editing?.draw.measure ?? null;
  // A moved room has no handles, and a hall is sized with numbers only.
  const hasHandles = pickedId !== null && !editing!.draw.isOn && (hand!.heldBy !== 'finger' || hand!.isSizing) && (hand!.isSizing || !editing!.unsizable.has(pickedId));
  const speakers = (editing ?? placing)?.speakers;
  const isFree = isWorking && !hand?.heldBy;
  useLayoutEffect(() => {
    if (isFree) view?.refit();
  }, [view, model, isFree]);
  // A room that is moved takes its speakers along, and a drawing goes over them.
  const grips = speakers && hand?.heldBy !== 'finger' && !editing?.draw.isOn ? speakers.ids : [];
  const gripped = grips.join();
  useLayoutEffect(() => {
    marked.current = { picked: pickedId, measure };
    // What changed lies on the picture, not in it: it is drawn once more so that the marks follow.
    if (isWorking) view?.draw();
  }, [view, isWorking, pickedId, measure, hasHandles, gripped]);

  const isCalm = useMediaQuery('(prefers-reduced-motion: reduce)');
  const isCalmHere = useAppearance().settings.motion;
  useLayoutEffect(() => view?.setStill(isCalm || isCalmHere), [view, isCalm, isCalmHere]);

  const soundOf = useSoundOf();
  const members = [...rooms.flatMap((room) => room.members), ...outside];
  const heard = members.filter(soundOf).map(({ id }) => id).join();
  useLayoutEffect(() => view?.setSounding(new Set(heard.split(','))), [view, heard]);

  const schemeKey = useSchemeKey();
  const onLook = useCallback((id: string, look: Look | null) => view?.setLook(id, look), [view]);
  const onScheme = useCallback((scheme: Scheme) => view?.setScheme(scheme), [view]);

  useEffect(() => {
    if (!view || isWorking) return undefined;
    return followFingers(boxRef.current!, view, (hit) => (hit?.kind === 'floor' ? latest.current.onLevel(hit.id) : latest.current.onChoose(hit)));
  }, [view, isWorking]);

  const goTo = (key: string) => {
    const to = model.levels.find(({ id }) => floorKey(id) === key);
    if (to) onLevel(to.id);
  };
  const dwell = useDwell(switchRef, floorKey(current.id), goTo);
  const [carried, setCarried] = useState<(Carried & { readonly isOnSwitch: boolean }) | null>(null);
  /** The place under the finger that could take the music: a speaker stands for its room. */
  const under = ({ x, y, from }: Carried, isOnSwitch: boolean): HomePlace | null => {
    const hit = isOnSwitch ? null : view?.hit(x, y);
    // A floor takes no music.
    if (!hit || hit.kind === 'floor') return null;
    const roomId = hit.kind === 'speaker' ? current.speakers.find(({ id }) => id === hit.id)?.roomId : hit.id;
    const room = rooms.find(({ id }) => id === roomId);
    const speaker = outside.find(({ id }) => id === hit.id);
    const place: HomePlace | null = room ? { ...room, kind: 'room' } : speaker ? speakerPlace(speaker) : null;
    return place?.rights.use && place.id !== from.id ? place : null;
  };
  const target = carried ? under(carried, carried.isOnSwitch) : null;
  const overSwitch = ({ x, y }: Carried): boolean => {
    const { left, top } = boxRef.current!.getBoundingClientRect();
    return dwell.carry(left + x, top + y);
  };
  const onCarry = (next: Carried) => setCarried({ ...next, isOnSwitch: overSwitch(next) });
  const onDrop = (dropped: Carried | null) => {
    const to = dropped && under(dropped, overSwitch(dropped));
    dwell.end();
    setCarried(null);
    if (dropped && to) onMove(dropped.session, dropped.from, to);
  };

  const isCarrying = carried !== null || editing?.hand.heldBy === 'finger';
  const named = chosen?.kind === 'speaker' ? current.speakers.find(({ id }) => id === chosen.id)?.roomId : chosen?.id;
  // Moved in the page, a plate would lose the finger that holds it: their order never changes.
  const plates = useMemo(() => [...rooms].sort((a, b) => (a.id < b.id ? -1 : 1)), [rooms]);
  const isBare = current.id !== null && current.rooms.length + current.speakers.length === 0;
  const button = (id: 'turn' | 'closer' | 'away', icon: ReactNode, onPress: () => void) => (
    <IconButton variant="secondary" aria-label={intl.formatMessage({ id: `house.view.${id}` })} onPress={onPress}>{icon}</IconButton>
  );
  return (
    <div ref={stageRef} className={styles.stage} data-carrying={isCarrying || undefined}>
      <div ref={boxRef} className={styles.picture} aria-hidden="true" data-house-picture="">
        <div ref={namesRef} className={styles.names}>
          {plates.map((room) => (
            <span key={room.id} data-place={room.id} data-kind="room" data-away={(chosen && named !== room.id) || undefined} data-target={target?.id === room.id || undefined} data-held={carried?.from.id === room.id || undefined}>
              {isWorking ? <b>{room.name}</b> : <MusicPlate place={{ ...room, kind: 'room' }} onCarry={onCarry} onDrop={onDrop} onTap={() => onChoose({ kind: 'room', id: room.id })} />}
            </span>
          ))}
          {[...rooms.filter(({ id }) => id === named).flatMap((room) => room.members), ...(chosen === null || named === null ? outside : [])].sort((a, b) => Number(b.id === chosen?.id) - Number(a.id === chosen?.id)).map((speaker) => (
            <span key={speaker.id} data-place={speaker.id} data-kind="speaker" data-inside={named || undefined}>
              <b>{speaker.name}</b>
            </span>
          ))}
        </div>
        {isWorking ? (
          <div ref={gripsRef} className={styles.grips}>
            {grips.map((id) => <span key={id} data-speaker-grip={id} data-picked={id === speakers!.pickedId || undefined} data-hidden="" />)}
          </div>
        ) : null}
        {isEditing ? (
          <>
            <div ref={handlesRef} className={styles.handles}>
              {hasHandles ? HANDLES.map((handle, index) => <span key={`${handle.x},${handle.z}`} data-handle={index} data-hidden="" />) : null}
            </div>
            {measure ? (
              <span ref={measureRef} className={styles.measure} data-house-measure="">
                <b>{intl.formatMessage({ id: 'house.edit.measure' }, { width: formatMetres(intl, cm(measure.width)), depth: formatMetres(intl, cm(measure.depth)) })}</b>
              </span>
            ) : null}
          </>
        ) : null}
      </div>
      {hasSwitch ? (
        <div className={styles.floors} data-open={isOpen || undefined}>
          <FloorSwitch entries={entries} value={floorKey(current.id)} onChange={goTo} boxRef={switchRef} filling={dwell.filling} isCarrying={isCarrying} />
        </div>
      ) : null}
      {isBare && !editing?.draw.isOn ? <p className={styles.bare}>{intl.formatMessage({ id: 'house.floors.noRooms' })}</p> : null}
      {editing?.draw.isOn ? <p className={styles.drawHint}>{intl.formatMessage({ id: 'house.edit.drawHint' })}</p> : null}
      {carried ? (
        <div className={styles.air} aria-hidden="true">
          <span className={styles.carried} data-over={target !== null || undefined} data-on-switch={carried.isOnSwitch || undefined} style={{ transform: `translate(${carried.x}px, ${carried.y}px)` }}>
            <SessionCover session={carried.session} className={styles.carriedCover} />
          </span>
        </div>
      ) : null}
      <div ref={toolsRef} className={styles.tools} role="group" aria-label={intl.formatMessage({ id: 'house.view.label' })}>
        {button('turn', <RotateIcon />, () => view?.turn(isWorking ? 2 * TURN : TURN, 0, false))}
        {button('closer', <PlusIcon />, () => view?.zoom(ZOOM, false))}
        {button('away', <MinusIcon />, () => view?.zoom(1 / ZOOM, false))}
      </div>
      {view ? (
        <>
          {editing ? <EditLayer view={view} boxRef={boxRef} dwell={dwell} editing={editing} onLevel={onLevel} /> : null}
          {placing ? <PlaceLayer view={view} boxRef={boxRef} placing={placing} /> : null}
          <SchemeProbe schemeKey={schemeKey} onScheme={onScheme} />
          {rooms.map((room) => <PlaceProbe key={room.id} place={{ ...room, kind: 'room' }} schemeKey={schemeKey} onLook={onLook} />)}
          {outside.map((speaker) => <PlaceProbe key={speaker.id} place={speakerPlace(speaker)} schemeKey={schemeKey} onLook={onLook} />)}
        </>
      ) : null}
    </div>
  );
}
