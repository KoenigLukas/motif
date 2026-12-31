import { useEffect, useId, useRef, type ReactNode, type Ref } from 'react';
import { Button as RacButton, Header, Menu, MenuItem, MenuSection, MenuTrigger, Popover } from 'react-aria-components';
import { useIntl } from 'react-intl';
import type { Room, RoomPlan, Speaker } from '../../api';
import { EntityIcon, IconButton, Link, SettingRows, SpeakerCabinet } from '../../components';
import { ArrangeIcon, ChevronRightIcon, CloseIcon, MoveOutIcon, RoomSizeIcon } from '../../icons';
import { useSession } from '../../session/SessionContext';
import { litProps, usePlaceHue } from '../../theme';
import { readPlayMemory } from '../playback/playMemory';
import { sessionWave } from '../playback/playbackPresentation';
import { playbackWords } from '../playback/player/PlaybackBarSong';
import { SpeakerSessionVolume } from '../playback/SpeakerSessionVolume';
import type { PlayHere } from '../shared/PlaceCardParts';
import { PlaceHero } from '../shared/PlaceHero';
import { SessionCover } from '../shared/SessionCover';
import { roomsByFloor, type Floor } from '../shared/useFloors';
import { usePlacePlayback } from '../shared/usePlacePlayback';
import { speakerPlace, usePlaceState, type HomePlace } from '../shared/usePlaceState';
import { SavedVolumeRow } from '../speakers/SavedVolumeRow';
import { useSpeakerHue } from '../speakers/useSpeakerHue';
import type { Chosen } from './HouseView';
import { formatMetres, sizeSentence } from './planUnits';
import { useMovable, type MoveMusic } from './useMoveMusic';
import { floorPlan, goesToFloor, useIsGoingToFloor, WholeFloorButton, type WholeFloor } from './useWholeFloor';
import overlay from '../../components/Overlay.module.css';
import styles from './House.module.css';

type Choose = (chosen: Chosen) => void;

/** One place of the list: its picture, its name and what plays there, lit as everywhere. */
function HousePlaceRow({ place, onPress, rowRef }: { readonly place: HomePlace; readonly onPress: () => void; readonly rowRef?: Ref<HTMLButtonElement> | undefined }) {
  const intl = useIntl();
  const state = usePlaceState(place);
  const music = state.kind === 'own' ? state.session : state.kind === 'guest' ? state.worn : undefined;
  const { light, low } = usePlacePlayback(place.id, music ? { state: 'playing', sessionId: music.id } : null);
  const words = music ? playbackWords(intl, music) : null;
  return (
    <li>
      <RacButton ref={rowRef} className={styles.row} onPress={onPress} data-low={low || undefined} {...litProps(light)}>
        <SessionCover session={music} placeId={place.id} moving={music !== undefined && sessionWave(music) === 'moving'} className={styles.rowCover} />
        <span className={styles.rowWords}>
          <span className={styles.rowName}>{place.name}</span>
          {words ? <> <span className={styles.rowSong}>{words.title}</span></> : null}
        </span>
      </RacButton>
    </li>
  );
}

/**
 * Every room, then every speaker without one: the same house for the keyboard, for screen readers and without a picture.
 * With floors it goes floor by floor, the highest first.
 */
export function HouseList({ floors, rooms, outside, onChoose, returnTo }: {
  readonly floors: readonly Floor[];
  readonly rooms: readonly Room[];
  readonly outside: readonly Speaker[];
  readonly onChoose: Choose;
  /** The place that was open last: it takes the focus back. */
  readonly returnTo: string | null;
}) {
  const intl = useIntl();
  const headingId = useId();
  const backRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (returnTo !== null) backRef.current?.focus();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, as the list comes back
  }, []);
  const refOf = (id: string) => (id === returnTo ? backRef : undefined);
  const rows = (ofRooms: readonly Room[], speakers: readonly Speaker[]) => (
    <>
      {ofRooms.map((room) => (
        <HousePlaceRow key={room.id} rowRef={refOf(room.id)} place={{ ...room, kind: 'room' }} onPress={() => onChoose({ kind: 'room', id: room.id })} />
      ))}
      {speakers.map((speaker) => (
        <HousePlaceRow key={speaker.id} rowRef={refOf(speaker.id)} place={speakerPlace(speaker)} onPress={() => onChoose({ kind: 'speaker', id: speaker.id })} />
      ))}
    </>
  );
  const label = intl.formatMessage({ id: 'house.list.label' });
  if (floors.length === 0) {
    return (
      // eslint-disable-next-line jsx-a11y/no-redundant-roles -- Safari drops the role of a list without markers.
      <ul role="list" className={styles.list} aria-label={label}>
        {rows(rooms, outside)}
      </ul>
    );
  }
  return (
    <div role="group" className={styles.levels} aria-label={label}>
      {roomsByFloor(floors, rooms).map(({ floor, rooms: ofFloor }) => {
        const speakers = floor ? [] : outside;
        if (ofFloor.length + speakers.length === 0) return null;
        const id = `${headingId}-${floor?.id ?? 'none'}`;
        return (
          <div key={floor?.id ?? 'none'}>
            <h2 id={id}>{floor?.name ?? intl.formatMessage({ id: 'house.floors.without' })}</h2>
            {/* eslint-disable-next-line jsx-a11y/no-redundant-roles -- as above */}
            <ul role="list" className={styles.list} aria-labelledby={id}>
              {rows(ofFloor, speakers)}
            </ul>
          </div>
        );
      })}
    </div>
  );
}

