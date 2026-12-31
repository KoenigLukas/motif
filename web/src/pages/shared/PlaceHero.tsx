import { useId, useLayoutEffect, useRef, useState, type ReactNode, type Ref, type RefObject } from 'react';
import { Button as RacButton } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { receivedAtOf, shownTitle, type PlaybackSession } from '../../api';
import { EntityIcon, IconButton, Link, Pane, PlaybackProgress, SpotifyMark, usePlaybackPosition } from '../../components';
import { ChevronDownIcon, PencilIcon, SkipBackIcon, SkipForwardIcon } from '../../icons';
import { StopButton, StopOutcomeAlert } from '../playback/PlaybackBarStop';
import { sessionWave } from '../playback/playbackPresentation';
import type { PlayMemoryEntry } from '../playback/playMemory';
import { FileControlAlert, isLastFile, type FileControl } from '../playback/player/PlaybackBarFile';
import type { PlaybackAbilities } from '../playback/player/PlaybackBarAbilities';
import { PlaybackLevelMark, playbackWords } from '../playback/player/PlaybackBarSong';
import { PlaybackBarVolume, PlaybackBarVolumeAlert } from '../playback/player/PlaybackBarVolume';
import { skipName } from '../playback/player/skipName';
import { GuestLinks, LastPlayed, PlaceNote, PlayHereButton, PlayPause, type PlayHere } from './PlaceCardParts';
import { SessionCover } from './SessionCover';
import { usePlacePlayback } from './usePlacePlayback';
import { useFocusLost, useFocusStays, usePlaceControls, usePlaceState, type HomePlace } from './usePlaceState';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './PlaceHero.module.css';

/** A part that comes and goes with what plays. It has no box of its own; a focus it held goes to `onLost`. */
function Passing({ onLost, children }: { readonly onLost: () => void; readonly children: ReactNode }) {
  const boxRef = useRef<HTMLDivElement>(null);
  useFocusLost(boxRef, onLost);
  return <div ref={boxRef} className={styles.passing}>{children}</div>;
}

/** The links to the playbacks elsewhere, each a part of its own: one that ends takes no focus from the others. */
function GuestParts({ onLost, ...links }: Parameters<typeof GuestLinks>[0] & { readonly onLost: () => void }) {
  return GuestLinks(links).map((link) => (
    <Passing key={link.key} onLost={onLost}>
      {link}
    </Passing>
  ));
}

/** Previous or Next of the place's own playback: one request at a time, a blocked button stays focusable. */
function SkipKey({
  session,
  name,
  can,
  file,
  control,
}: {
  readonly session: PlaybackSession;
  readonly name: string;
  readonly can: PlaybackAbilities;
  readonly file: FileControl;
  readonly control: 'previous' | 'next';
}) {
  const intl = useIntl();
  const noteId = useId();
  const { pending } = file;
  const isNext = control === 'next';
  const own = pending === control;
  const isLast = isNext && isLastFile(session);
  const inert = isLast || file.waitSeconds > 0 || (pending !== null && !own);
  const lastFile = intl.formatMessage({ id: 'shell.playbackBar.lastFile' });
  return (
    <>
      <IconButton
        variant="quiet"
        className={styles.skip}
        aria-label={skipName(intl, can, control, own, name)}
        tooltip={
          isLast
            ? lastFile
            : intl.formatMessage({ id: isNext ? `shell.fileControl.label.${own ? 'nexting' : 'next'}` : 'components.transport.previous' })
        }
        aria-describedby={isLast ? noteId : undefined}
        aria-disabled={inert || undefined}
        isPending={own}
        onPress={inert ? () => undefined : isNext ? file.pressNext : file.pressPrevious}
      >
        {isNext ? <SkipForwardIcon /> : <SkipBackIcon />}
      </IconButton>
      {isLast ? <span id={noteId} className={vhStyles.visuallyHidden}>{lastFile}</span> : null}
    </>
  );
}

