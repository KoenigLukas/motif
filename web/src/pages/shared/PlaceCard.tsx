import { useRef, useState, type ReactNode, type RefObject } from 'react';
import { useIntl } from 'react-intl';
import type { ApiResult, PlaybackSession } from '../../api';
import { Button, EntityIcon, Link, Pane, SpotifyMark, useToast } from '../../components';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import type { RefreshResult } from '../../hooks/useResource';
import { useSession } from '../../session/SessionContext';
import type { Light } from '../../theme';
import { StopButton, StopOutcomeAlert } from '../playback/PlaybackBarStop';
import { sessionWave } from '../playback/playbackPresentation';
import type { PlayMemoryEntry } from '../playback/playMemory';
import { useChosenPlayback } from '../playback/player/ChosenPlayback';
import { FileControlAlert } from '../playback/player/PlaybackBarFile';
import { PlaybackLevelMark, playbackWords } from '../playback/player/PlaybackBarSong';
import { PlaybackBarVolume, PlaybackBarVolumeAlert } from '../playback/player/PlaybackBarVolume';
import { AddSpeakersDialog } from './AddSpeakersDialog';
import { addedToastTitle, type MembersChange } from './membersText';
import { GuestLinks, LastPlayed, PlaceNote, PlayHereButton, PlayPause, type PlayHere } from './PlaceCardParts';
import { SessionCover } from './SessionCover';
import { usePlacePlayback } from './usePlacePlayback';
import { useFocusLost, useFocusStays, usePlaceControls, usePlaceState, type HomePlace, type PlaceState } from './usePlaceState';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './PlaceCard.module.css';

export type { HomePlace } from './usePlaceState';

const PAGE_OF = { room: '/rooms', speakerGroup: '/speaker-groups', speaker: '/speakers' } as const;

interface FrameProps {
  readonly place: HomePlace;
  readonly nameRef: RefObject<HTMLAnchorElement | null>;
  /** The focused control goes with this state of the card. */
  readonly onFocusLost: () => void;
  readonly light?: Light | null;
  readonly low?: boolean;
  readonly dimmed?: boolean;
  /** The playback the bar and the side pane show. */
  readonly isChosen?: boolean;
  /** The playback the cover shows and opens; without one the tile is the hills of the place. */
  readonly session?: PlaybackSession | undefined;
  readonly mark?: ReactNode;
  readonly words?: ReactNode;
  readonly action?: ReactNode;
  /** The one line at the end of every card: volume, Play, or why neither is there. */
  readonly foot?: ReactNode;
  readonly alerts?: ReactNode;
}

/** Every card has the same two rows, so playing and quiet ones line up side by side. */
function Frame({ place, nameRef, onFocusLost, light = null, low = false, dimmed = false, isChosen = false, session, mark, words, action, foot, alerts }: FrameProps) {
  const intl = useIntl();
  const boxRef = useRef<HTMLDivElement>(null);
  useFocusLost(boxRef, onFocusLost);
  const offline = place.members.filter(({ online }) => !online).length;
  const symbol = <EntityIcon kind={place.kind} entity={place} />;
  const moving = session !== undefined && sessionWave(session) === 'moving';
  const cover = <SessionCover session={session} placeId={place.id} moving={moving} />;
  return (
    <Pane
      as="article"
      light={light}
      low={low}
      dimmed={dimmed}
      className={styles.card}
      aria-label={place.name}
      data-place-card={place.kind}
      data-chosen={isChosen || undefined}
    >
      <div ref={boxRef} className={styles.rows}>
        <div className={styles.head}>
          {session ? (
            <Link
              href={`/playback/${session.id}`}
              className={styles.coverLink}
              aria-label={intl.formatMessage({ id: 'playback.control.openOn' }, { name: place.name })}
            >
              {cover}
            </Link>
          ) : (
            <span className={styles.tile}>{cover}</span>
          )}
          <div className={styles.words}>
            <h2 className={styles.place}>
              <Link ref={nameRef} href={`${PAGE_OF[place.kind]}/${place.id}`} className={styles.name}>
                {symbol}
                <span>{place.name}</span>
              </Link>
              {mark}
            </h2>
            {words}
            {offline > 0 && !dimmed ? (
              <p className={styles.line}>
                {intl.formatMessage({ id: 'home.card.offline' }, { offline, total: place.members.length })}
              </p>
            ) : null}
          </div>
          {action}
        </div>
        {foot || alerts ? <div className={styles.foot}>{foot}</div> : null}
        {alerts}
      </div>
    </Pane>
  );
}

