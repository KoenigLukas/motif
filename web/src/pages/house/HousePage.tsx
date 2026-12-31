import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { useSearchParams } from 'react-router';
import type { Room, Speaker } from '../../api';
import { Button, EmptyState, EntityIcon, ErrorAlert, PageHeader, SkeletonList } from '../../components';
import { useSession } from '../../session/SessionContext';
import { usePlaySheet } from '../playback/PlaySheet';
import { RoomCreateDialog } from '../rooms/RoomCreateDialog';
import { RoomPlanPositionDialog } from './RoomPlanPositionDialog';
import { sizeSentence } from './planUnits';
import { useHomePlaces, type HomePlaces } from '../rooms/useHomePlaces';
import { useFloors, type Floor } from '../shared/useFloors';
import { speakerPlace, type HomePlace } from '../shared/usePlaceState';
import { sessionWave } from '../playback/playbackPresentation';
import { EditBar, EditList, PlacingList } from './EditHouse';
import { FloorsDialog } from './FloorsDialog';
import { HouseList, RoomPanel, SpeakerPanel } from './HousePanel';
import { HouseStage } from './HouseStage';
import { levelWith, type Chosen } from './HouseView';
import styles from './House.module.css';
import { firstLevel, floorKey, musicOn } from './levels';
import { isPlanUnread } from './steps';
import { AddSpeakersButton, useAddSpeakers } from './useAddSpeakers';
import { useDeleteRoom } from './useDeleteRoom';
import { useArranging } from './useArranging';
import { useDrawRoom } from './useDrawRoom';
import { useExactSize } from './useExactSize';
import { useHouse, usePlans } from './useHouse';
import { useMoveMusic } from './useMoveMusic';
import { isHall, useRoomInHand } from './useRoomInHand';
import { useSpeakerInHand } from './useSpeakerInHand';
import { useWholeFloor } from './useWholeFloor';

const NONE: readonly never[] = [];

/** The open room whose speakers are moved; without `moves` only its size is set. */
interface PlacingRoom {
  readonly roomId: string;
  readonly moves: boolean;
}

interface HouseAddress {
  readonly chosen: Chosen;
  /** The key of a level; what is chosen stands on its own level, and that wins. */
  readonly floor: string | null;
  readonly show: (chosen: Chosen, floor: string | null) => void;
}

/** What is open, or else the floor, stands in the address, so that Back from a room's page comes to it again. */
function useAddress(): HouseAddress {
  const [query, setQuery] = useSearchParams();
  const [room, speaker] = [query.get('room'), query.get('speaker')];
  const chosen = useMemo((): Chosen => (speaker ? { kind: 'speaker', id: speaker } : room ? { kind: 'room', id: room } : null), [room, speaker]);
  const show = useCallback((next: Chosen, floor: string | null) => setQuery(next ? { [next.kind]: next.id } : floor === null ? {} : { floor }, { replace: true }), [setQuery]);
  return { chosen, floor: query.get('floor'), show };
}

/**
 * /house: the whole house as a model on a table. Every room stands there with low walls and its speakers in their
 * places; a room that plays is lit by its cover. A tap goes to a room or speaker and opens its controls, the ones of
 * the room's own page. The list beside it holds the same places, and is the page where nothing can be drawn.
 */