/** Where the song is; the line seeks while no other control runs (D-231). */
function SongTime({ session, onSeek }: { readonly session: PlaybackSession; readonly onSeek: FileControl['seek'] | undefined }) {
  const { file } = session;
  const trackKey = `${session.incarnation}/${file?.currentPosition ?? ''}`;
  const shown = usePlaybackPosition({
    positionMs: file?.mediaPositionMs ?? 0,
    receivedAt: receivedAtOf(session),
    durationMs: file?.mediaDurationMs,
    playing: session.sourceStatus === 'connected',
    key: trackKey,
  });
  return file ? (
    <PlaybackProgress
      className={styles.progress}
      positionMs={shown}
      durationMs={file.mediaDurationMs}
      fileName={shownTitle(file.currentTitle, file.currentFileName)}
      trackKey={trackKey}
      onSeek={onSeek}
      seekKey={`${file.currentPosition}/${file.currentFileName}`}
    />
  ) : null;
}

/** The controls of the playback this place started: they act on no other one. */
function OwnControls({ place, session }: { readonly place: HomePlace; readonly session: PlaybackSession }) {
  const { name } = place;
  const { can, stop, file, volume } = usePlaceControls(session, place);
  const maySeek = can.seek && file.waitSeconds === 0 && (file.pending === null || file.pending === 'seek');
  const skip = { session, name, can, file };
  const hasKeys = can.previous || can.toggle !== null || can.next || can.stop;
  return (
    <>
      {hasKeys || can.position ? (
        <div className={styles.play}>
          {hasKeys ? (
            <div className={styles.transport}>
              {can.previous ? <SkipKey {...skip} control="previous" /> : null}
              {can.toggle ? <PlayPause name={name} toggle={can.toggle} control={file} className={styles.toggle} /> : null}
              {can.next ? <SkipKey {...skip} control="next" /> : null}
              {can.stop ? <StopButton session={session} state={stop} originLabel={name} className={styles.stop} /> : null}
            </div>
          ) : null}
          {can.position ? <SongTime session={session} onSeek={maySeek ? file.seek : undefined} /> : null}
        </div>
      ) : null}
      {can.volume ? (
        <div className={styles.level}>
          <div className={styles.volume}><PlaybackBarVolume volume={volume} name={name} /></div>
        </div>
      ) : null}
      <FileControlAlert session={session} control={file} />
      <StopOutcomeAlert state={stop} />
      <PlaybackBarVolumeAlert volume={volume} />
    </>
  );
}

/** The user's own words about the place: two lines, and a press opens the rest. */
function PlaceDescription({ text }: { readonly text: string }) {
  const lineRef = useRef<HTMLSpanElement>(null);
  const [isOpen, setIsOpen] = useState(false);
  const [isLong, setIsLong] = useState(false);
  useLayoutEffect(() => {
    const line = lineRef.current;
    if (!line || isOpen) return undefined;
    const measure = () => setIsLong(line.scrollHeight > line.clientHeight + 1);
    measure();
    if (typeof ResizeObserver === 'undefined') return undefined;
    const observer = new ResizeObserver(measure);
    observer.observe(line);
    return () => observer.disconnect();
  }, [text, isOpen, isLong]);
  const words = <span ref={lineRef} className={styles.descriptionText} data-open={isOpen || undefined}>{text}</span>;
  return isLong ? (
    <RacButton className={styles.description} aria-expanded={isOpen} onPress={() => setIsOpen(!isOpen)}>
      {words}
      <ChevronDownIcon size="sm" />
    </RacButton>
  ) : (
    <p className={styles.description}>{words}</p>
  );
}

export interface PlaceHeroProps {
  /** A room, a speaker group or a speaker. */
  readonly place: HomePlace;
  /** Drawn in place of the cover or symbol, for example a speaker's cabinet. Decorative. */
  readonly art?: ReactNode;
  /** What this user started here last on this browser (FR-PLAY-009). */
  readonly lastPlayed?: PlayMemoryEntry | null | undefined;
  readonly onPlay: PlayHere;
  /** The pencil at the end of the name; left out, there is none. */
  readonly onEdit?: (() => void) | undefined;
  readonly editRef?: Ref<HTMLButtonElement>;
  /** 2 where the page has a heading of its own, as in the house. */
  readonly level?: 1 | 2;
  /** More about the place at the end of the pane. */
  readonly children?: ReactNode;
}

/**
 * The head of a place's own page (FEAT-163, style lab "glass"): its cover, song and controls while it plays
 * its own music, where its music comes from while it is a guest, else its hills and Play. The name, with the
 * symbol of the place beside it, is the heading (`level`) and stays the same element in every state.
 */
