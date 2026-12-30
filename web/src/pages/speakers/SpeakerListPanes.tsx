import { Fragment, useEffect, useId, useRef, type ReactNode } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import type { PlaybackSession, Room, Speaker } from '../../api';
import {
  EntityIcon,
  FigureBars,
  IconButton,
  Link,
  PlaceHills,
  SectionPane,
  SettingRow,
  SettingRows,
  SpeakerCabinet,
  SpotifyMark,
} from '../../components';
import { ChevronRightIcon, PlayIcon } from '../../icons';
import { useSession } from '../../session/SessionContext';
import { hueProps, usePlaceFigure, usePlaceHue } from '../../theme';
import { sessionWave } from '../playback/playbackPresentation';
import type { PlayTarget } from '../playback/playText';
import { PlaybackLevelMark, playbackWords } from '../playback/player/PlaybackBarSong';
import { SessionCover } from '../shared/SessionCover';
import { usePlacePlayback } from '../shared/usePlacePlayback';
import { useSpeakerHue } from './useSpeakerHue';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './SpeakersPages.module.css';

/** The list stands beside the page of the chosen speaker (SK-32). */
export interface SpeakerBeside {
  /** The chosen one; undefined until one is. */
  readonly speakerId: string | undefined;
  readonly onChoose?: (speaker: Speaker) => void;
  /** The list opened this one itself, on arrival: it stays where the user has scrolled it meanwhile. */
  readonly openedOnArrival?: string | undefined;
}

/** The speakers of one visible room, or of none. */
export interface SpeakerGroupOfRoom {
  readonly key: string;
  readonly room: { readonly id: string; readonly name: string } | null;
  /** All of them, whatever the search shows: the light of the room is judged on them. */
  readonly speakers: readonly Speaker[];
}

const isPaused = (session: PlaybackSession) => sessionWave(session) === 'still';

/**
 * The playback the room itself plays: its own, or one of a group that all its reachable speakers are part of.
 * A speaker's own playback never counts, so it does not light the room.
 */
function roomSession(
  sessions: readonly PlaybackSession[],
  roomId: string,
  speakers: readonly Speaker[],
): PlaybackSession | undefined {
  const own = sessions.find(({ origin }) => origin.kind === 'room' && origin.id === roomId);
  if (own) return own;
  const online = speakers.filter((speaker) => speaker.online);
  const sessionId = online[0]?.playback.sessionId;
  if (!sessionId || !online.every(({ playback }) => playback.sessionId === sessionId)) return undefined;
  const shared = sessions.find(({ id }) => id === sessionId);
  return shared && shared.origin.kind !== 'speaker' ? shared : undefined;
}

function offlineText(intl: IntlShape, speaker: Speaker): string {
  if (speaker.lastHeartbeatAt === undefined) {
    return intl.formatMessage({ id: 'speakers.list.offline' }); // Not an administrator: the server omits the field.
  }
  if (speaker.lastHeartbeatAt === null) {
    return intl.formatMessage({ id: 'speakers.list.offlineNever' });
  }
  const time = intl.formatTime(new Date(speaker.lastHeartbeatAt), {
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  });
  return intl.formatMessage({ id: 'speakers.list.offlineSince' }, { time });
}

/** The title and artist, or what the playback says instead of them, in full. */
function songText(intl: IntlShape, session: PlaybackSession): string {
  const { title, line } = playbackWords(intl, session);
  return line ? `${title} · ${line}` : title;
}