export function HousePage() {
  const intl = useIntl();
  const { me } = useSession();
  const places = useHomePlaces();
  const floors = useFloors();
  const [isManaging, setIsManaging] = useState(false);
  const [canDraw, setCanDraw] = useState(true);
  const [wantsEdit, setWantsEdit] = useState(false);
  const [placing, setPlacing] = useState<PlacingRoom | null>(null);
  const isAdmin = me?.isAdmin === true;
  const canEdit = isAdmin && canDraw;
  // Who gets the role back does not find the mode open.
  if (wantsEdit && !canEdit) setWantsEdit(false);
  const { rooms, speakers, stale } = places;
  const { state } = rooms;
  // Without its floors the house is one level for now: nothing can be arranged in it.
  const hasFloorList = floors.state.status === 'ready';
  const isEditing = wantsEdit && canEdit && state.status === 'ready' && hasFloorList;
  const pageRef = useRef<HTMLDivElement>(null);
  const wasEditing = useRef(false);
  useEffect(() => {
    const find = (what: string) => pageRef.current?.querySelector<HTMLElement>(what);
    if (wasEditing.current && !isEditing) (find('[data-house-edit]') ?? find('h1'))?.focus({ preventScroll: true });
    wasEditing.current = isEditing;
  }, [isEditing]);
  const failed = [state, speakers.state].find((each) => each.status === 'error');
  let body;
  if (!isEditing && state.status === 'ready' && state.data.length + (speakers.state.status === 'ready' ? speakers.state.data.length : 1) === 0) {
    body = (
      <EmptyState
        icon={<EntityIcon kind="room" size="lg" />}
        title={intl.formatMessage({ id: 'house.empty.title' })}
        body={intl.formatMessage({ id: 'house.empty.body' })}
        action={canEdit && hasFloorList ? (
          <Button type="button" variant="primary" onPress={() => setWantsEdit(true)}>{intl.formatMessage({ id: 'house.edit.open' })}</Button>
        ) : undefined}
      />
    );
  } else if (state.status === 'ready' && floors.state.status !== 'loading') {
    // Without floors to read, the house stands as without floors.
    body = <HouseBody places={places} floors={floors.floors} hasFloors={floors.state.status === 'ready'} rooms={state.data} canDraw={canDraw} onFail={() => setCanDraw(false)} isEditing={isEditing} onLeave={() => setWantsEdit(false)} onFloors={() => setIsManaging(true)} placing={placing} onPlacing={setPlacing} />;
  } else if (state.status !== 'error') {
    body = (
      <SkeletonList
        shape="page"
        statusText={intl.formatMessage({ id: 'house.loading' })}
        slowMessage={intl.formatMessage({ id: 'house.slowLoading' })}
        onRetry={rooms.retry}
      />
    );
  }
  return (
    <div ref={pageRef} className={styles.page} data-manage={isAdmin || placing !== null || undefined}>
      {/* The bar of the mode stands in for the heading. */}
      {isEditing || placing !== null ? null : (
        <PageHeader
          className={styles.header}
          title={intl.formatMessage({ id: 'house.title' })}
          back={{ to: '/rooms', label: intl.formatMessage({ id: 'shell.nav.rooms' }) }}
          action={canEdit ? (
            // Without its floors there is nothing to put a room on; the page says so and reads them again.
            floors.state.status === 'error' ? undefined : (
              <Button type="button" variant="secondary" data-house-edit="" onPress={() => setWantsEdit(true)}>{intl.formatMessage({ id: 'house.edit.open' })}</Button>
            )
          ) : isAdmin ? (
            <Button type="button" variant="secondary" onPress={() => setIsManaging(true)}>
              {intl.formatMessage({ id: 'house.floors.title' })}
            </Button>
          ) : undefined}
        />
      )}
      {failed?.status === 'error' ? <ErrorAlert error={failed.error} onRetry={places.retry} fills /> : null}
      {stale?.failure ? <ErrorAlert error={stale.failure} onRetry={stale.retry} /> : null}
      {floors.state.status === 'error' ? <ErrorAlert error={floors.state.error} onRetry={() => void floors.refresh()} /> : null}
      {floors.stale.failure ? <ErrorAlert error={floors.stale.failure} onRetry={floors.stale.retry} /> : null}
      {body}
      {isManaging ? <FloorsDialog floors={floors} onClose={() => setIsManaging(false)} /> : null}
    </div>
  );
}