export function PlaceHero({ place, art, lastPlayed, onPlay, onEdit, editRef, level = 1, children }: PlaceHeroProps) {
  const Name = `h${level}` as const;
  const intl = useIntl();
  const headingId = useId();
  const nameRef = useRef<HTMLHeadingElement>(null);
  const onLost = useFocusStays(nameRef as RefObject<HTMLElement | null>);
  const state = usePlaceState(place);
  // What it wears: its own music, or that of the one playback all its speakers take part in.
  const music = state.kind === 'own' ? state.session : state.kind === 'guest' ? state.worn : undefined;
  const { light, low } = usePlacePlayback(place.id, music ? { state: 'playing', sessionId: music.id } : null);
  const { kind, name, description, members, rights } = place;
  const symbol = <EntityIcon kind={kind} entity={place} />;
  const again = state.kind === 'quiet' && rights.use ? (lastPlayed ?? null) : null;
  const offline = members.filter(({ online }) => !online).length;
  const moving = music !== undefined && sessionWave(music) === 'moving';
  const picture = art ?? <SessionCover session={music} placeId={place.id} moving={moving} className={styles.cover} full />;
  const words = music ? playbackWords(intl, music) : null;
  return (
    <Pane
      as="section"
      light={light}
      low={low}
      dimmed={state.kind === 'offline'}
      className={styles.hero}
      aria-labelledby={headingId}
      data-place-hero={state.kind}
      data-own-art={art ? '' : undefined}
    >
      <Passing key={`art-${music?.id ?? ''}`} onLost={onLost}>
        {music ? (
          <Link
            href={`/playback/${music.id}`}
            className={styles.art}
            aria-label={intl.formatMessage({ id: 'playback.control.openOn' }, { name })}
          >
            {picture}
          </Link>
        ) : (
          <div className={styles.art} aria-hidden="true">{picture}</div>
        )}
      </Passing>
      <div className={styles.words}>
        <Name ref={nameRef} id={headingId} tabIndex={-1} className={styles.name}>
          {/* A place with art of its own has no second drawing here. */}
          {art ? null : <span className={styles.symbol} aria-hidden="true">{symbol}</span>}
          <span>{name}</span>
        </Name>
        {music && words ? (
          <Passing key={music.id} onLost={onLost}>
            <p className={styles.song}>
              <Link href={`/playback/${music.id}`} className={styles.title}>{words.title}</Link>
              <PlaybackLevelMark session={music} besideHills={!art} />
            </p>
            {words.line ? <p className={styles.line}>{words.line}</p> : null}
            {words.showsState ? null : <span className={vhStyles.visuallyHidden}>{words.state}</span>}
            <SpotifyMark session={music} full />
          </Passing>
        ) : state.kind === 'quiet' ? (
          again ? <LastPlayed entry={again} className={styles.last} /> : <p className={styles.line}>{intl.formatMessage({ id: 'rooms.detail.quiet' })}</p>
        ) : (
          <PlaceNote place={place} state={state} className={styles.note} />
        )}
        {offline > 0 && state.kind !== 'offline' && kind !== 'speaker' ? (
          <p className={styles.small}>{intl.formatMessage({ id: 'home.card.offline' }, { offline, total: members.length })}</p>
        ) : null}
      </div>
      {onEdit ? (
        <IconButton
          ref={editRef}
          variant="onPane"
          className={styles.edit}
          aria-label={intl.formatMessage({ id: 'rooms.edit.title' })}
          onPress={onEdit}
        >
          <PencilIcon />
        </IconButton>
      ) : null}
      {description ? <PlaceDescription key={description} text={description} /> : null}
      <Passing key={`play-${state.kind === 'own' ? state.session.id : state.kind}`} onLost={onLost}>
        {state.kind === 'own' ? (
          <OwnControls place={place} session={state.session} />
        ) : state.kind === 'guest' ? (
          <div className={styles.guests}>
            <GuestParts place={place} state={state} className={styles.from} onLost={onLost} />
            {!state.worn && rights.use ? <PlayHereButton place={place} again={null} onPlay={onPlay} className={styles.start} /> : null}
          </div>
        ) : state.kind === 'quiet' && rights.use ? (
          <div className={styles.play}>
            <PlayHereButton place={place} again={again} onPlay={onPlay} isMain className={styles.start} />
          </div>
        ) : null}
      </Passing>
      {children}
    </Pane>
  );
}