function SpeakerRow({
  speaker,
  paneSession,
  onPlay,
  beside,
}: {
  readonly speaker: Speaker;
  /** The playback the pane around the row is lit by. */
  readonly paneSession: PlaybackSession | undefined;
  readonly onPlay: (target: PlayTarget) => void;
  readonly beside: SpeakerBeside | undefined;
}) {
  const intl = useIntl();
  const { sessions } = useSession();
  const hue = useSpeakerHue(speaker);
  // The bars of what it plays with the pane are those of the place that playback was started on.
  const figure = usePlaceFigure(paneSession?.origin.id ?? speaker.id);
  const isChosen = beside?.speakerId === speaker.id;
  const linkRef = useRef<HTMLAnchorElement>(null);
  const scrollsToIt = isChosen && beside.openedOnArrival !== speaker.id;
  // A speaker opened from elsewhere may stand far down in the list.
  useEffect(() => {
    if (scrollsToIt) linkRef.current?.closest('li')?.scrollIntoView?.({ block: 'nearest' });
  }, [scrollsToIt]);
  const { state, sessionId } = speaker.playback;
  const session = sessionId ? sessions.find(({ id }) => id === sessionId) : undefined;
  // A playback of its own: not the one the pane already tells about.
  const other = session && session.id !== paneSession?.id ? session : undefined;
  const sounds = state === 'playing' || state === 'starting';

  const notes: string[] = [];
  if (!speaker.online) notes.push(offlineText(intl, speaker));
  if (speaker.identityConflict) notes.push(intl.formatMessage({ id: 'speakers.list.identityConflict' }));
  if (state === 'starting') notes.push(intl.formatMessage({ id: 'speakers.list.starting' }));
  if (state === 'busy') notes.push(intl.formatMessage({ id: 'speakers.list.inUse' }));
  const song = other ? songText(intl, other) : null;

  let action: ReactNode = null;
  if (other) {
    action = (
      <>
        {sounds ? <span className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: isPaused(other) ? 'speakers.list.paused' : 'speakers.list.playing' })}</span> : null}
        <Link
          href={`/playback/${other.id}`}
          className={styles.coverLink}
          aria-label={intl.formatMessage({ id: 'playback.control.openOn' }, { name: speaker.name })}
        >
          <SessionCover session={other} moving={sessionWave(other) === 'moving'} className={styles.cover} />
        </Link>
      </>
    );
  } else if (state === 'playing') {
    action = (
      <span className={styles.sounding}>
        {figure && paneSession !== undefined && sessionWave(paneSession) === 'moving' ? <FigureBars figure={figure} /> : null}
        <span className={vhStyles.visuallyHidden}>
          {intl.formatMessage({ id: paneSession && isPaused(paneSession) ? 'speakers.list.paused' : 'speakers.list.playing' })}
        </span>
      </span>
    );
  } else if (state === 'idle' && speaker.online && speaker.rights.use) {
    action = (
      <IconButton
        variant="secondary"
        className={styles.play}
        aria-label={intl.formatMessage({ id: 'playback.control.playOn' }, { name: speaker.name })}
        tooltip={intl.formatMessage({ id: 'common.action.play' })}
        onPress={() => onPlay({ kind: 'speaker', id: speaker.id, name: speaker.name })}
      >
        <PlayIcon size="sm" />
      </IconButton>
    );
  }

  return (
    <SettingRow
      className={styles.row}
      tone={speaker.identityConflict ? 'bad' : undefined}
      lead={
        <span className={styles.cabinet} data-off={!speaker.online || undefined}>
          <SpeakerCabinet size="lg" hue={hue} />
        </span>
      }
      title={
        // The name is the link of the whole row.
        <Link
          ref={linkRef}
          variant="inline"
          href={`/speakers/${speaker.id}`}
          className={styles.rowLink}
          {...(beside
            ? {
                // In place, as a switch on Playing: Back leaves Speakers in one step.
                routerOptions: { replace: true },
                onPress: () => beside.onChoose?.(speaker),
                'aria-current': isChosen ? ('page' as const) : undefined,
              }
            : {})}
        >
          {speaker.name}
        </Link>
      }
      note={
        notes.length > 0 || song ? (
          <>
            {notes.map((note, index) => (
              <Fragment key={index}>
                {index > 0 ? ' · ' : null}
                <span>{note}</span>
              </Fragment>
            ))}
            {notes.length > 0 && song ? ' · ' : null}
            {/* A fault colours its own words, not the song. */}
            {song ? <span className={styles.rowSong}>{song}</span> : null}
          </>
        ) : undefined
      }
      end={
        <>
          {speaker.online ? (
            <span className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: 'speakers.list.online' })}</span>
          ) : null}
          {other ? <SpotifyMark session={other} className={styles.spotify} /> : null}
          {action}
        </>
      }
    />
  );
}

/** A room as a pane of glass, lit while the room plays; its head opens the room. */
export function RoomPane({
  group,
  shown,
  symbol,
  title,
  onPlay,
  beside,
}: {
  readonly group: SpeakerGroupOfRoom;
  /** The speakers the search and filter leave. */
  readonly shown: readonly Speaker[];
  /** The chosen symbol of the room, when the room list is read. */
  readonly symbol?: Room['symbol'] | undefined;
  readonly title: string;
  readonly onPlay: (target: PlayTarget) => void;
  readonly beside?: SpeakerBeside | undefined;
}) {
  const intl = useIntl();
  const headingId = useId();
  const { sessions } = useSession();
  const { room } = group;
  const session = room ? roomSession(sessions, room.id, group.speakers) : undefined;
  const { light, low } = usePlacePlayback(group.key, session ? { state: 'playing', sessionId: session.id } : null);
  const hue = usePlaceHue(room?.id);
  const figure = usePlaceFigure(room?.id);
  const words = session ? playbackWords(intl, session) : null;
  return (
    <SectionPane
      className={styles.room}
      title={title}
      headingId={headingId}
      {...(room
        ? {
            to: `/rooms/${room.id}`,
            // The hills say which room, at rest: the picture and the mark beside them show what plays.
            lead: (
              <>
                <span {...hueProps(hue)} className={styles.roomTile}>
                  {figure ? <PlaceHills figure={figure} /> : null}
                </span>
                <EntityIcon kind="room" entity={{ name: room.name, symbol: symbol ?? null }} />
              </>
            ),
          }
        : {})}
      mark={session ? <PlaybackLevelMark session={session} /> : null}
      lit={light}
      low={low}
    >
      {session && words ? (
        // Spotify's mark stands beside its song, as a link of its own.
        <div className={styles.songRow}>
          <Link href={`/playback/${session.id}`} className={styles.song}>
            <SessionCover session={session} moving={sessionWave(session) === 'moving'} className={styles.cover} />
            <span className={styles.songWords}>
              <span className={styles.songTitle}>{words.title}</span>
              {words.line ? <span className={styles.songLine}>{words.line}</span> : null}
              {words.showsState ? null : <span className={vhStyles.visuallyHidden}>{words.state}</span>}
            </span>
            <span className={vhStyles.visuallyHidden}>
              {intl.formatMessage({ id: 'playback.control.openOn' }, { name: title })}
            </span>
            <ChevronRightIcon size="sm" className={styles.songArrow} />
          </Link>
          <SpotifyMark session={session} />
        </div>
      ) : null}
      <SettingRows labelledBy={headingId}>
        {shown.map((speaker) => (
          <SpeakerRow key={speaker.id} speaker={speaker} paneSession={session} onPlay={onPlay} beside={beside} />
        ))}
      </SettingRows>
    </SectionPane>
  );
}