function PlacePanel({ place, onPlay, onClose, backTo, art, children }: {
  readonly place: HomePlace;
  readonly onPlay: PlayHere;
  readonly onClose: () => void;
  /** The room a speaker was opened in; without it, closing shows the whole house. */
  readonly backTo?: string | undefined;
  readonly art?: ReactNode;
  readonly children: ReactNode;
}) {
  const intl = useIntl();
  const { me } = useSession();
  const boxRef = useRef<HTMLDivElement>(null);
  // Opened from the list, the focus goes on to what it opened; a tap on the picture had none.
  useEffect(() => boxRef.current?.querySelector('h2')?.focus({ preventScroll: true }), []);
  return (
    <div ref={boxRef} className={styles.place}>
      <PlaceHero
        level={2}
        place={place}
        art={art}
        lastPlayed={me ? readPlayMemory(me.id, { kind: place.kind, id: place.id }) : null}
        onPlay={onPlay}
      >
        <div className={styles.more}>{children}</div>
      </PlaceHero>
      <IconButton variant="onPane" className={styles.close} aria-label={backTo === undefined ? intl.formatMessage({ id: 'house.view.whole' }) : intl.formatMessage({ id: 'house.view.room' }, { name: backTo })} onPress={onClose}>
        <CloseIcon />
      </IconButton>
    </div>
  );
}

/** Takes the music of a room to another one, as dragging its cover in the picture does. */
function MoveMenu({ floors, room, others, onMove }: { readonly floors: readonly Floor[]; readonly room: Room; readonly others: readonly Room[]; readonly onMove: MoveMusic['move'] }) {
  const intl = useIntl();
  const place: HomePlace = { ...room, kind: 'room' };
  const session = useMovable(place);
  if (!session || others.length === 0) return null;
  const label = intl.formatMessage({ id: 'house.move' });
  const item = ({ id, name, symbol }: Room) => (
    <MenuItem key={id} id={id} className={overlay.menuItem} textValue={name}>
      <EntityIcon kind="room" entity={{ name, symbol: symbol ?? null }} size="sm" />
      {name}
    </MenuItem>
  );
  return (
    <MenuTrigger>
      <RacButton className={styles.musicAction} aria-label={intl.formatMessage({ id: 'house.move.label' })}>
        <MoveOutIcon size="sm" />
        {intl.formatMessage({ id: 'house.move.short' })}
      </RacButton>
      <Popover className={overlay.menu} placement="bottom start">
        <Menu
          aria-label={label}
          onAction={(id) => {
            const to = others.find((other) => other.id === id);
            if (to) onMove(session, place, { ...to, kind: 'room' });
          }}
        >
          {floors.length === 0
            ? others.map(item)
            : roomsByFloor(floors, others).filter(({ rooms }) => rooms.length > 0).map(({ floor, rooms }) => (
              <MenuSection key={floor?.id ?? 'none'} id={floor?.id ?? 'none'}>
                <Header className={styles.menuHeader}>{floor?.name ?? intl.formatMessage({ id: 'house.floors.without' })}</Header>
                {rooms.map(item)}
              </MenuSection>
            ))}
        </Menu>
      </Popover>
    </MenuTrigger>
  );
}

/** Sends the music of a room to the other rooms of its floor, while one of them can take it. */
function FloorButton({ floors, room, rooms, onPlayFloor }: {
  readonly floors: readonly Floor[];
  readonly room: Room;
  readonly rooms: readonly Room[];
  readonly onPlayFloor: WholeFloor['play'];
}) {
  const { sessions } = useSession();
  const state = usePlaceState({ ...room, kind: 'room' });
  const session = state.kind === 'own' ? state.session : state.kind === 'guest' ? state.worn : undefined;
  const isRunning = useIsGoingToFloor(session?.id);
  const plan = session && goesToFloor(session) ? floorPlan(floors, rooms, room, session, sessions) : null;
  const isShown = isRunning || (plan !== null && plan.open.length > 0);
  return isShown ? <WholeFloorButton isRunning={isRunning} onPress={() => plan && onPlayFloor(plan)} /> : null;
}