function SongWords({ session }: { readonly session: PlaybackSession }) {
  const intl = useIntl();
  const { title, line, state, showsState } = playbackWords(intl, session);
  return (
    <>
      <p className={styles.title}>{title}</p>
      {line ? <p className={styles.line}>{line}</p> : null}
      {showsState ? null : <span className={vhStyles.visuallyHidden}>{state}</span>}
      <SpotifyMark session={session} className={styles.spotify} />
    </>
  );
}

type StateProps = Pick<FrameProps, 'place' | 'nameRef' | 'onFocusLost'>;

/** The place plays its own music: its controls act on this playback only. */
function PlayingCard({ session, ...frame }: StateProps & { readonly session: PlaybackSession }) {
  const { place } = frame;
  const { name } = place;
  const { light, low } = usePlacePlayback(place.id, { state: 'playing', sessionId: session.id });
  const { chosen } = useChosenPlayback();
  const { can, stop, file, volume } = usePlaceControls(session, place);
  return (
    <Frame
      {...frame}
      session={session}
      light={light}
      low={low}
      isChosen={chosen?.id === session.id}
      // The highlighted card belongs to the player beside it, which says enough.
      mark={chosen?.id === session.id ? null : <PlaybackLevelMark session={session} />}
      words={<SongWords session={session} />}
      action={
        can.stop || can.toggle ? (
          <div className={styles.keys}>
            {can.stop ? <StopButton session={session} state={stop} originLabel={name} /> : null}
            {can.toggle ? <PlayPause name={name} toggle={can.toggle} control={file} className={styles.play} /> : null}
          </div>
        ) : null
      }
      foot={can.volume ? <div className={styles.volume}><PlaybackBarVolume volume={volume} name={name} /></div> : null}
      alerts={
        <>
          <FileControlAlert session={session} control={file} />
          <StopOutcomeAlert state={stop} />
          <PlaybackBarVolumeAlert volume={volume} />
        </>
      }
    />
  );
}

/** Its speakers play in playbacks started elsewhere: it wears that music only when all of them take part in one. */
function GuestCard({
  state,
  onPlay,
  ...frame
}: StateProps & { readonly state: Extract<PlaceState, { readonly kind: 'guest' }>; readonly onPlay: PlayHere }) {
  const { place } = frame;
  const { worn } = state;
  const { light, low } = usePlacePlayback(place.id, worn ? { state: 'playing', sessionId: worn.id } : null);
  return (
    <Frame
      {...frame}
      session={worn}
      light={light}
      low={low}
      mark={worn ? <PlaybackLevelMark session={worn} /> : null}
      words={worn ? <SongWords session={worn} /> : null}
      foot={
        <div className={styles.guests}>
          <GuestLinks place={place} state={state} className={styles.from} />
          {/* It does not play as a whole, so it still can. */}
          {!worn && place.rights.use ? <PlayHereButton place={place} again={null} onPlay={onPlay} className={styles.start} /> : null}
        </div>
      }
    />
  );
}