function HouseBody({ places, floors: all, hasFloors, rooms: stored, canDraw, onFail, isEditing, onLeave, onFloors, placing, onPlacing }: {
  readonly placing: PlacingRoom | null;
  readonly onPlacing: (next: PlacingRoom | null) => void;
  readonly places: HomePlaces;
  readonly floors: readonly Floor[];
  /** The floors were read; without them the house is one level for now. */
  readonly hasFloors: boolean;
  readonly rooms: readonly Room[];
  readonly canDraw: boolean;
  /** The house cannot be drawn here. */
  readonly onFail: () => void;
  readonly isEditing: boolean;
  readonly onLeave: () => void;
  /** Opens the floors, to add, name, order or delete them. */
  readonly onFloors: () => void;
}) {
  const intl = useIntl();
  const { me, sessions, isSessionsLoading } = useSession();
  const { speakers: speakerList } = places;
  const nameOfFloor = (id: string | null) => all.find((floor) => floor.id === id)?.name ?? intl.formatMessage({ id: 'house.floors.without' });
  // Stays while the mode is off: what was dropped last may still be on its way.
  const plans = usePlans(stored);
  const arranging = useArranging(places.rooms, stored, nameOfFloor, plans, speakerList.refresh);
  const { rooms } = arranging;
  // A floor without a room to see says nothing, except to those who fill it.
  const isAdmin = me?.isAdmin === true;
  const floors = useMemo(() => (isAdmin ? all : all.filter(({ id }) => rooms.some(({ floorId }) => floorId === id))), [isAdmin, all, rooms]);
  const { speakers, outside, model } = useHouse(floors, rooms, speakerList.state, arranging.plans);
  const { chosen: asked, floor: askedFloor, show } = useAddress();
  /** The level shown last, and the floor the address named then. */
  const [last, setLast] = useState<{ readonly key: string; readonly asked: string | null } | null>(null);
  const [lastOpen, setLastOpen] = useState<string | null>(null);
  const { openPlaySheet, playSheet } = usePlaySheet();
  const sheetRef = useRef<HTMLDivElement>(null);
  const { move, question } = useMoveMusic();
  const wholeFloor = useWholeFloor(rooms);

  const speaker = asked?.kind === 'speaker' ? speakers.find(({ id }) => id === asked.id) : undefined;
  const room = rooms.find((each) => (asked?.kind === 'room' ? each.id === asked.id : each.members.some(({ id }) => id === speaker?.id)));
  // An address of something that is gone shows the whole house.
  const chosen = !isEditing && (speaker || (asked?.kind === 'room' && room)) ? asked : null;
  // It says so until the next choice, which changes the address.
  const gone = isEditing || chosen || !asked ? null : asked.kind === 'room' ? 'house.gone.room' : speakerList.state.status === 'ready' ? 'house.gone.speaker' : null;

  const inHouse = useMemo((): readonly HomePlace[] => [...rooms.map((each): HomePlace => ({ ...each, kind: 'room' })), ...outside.map(speakerPlace)], [rooms, outside]);
  const levels = model?.levels ?? NONE;
  const levelOf = (key: string | null) => levels.find(({ id }) => floorKey(id) === key);
  // It stays where it was when a room closes or an address names no floor; music that starts elsewhere moves nobody, and
  // neither does the floor of an old address that comes back. Where it opens waits for what plays.
  const level = model
    ? (levelWith(model, chosen) ??
      (last?.asked === askedFloor ? undefined : levelOf(askedFloor)) ??
      levelOf(last?.key ?? null) ??
      (last === null && isSessionsLoading ? undefined : firstLevel(levels, (each) => musicOn(each, inHouse, sessions) !== null)))
    : undefined;
  const levelNow = level ? floorKey(level.id) : null;
  if (levelNow !== null && hasFloors && (levelNow !== last?.key || askedFloor !== last.asked)) setLast({ key: levelNow, asked: askedFloor });
  const entries = levels.toReversed().map((each) => {
    const music = musicOn(each, inHouse, sessions);
    return {
      key: floorKey(each.id),
      name: nameOfFloor(each.id),
      music: music && { seed: music.id, wave: sessionWave(music) },
    };
  });

  const floorInAddress = canDraw && levels.length > 1 ? levelNow : null;
  const onChoose = (next: Chosen) => {
    setLastOpen(next === null ? (room?.id ?? speaker?.id ?? null) : null);
    show(next, floorInAddress);
  };
  const onLevel = useCallback((id: string | null) => {
    setLastOpen(null);
    // The address may name this floor already.
    setLast({ key: floorKey(id), asked: floorKey(id) });
    show(null, floorKey(id));
  }, [show]);
  const hand = useRoomInHand({ isOn: isEditing, arranging, model, level });
  const draw = useDrawRoom({ isOn: isEditing, viewRef: hand.viewRef, arranging, model, level });
  const unsized = useMemo(
    // One that is only on its way is not unsized: what offers its size would go and come, and take the focus with it.
    () => new Set(arranging.settled.filter((each) => isPlanUnread(each, arranging.settledPlans) && plans.failed.has(each.id)).map(({ id }) => id)),
    [arranging.settled, arranging.settledPlans, plans.failed],
  );
  const unsizable = useMemo(
    () => new Set(arranging.settled.filter((each) => isPlanUnread(each, arranging.settledPlans) || isHall(arranging.settledPlans?.get(each.id))).map(({ id }) => id)),
    [arranging.settled, arranging.settledPlans],
  );
  const mayMove = (of: Room) => of.rights.manage && of.members.some(({ id }) => speakers.some((each) => each.id === id && each.rights.manage));
  // It lasts while its room is open and this user may still do what it is for.
  const isPlacing = !isEditing && placing !== null && hasFloors && chosen?.kind === 'room' && chosen.id === placing.roomId && room !== undefined && room.rights.manage && (!placing.moves || mayMove(room));
  useEffect(() => {
    if (placing !== null && !isPlacing) onPlacing(null);
  }, [placing, isPlacing, onPlacing]);
  const moved = useSpeakerInHand({
    roomId: isEditing ? hand.pickedId : isPlacing ? placing.roomId : null,
    arranging, model, speakers, viewRef: hand.viewRef, canWrite: hasFloors && arranging.plans !== null, unread: plans.failed,
  });
  const { forget } = arranging;
  useEffect(() => (isPlacing ? forget : undefined), [isPlacing, forget]);
  const leave = useRef(() => undefined as void);
  useEffect(() => {
    leave.current = () => {
      if (!moved.escape()) onPlacing(null);
    };
  });
  useEffect(() => {
    if (!isPlacing) return undefined;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.repeat || event.defaultPrevented) return;
      event.preventDefault();
      leave.current();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [isPlacing]);
  const [numbered, setNumbered] = useState<string | null>(null);
  const exactSpeaker = numbered !== null && moved.ids.includes(numbered) ? room?.members.find(({ id }) => id === numbered) : undefined;
  const exact = useExactSize({ mode: isEditing ? 'house' : isPlacing ? 'speakers' : null, chosenId: !isEditing ? (room?.id ?? null) : hand.heldBy === null ? hand.pickedId : null, list: places.rooms, plans, arranging, model });
  const adding = useAddSpeakers(places, (roomId, speakerId) => {
    // Who closed the room meanwhile, or went on to another one, stays there.
    if (isEditing || chosen?.kind !== 'room' || chosen.id !== roomId) return;
    onPlacing({ roomId, moves: true });
    moved.pick(speakerId);
  });
  const deleting = useDeleteRoom({ isOn: isEditing, places, removeRoom: arranging.removeRoom, onDeleted: () => hand.pick(null) });
  const addButton = (isIcon: boolean) => (room && room.rights.manage && !isEditing ? <AddSpeakersButton room={room} isIcon={isIcon} onPress={() => adding.open(room)} /> : null);
  const onSaved = (saved: Speaker) => speakerList.setData(speakers.map((each) => (each.id === saved.id ? saved : each)));

  return (
    <>
      {isEditing ? (
        <EditBar
          floorName={nameOfFloor(level?.id ?? null)}
          canUndo={arranging.canUndo}
          onUndo={() => arranging.undo(levels)}
          onDone={onLeave}
          status={arranging.status}
          tools={<>
            <Button type="button" variant="secondary" onPress={onFloors}>{intl.formatMessage({ id: 'house.floors.title' })}</Button>
            {canDraw && model ? (<Button
              type="button"
              variant="secondary"
              className={styles.newRoom}
              aria-pressed={draw.isOn}
              onPress={({ pointerType }) => {
                hand.pick(null);
                // By keys there is nothing to draw with: the room takes the nearest free place.
                draw.start(pointerType === 'keyboard' || pointerType === 'virtual');
              }}
            >
              {intl.formatMessage({ id: 'house.edit.newRoom' })}
            </Button>) : null}
          </>}
        />
      ) : isPlacing && room ? (
        <EditBar
          kicker={intl.formatMessage({ id: placing.moves ? 'house.speakers.move' : 'house.speakers.size' })}
          floorName={room.name}
          canUndo={arranging.canUndo}
          onUndo={() => arranging.undo(levels)}
          onDone={() => onPlacing(null)}
          status={arranging.status}
          tools={unsized.has(room.id) ? undefined : (
            <Button type="button" variant="secondary" onPress={() => exact.open(room.id)}>{intl.formatMessage({ id: 'house.edit.exactSize' })}</Button>
          )}
        />
      ) : null}
      <div className={styles.body} data-picture={canDraw || undefined}>
        {canDraw ? (
          model && level ? (
            <HouseStage
              model={model}
              rooms={rooms}
              outside={outside}
              level={level.id}
              entries={entries}
              onLevel={onLevel}
              chosen={chosen}
              onChoose={onChoose}
              onMove={move}
              sheetRef={sheetRef}
              editing={isEditing ? { hand, draw, unsizable, onLeave, speakers: moved, viewRef: hand.viewRef } : null}
              placing={isPlacing ? { speakers: moved, viewRef: hand.viewRef } : null}
              onFail={onFail}
            />
          ) : (
            <div className={styles.stage} />
          )
        ) : (
          <p className={styles.noPicture}>{intl.formatMessage({ id: 'house.noPicture' })}</p>
        )}
        <div ref={sheetRef} className={styles.panel} data-open={(chosen !== null && !isPlacing) || undefined}>
          {isEditing ? (
            <EditList
              rooms={rooms.filter(({ id }) => level?.rooms.some((each) => each.id === id))}
              floors={[...floors.map(({ id, name }) => ({ id, name })).reverse(), { id: null, name: nameOfFloor(null) }].filter(({ id }) => id !== level?.id)}
              onFloor={(roomId, floorId) => {
                hand.toFloor(roomId, floorId);
                onLevel(floorId);
              }}
              hand={hand}
              unsized={unsized}
              onExactSize={exact.open}
              onDelete={deleting.open}
            />
          ) : isPlacing && room ? (
            <PlacingList room={room} speakers={moved} onExact={setNumbered} add={addButton(false)} />
          ) : chosen?.kind === 'speaker' && speaker ? (
            <SpeakerPanel key={speaker.id} speaker={speaker} room={room} onChoose={onChoose} onPlay={openPlaySheet} onSaved={onSaved} onRefresh={() => void speakerList.refresh()} />
          ) : chosen && room ? (
            <RoomPanel
              key={room.id}
              floors={floors}
              room={room}
              // Null: it has none. A plan that is not read, or cannot be, says nothing.
              plan={room.hasPlan ? arranging.plans?.get(room.id) : null}
              rooms={rooms}
              onMove={move}
              onPlayFloor={wholeFloor.play}
              onChoose={onChoose}
              onPlay={openPlaySheet}
              add={addButton(true)}
              place={hasFloors && room.rights.manage ? { moves: mayMove(room), onStart: () => onPlacing({ roomId: room.id, moves: mayMove(room) }) } : null}
            />
          ) : (
            <>
              {gone ? <p role="status" className={styles.gone}>{intl.formatMessage({ id: gone })}</p> : null}
              <HouseList floors={floors} rooms={rooms} outside={speakerList.state.status === 'ready' ? outside : NONE} onChoose={onChoose} returnTo={lastOpen} />
            </>
          )}
        </div>
        {playSheet}
        {question}
        {wholeFloor.question}
        {exact.dialog}
        {adding.dialog}
        {deleting.dialog}
        {exactSpeaker && moved.plan ? (
          <RoomPlanPositionDialog
            isOpen
            speakerName={exactSpeaker.name}
            plan={moved.plan}
            initial={moved.pointOf(exactSpeaker.id)}
            words={{
              description: intl.formatMessage({ id: 'house.speakers.roomIs' }, { size: sizeSentence(intl, moved.plan.width, moved.plan.height) }),
              bottom: intl.formatMessage({ id: 'house.speakers.front' }),
            }}
            onClose={() => setNumbered(null)}
            onSave={async (point) => {
              const outcome = await moved.saveExact(exactSpeaker.id, point);
              if (outcome.ok) setNumbered(null);
              return outcome;
            }}
          />
        ) : null}
        {draw.drawn ? (
          <RoomCreateDialog
            isOpen
            onFloor={draw.drawn.floorId}
            description={intl.formatMessage({ id: 'house.edit.name' })}
            onClose={() => void draw.cancel()}
            onCreated={(made) => {
              draw.made(made);
              draw.cancel();
              hand.pick(made.id);
            }}
          />
        ) : null}
      </div>
    </>
  );
}