/** A room with its controls, its speakers to go on to, and the way to its page. */
export function RoomPanel({ floors, room, plan, rooms, onMove, onPlayFloor, onChoose, onPlay, place, add }: {
  /** For those who manage the room: the way to more speakers. */
  readonly add: ReactNode;
  /** For those who manage the room: its speakers are moved, or else only its size is set. */
  readonly place: { readonly moves: boolean; readonly onStart: () => void } | null;
  readonly floors: readonly Floor[];
  readonly room: Room;
  /** The plan that gives its size and where its speakers stand; null: it has none; undefined: not known. */
  readonly plan: RoomPlan | null | undefined;
  readonly rooms: readonly Room[];
  readonly onMove: MoveMusic['move'];
  readonly onPlayFloor: WholeFloor['play'];
  readonly onChoose: Choose;
  readonly onPlay: PlayHere;
}) {
  const intl = useIntl();
  const hue = usePlaceHue(room.id);
  const id = useId();
  /** Where a speaker stands, in words, for whoever cannot see or move it in the picture. */
  const whereOf = (speakerId: string) => {
    const at = plan?.positions.find((each) => each.speakerId === speakerId);
    return at
      ? intl.formatMessage({ id: 'house.speakers.where' }, { x: formatMetres(intl, at.x), y: formatMetres(intl, at.y) })
      : intl.formatMessage({ id: 'house.speakers.notPlaced' });
  };
  return (
    <PlacePanel place={{ ...room, kind: 'room' }} onPlay={onPlay} onClose={() => onChoose(null)}>
      <div className={styles.musicActions}>
        <MoveMenu floors={floors} room={room} others={rooms.filter(({ id, rights, members }) => id !== room.id && rights.use && members.some(({ online }) => online))} onMove={onMove} />
        <FloorButton floors={floors} room={room} rooms={rooms} onPlayFloor={onPlayFloor} />
      </div>
      {room.members.length > 0 || add || place ? (
        <div>
          <div className={styles.speakersHead}>
            <h3 id={id}>{intl.formatMessage({ id: 'house.room.speakers' })}</h3>
            {place ? (
              <IconButton variant="quiet" aria-label={intl.formatMessage({ id: place.moves ? 'house.speakers.move' : 'house.speakers.size' })} onPress={place.onStart}>
                {place.moves ? <ArrangeIcon size="sm" /> : <RoomSizeIcon size="sm" />}
              </IconButton>
            ) : null}
            {add}
          </div>
          {room.members.length > 0 ? (
            // eslint-disable-next-line jsx-a11y/no-redundant-roles -- as above
            <ul role="list" className={styles.speakerRows} aria-labelledby={id}>
              {room.members.map(({ id: speakerId, name, online }) => (
                <li key={speakerId}>
                  <RacButton
                    className={styles.speakerRow}
                    data-off={!online || undefined}
                    aria-label={name}
                    aria-describedby={plan === undefined ? undefined : `${id}-${speakerId}`}
                    onPress={() => onChoose({ kind: 'speaker', id: speakerId })}
                  >
                    <SpeakerCabinet size="sm" hue={hue} />
                    <span className={styles.memberWords}>
                      <span>{name}</span>
                      {plan === undefined ? null : <span id={`${id}-${speakerId}`} className={styles.memberWhere}>{whereOf(speakerId)}</span>}
                    </span>
                    <ChevronRightIcon size="sm" />
                  </RacButton>
                </li>
              ))}
            </ul>
          ) : null}
        </div>
      ) : null}
      <div className={styles.cardFoot}>
        <Link href={`/rooms/${room.id}`} className={styles.toPage}>{intl.formatMessage({ id: 'house.open' }, { name: room.name })}</Link>
        {plan ? <span className={styles.roomSize}>{sizeSentence(intl, plan.width, plan.height)}</span> : null}
      </div>
    </PlacePanel>
  );
}

/** A speaker with its volume: that of the playback it takes part in, else the one it starts with. */
export function SpeakerPanel({ speaker, room, onChoose, onPlay, onSaved, onRefresh }: {
  readonly speaker: Speaker;
  readonly room: Room | undefined;
  readonly onChoose: Choose;
  readonly onPlay: PlayHere;
  readonly onSaved: (speaker: Speaker) => void;
  readonly onRefresh: () => void;
}) {
  const intl = useIntl();
  const place = speakerPlace(speaker);
  const state = usePlaceState(place);
  const hue = useSpeakerHue(speaker);
  return (
    <PlacePanel place={place} onPlay={onPlay} backTo={room?.name} onClose={() => onChoose(room ? { kind: 'room', id: room.id } : null)} art={<SpeakerCabinet size="lg" hue={hue} className={styles.cabinet} />}>
      {state.kind === 'own' ? null : speaker.playback.sessionVolume ? (
        <SpeakerSessionVolume speaker={speaker} onSaved={onSaved} onRefresh={onRefresh} />
      ) : (
        <SettingRows label={speaker.name}>
          <SavedVolumeRow speaker={speaker} onSaved={onSaved} onGone={onRefresh} onReload={onRefresh} />
        </SettingRows>
      )}
      <Link href={`/speakers/${speaker.id}`} className={styles.toPage}>{intl.formatMessage({ id: 'house.open' }, { name: speaker.name })}</Link>
    </PlacePanel>
  );
}