/** Nothing of its own plays: what it played last and Play, or the one reason why it cannot. */
function QuietCard({
  state,
  lastPlayed,
  onPlay,
  onAdd,
  addRef,
  ...frame
}: StateProps & {
  readonly state: PlaceState;
  readonly lastPlayed: PlayMemoryEntry | null | undefined;
  readonly onPlay: PlayHere;
  readonly onAdd: () => void;
  readonly addRef: RefObject<HTMLButtonElement | null>;
}) {
  const intl = useIntl();
  const { place } = frame;
  const { rights } = place;
  const canPlay = state.kind === 'quiet' && rights.use;
  const again = canPlay ? (lastPlayed ?? null) : null;
  const foot = canPlay ? (
    <PlayHereButton place={place} again={again} onPlay={onPlay} className={styles.start} />
  ) : state.kind === 'empty' && rights.manage ? (
    <Button ref={addRef} variant="onPane" fullWidth className={styles.start} onPress={onAdd}>
      {intl.formatMessage({ id: 'components.members.addSpeakers' })}
    </Button>
  ) : state.kind === 'quiet' ? null : (
    <PlaceNote place={place} state={state} className={styles.note} />
  );
  return (
    <Frame
      {...frame}
      dimmed={state.kind === 'offline'}
      foot={foot}
      words={again ? <LastPlayed entry={again} className={styles.last} /> : null}
    />
  );
}

export interface PlaceCardProps {
  readonly place: HomePlace;
  /** What this user started here last on this browser (FR-PLAY-009). */
  readonly lastPlayed?: PlayMemoryEntry | null | undefined;
  readonly onPlay: PlayHere;
  /** Sends the change of Add speakers; the answer is the whole room or group. */
  readonly saveMembers: (change: MembersChange) => Promise<ApiResult<{ readonly name: string }>>;
  /** Reads the list of the place again. */
  readonly onChanged: () => Promise<RefreshResult<readonly { readonly id: string }[]>>;
}

/**
 * A place on Home (FEAT-162, style lab "glass"): lit by its own music while it plays, gray with
 * a picture in its own colour while it is quiet, an outline while its speakers are off. The cover opens
 * the playback, the name the place.
 */
export function PlaceCard({ place, lastPlayed, onPlay, saveMembers, onChanged }: PlaceCardProps) {
  const intl = useIntl();
  const { refreshMe } = useSession();
  const { addToast } = useToast();
  const { focusAfterDialog } = useFocusHelpers();
  const nameRef = useRef<HTMLAnchorElement>(null);
  const addRef = useRef<HTMLButtonElement>(null);
  const [isAdding, setIsAdding] = useState(false);
  const frame: StateProps = { place, nameRef, onFocusLost: useFocusStays(nameRef) };
  const state = usePlaceState(place);
  return (
    <>
      {state.kind === 'own' ? (
        <PlayingCard key={state.session.id} {...frame} session={state.session} />
      ) : state.kind === 'guest' ? (
        <GuestCard key={state.sessions.map(({ id }) => id).join()} {...frame} state={state} onPlay={onPlay} />
      ) : (
        <QuietCard {...frame} state={state} lastPlayed={lastPlayed} onPlay={onPlay} onAdd={() => setIsAdding(true)} addRef={addRef} />
      )}
      {isAdding && place.kind !== 'speaker' ? (
        <AddSpeakersDialog
          variant={place.kind}
          itemId={place.id}
          itemName={place.name}
          memberIds={new Set(place.members.map(({ id }) => id))}
          save={saveMembers}
          onRefused={async (error) => {
            if (error.kind !== 'network' && error.code === 'forbidden') void refreshMe();
            const reread = await onChanged();
            return { gone: reread.ok && !reread.data.some(({ id }) => id === place.id) };
          }}
          onClose={() => {
            setIsAdding(false);
            focusAfterDialog(() => addRef.current ?? nameRef.current);
          }}
          onGone={() => {
            setIsAdding(false);
            void onChanged();
          }}
          onAdded={(_saved, added) => {
            setIsAdding(false);
            addToast({ variant: 'success', title: addedToastTitle(intl, added, place.name) });
            void onChanged().then(() => focusAfterDialog(() => nameRef.current));
          }}
        />
      ) : null}
    </>
  );
}
