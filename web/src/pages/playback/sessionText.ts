import type { IntlShape } from 'react-intl';
import { shownTitle, type PlaybackSession } from '../../api';

/** The text of a rich-text tag, without its markup: the title and the `h1` read the same words. */
const plainText = (chunks: readonly string[]): string => chunks.join('');

export type Origin = PlaybackSession['origin'];
type Member = PlaybackSession['members'][number];

/**
 * PB-2: the one state label of a session (bar, cards, view header). "Playing" means an active
 * reservation and a connected source as reported, never audible sound (FR-PLAY-007).
 */
export function sessionStateLabel(
  intl: IntlShape,
  session: Pick<PlaybackSession, 'lifecycle' | 'sourceStatus'>,
): string {
  const text = (
    key: 'starting' | 'stopping' | 'ending' | 'waiting' | 'playing' | 'paused' | 'reconnectWait' | 'sourceError' | 'unknown',
  ) => intl.formatMessage({ id: `playback.state.${key}` });
  switch (session.lifecycle) {
    case 'starting':
      return text('starting');
    case 'stopping':
      return text('stopping');
    case 'ending':
      return text('ending');
    default:
      switch (session.sourceStatus) {
        case 'waiting':
          return text('waiting');
        case 'connected':
          return text('playing');
        case 'paused':
          return text('paused');
        case 'reconnect_wait':
          return text('reconnectWait');
        case 'source_error':
          return text('sourceError');
        default:
          return text('unknown');
      }
  }
}

/** The view's `h1` (PB-8): "Playback on Patio", or "Playback" until the origin name is known. */
export function sessionHeading(intl: IntlShape, originName: string | null): string {
  return originName
    ? intl.formatMessage({ id: 'playback.session.headingOn' }, { name: originName, label: plainText, who: plainText })
    : intl.formatMessage({ id: 'playback.session.heading' });
}

/** "14:05" in the browser's time zone. */
export function formatTimeOfDay(intl: IntlShape, iso: string): string {
  const date = new Date(iso);
  return Number.isNaN(date.getTime())
    ? ''
    : intl.formatTime(date, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
}

/** PB-8: "anna, since 14:05", or "Since 14:05" without a known starter. */
export function startedLine(intl: IntlShape, session: Pick<PlaybackSession, 'startedBy' | 'startedAt'>): string {
  const at = formatTimeOfDay(intl, session.startedAt);
  return session.startedBy
    ? intl.formatMessage({ id: 'playback.session.startedBy' }, { name: session.startedBy.username, time: at })
    : intl.formatMessage({ id: 'playback.session.startedAt' }, { time: at });
}

/** The source kind as a word ("Bluetooth"); the display name is the header's "Source: ..." line. */
export function sourceKindLabel(intl: IntlShape, kind: string): string {
  switch (kind) {
    case 'bluetooth':
      return intl.formatMessage({ id: 'playback.source.bluetooth' });
    case 'file':
      return intl.formatMessage({ id: 'playback.source.file' });
    case 'spotify':
      return intl.formatMessage({ id: 'playback.source.spotify' });
    default:
      return kind;
  }
}

/** The song of a session. At least one of the two is there. */
export interface SessionTrack {
  readonly title: string | null;
  readonly artist: string | null;
}

/**
 * The song a session plays: of a file the title tag (else the file name) and the artist tag (D-228), of a
 * Bluetooth phone what the phone names (D-237), of Spotify what it names (D-279). Null when there is none.
 */
export function sessionTrack(
  session: Pick<PlaybackSession, 'file' | 'bluetoothTrack' | 'spotifyTrack'>,
): SessionTrack | null {
  const { file, bluetoothTrack, spotifyTrack } = session;
  if (file) {
    return { title: shownTitle(file.currentTitle, file.currentFileName), artist: file.currentArtist || null };
  }
  const song = bluetoothTrack ?? spotifyTrack;
  const title = song?.title || null;
  const artist = song?.artist || null;
  return title || artist ? { title, artist } : null;
}

/** The song on one line: "Title · Artist", or the one of the two there is. */
export function trackLine(track: SessionTrack): string {
  return [track.title, track.artist].filter(Boolean).join(' · ');
}

/**
 * PB-10: "3 speakers: 2 playing, 1 offline.", "2 speakers: 1 playing, 1 in another state.", from
 * the statuses as returned. When every other member is starting, stopping or not confirmed, those
 * are named ("2 speakers: 2 starting."). While a file session is paused (`paused`, queue QU-3) a
 * playing member counts as paused: "3 speakers: 2 paused, 1 offline.".
 */
export function memberCountLine(
  intl: IntlShape,
  members: readonly Pick<Member, 'status'>[],
  /** What a `playing` member is called: "paused" (QU-3) or "ready" while the source is not connected. */
  playingAs: 'playing' | 'paused' | 'ready' = 'playing',
): string {
  const count = (status: string) => members.filter((member) => member.status === status).length;
  const part = (key: 'playing' | 'paused' | 'ready' | 'offline' | 'starting' | 'stopping' | 'unconfirmed' | 'other', n: number) =>
    intl.formatMessage({ id: `playback.memberCount.${key}` }, { count: n });
  const playing = count('playing');
  const offline = count('offline');
  const others = members.filter((member) => member.status !== 'playing' && member.status !== 'offline');
  const parts: string[] = [];
  if (playing > 0) {
    parts.push(part(playingAs, playing));
  }
  if (offline > 0) {
    parts.push(part('offline', offline));
  }
  if (others.length > 0) {
    const named = ['starting', 'stopping', 'stop_unconfirmed'];
    if (others.every((member) => named.includes(member.status))) {
      const starting = count('starting');
      const stopping = count('stopping');
      const unconfirmed = count('stop_unconfirmed');
      if (starting > 0) {
        parts.push(part('starting', starting));
      }
      if (stopping > 0) {
        parts.push(part('stopping', stopping));
      }
      if (unconfirmed > 0) {
        parts.push(part('unconfirmed', unconfirmed));
      }
    } else {
      parts.push(part('other', others.length));
    }
  }
  const head = intl.formatMessage({ id: 'playback.memberCount.head' }, { count: members.length });
  return parts.length > 0
    ? intl.formatMessage({ id: 'playback.memberCount.line' }, { head, parts: parts.join(', ') })
    : intl.formatMessage({ id: 'playback.memberCount.headOnly' }, { head });
}

/**
 * PB-12 (start-playback SP-13): "Not playing: Porch was offline when playback started. It won't
 * join later." Names come from the names the screen holds; an unknown ID counts as "1 other speaker".
 */
export function skippedLines(
  intl: IntlShape,
  skippedIds: readonly string[],
  names: ReadonlyMap<string, string>,
): string[] {
  const known = skippedIds.flatMap((id) => {
    const name = names.get(id);
    return name ? [name] : [];
  });
  const unknown = skippedIds.length - known.length;
  const lines: string[] = [];
  if (known.length > 0) {
    lines.push(
      intl.formatMessage(
        { id: 'playback.skipped.known' },
        { count: known.length, names: intl.formatList(known, { type: 'conjunction' }) },
      ),
    );
  }
  if (unknown > 0) {
    lines.push(intl.formatMessage({ id: 'playback.skipped.unknown' }, { count: unknown }));
  }
  return lines;
}

/** "1:45" for a remaining time in milliseconds (rounded up to whole seconds). */
export function formatRemaining(intl: IntlShape, ms: number): string {
  const total = Math.max(0, Math.ceil(ms / 1000));
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${intl.formatNumber(minutes)}:${intl.formatNumber(seconds, { minimumIntegerDigits: 2 })}`;
}

const TEN_MINUTES = 10 * 60 * 1000;

/**
 * SP-16: "Time left to connect: 1:45 (until 14:32).", "Time is up. Waiting for the server to end
 * the playback." at zero, or null when there is no deadline or the clocks disagree (negative at
 * the first read, or more than 10 minutes): the panel then says "Waiting for a phone." without a time.
 */
export function countdownText(
  intl: IntlShape,
  deadline: string | null | undefined,
  now: number,
  firstReadAt: number,
): string | null {
  if (!deadline) {
    return null;
  }
  const end = new Date(deadline).getTime();
  if (Number.isNaN(end) || end - firstReadAt < 0 || end - firstReadAt > TEN_MINUTES) {
    return null;
  }
  const left = end - now;
  if (left <= 0) {
    return intl.formatMessage({ id: 'playback.pairing.timeUp' });
  }
  return intl.formatMessage(
    { id: 'playback.pairing.timeLeft' },
    { remaining: formatRemaining(intl, left), until: formatTimeOfDay(intl, deadline) },
  );
}

/**
 * SP-21: "Phone disconnected. It can reconnect for 0:48." (the time only when the deadline is present);
 * for songs (QU-13) that the music is not reachable and how long the playback still waits.
 */
export function reconnectText(
  intl: IntlShape,
  { source, sourceDeadlineAt }: Pick<PlaybackSession, 'source' | 'sourceDeadlineAt'>,
  now: number,
): string {
  const ofFiles = source.kind === 'file';
  const end = sourceDeadlineAt ? new Date(sourceDeadlineAt).getTime() : Number.NaN;
  if (Number.isNaN(end) || end - now > TEN_MINUTES) {
    return intl.formatMessage({ id: ofFiles ? 'playback.file.unreachable' : 'playback.pairing.disconnected' });
  }
  return intl.formatMessage(
    { id: ofFiles ? 'playback.file.unreachableFor' : 'playback.pairing.disconnectedFor' },
    { remaining: formatRemaining(intl, end - now) },
  );
}

/** Why the open view shows the ended state (PB-16, PB-17, start-playback E18). */
export type EndedReason =
  | 'deadline'
  | 'stopped'
  | 'ended'
  | 'gone'
  | 'finished'
  | 'file_error'
  | 'source_error'
  | 'source_lost'
  | 'files_lost'
  | 'pause_expired';

/**
 * PB-16 (D-207, D-224): the ended reason for the server's `endReason`, read while the session was
 * stopping or ending. `wait_expired` is the initial source wait, worded as E18; `source_lost` is the
 * phone, or for songs their library. `wait_expired` of a Spotify session is the 10 minutes it stayed
 * paused (D-279).
 */
export function endedReasonOf(
  endReason: NonNullable<PlaybackSession['endReason']>,
  source: PlaybackSession['source'],
): EndedReason {
  switch (endReason) {
    case 'stopped':
      return 'stopped';
    case 'queue_finished':
      return 'finished';
    case 'source_error':
      return 'source_error';
    case 'source_lost':
      return source.kind === 'file' ? 'files_lost' : 'source_lost';
    case 'wait_expired':
      return source.kind === 'spotify' ? 'pause_expired' : 'deadline';
  }
}

/**
 * PB-16: the ended text follows only what the last read proved. `last` is the last read before
 * the end (not the `ending` read itself); `how` is a `404` re-read or a read with `lifecycle` `ending`.
 * A file session whose last read showed `source_error` ended because a file could not be read
 * (queue QU-6, QU-13).
 */
export function inferEndedReason(
  last:
    | (Pick<PlaybackSession, 'lifecycle' | 'sourceStatus' | 'sourceDeadlineAt' | 'file'> &
        Partial<Pick<PlaybackSession, 'source'>>)
    | null,
  how: 'not_found' | 'ending',
  now: number,
): EndedReason {
  if (last?.sourceStatus === 'waiting' && last.sourceDeadlineAt) {
    const deadline = new Date(last.sourceDeadlineAt).getTime();
    if (!Number.isNaN(deadline) && now >= deadline) {
      return 'deadline';
    }
  }
  if (last?.lifecycle === 'stopping') {
    return 'stopped';
  }
  if (last?.sourceStatus === 'paused' && last.source?.kind === 'spotify' && last.sourceDeadlineAt) {
    if (now >= new Date(last.sourceDeadlineAt).getTime()) {
      return 'pause_expired';
    }
  }
  if (last?.sourceStatus === 'source_error' && last.file) {
    return 'file_error';
  }
  return how === 'not_found' ? 'gone' : 'ended';
}

/** How far before its known end the last file may be and the end still counts as its own (ms). */
const OWN_END_MARGIN_MS = 2_000;

/**
 * Queue QU-6, PB-16: whether the playback ended by itself because its last file was over. `last` is
 * the last `active` read and the time this tab got it: a connected file session with repeat off, on
 * its last file, whose known duration is over at `now` (within the margin).
 */
export function endedByItself(
  last: { readonly session: Pick<PlaybackSession, 'lifecycle' | 'sourceStatus' | 'source' | 'file'>; readonly at: number } | null,
  now: number,
): boolean {
  if (!last) {
    return false;
  }
  const { lifecycle, sourceStatus, source, file } = last.session;
  if (lifecycle !== 'active' || sourceStatus !== 'connected' || source.kind !== 'file' || !file) {
    return false;
  }
  const { mediaPositionMs, mediaDurationMs } = file;
  if (
    file.repeatMode !== 'off' ||
    file.currentPosition !== file.itemCount - 1 ||
    mediaPositionMs === null ||
    mediaPositionMs === undefined ||
    mediaDurationMs === null ||
    mediaDurationMs === undefined
  ) {
    return false;
  }
  return mediaPositionMs + Math.max(0, now - last.at) >= mediaDurationMs - OWN_END_MARGIN_MS;
}

/**
 * The ended banner text (PB-16, E3, E18, ST-7). `finished`: this tab's Next at the last song (queue
 * QU-5), or the last file was over (`endedByItself`, queue QU-6).
 */
export function endedText(intl: IntlShape, reason: EndedReason): string {
  switch (reason) {
    case 'deadline':
      return intl.formatMessage({ id: 'playback.ended.deadline' });
    case 'stopped':
      return intl.formatMessage({ id: 'playback.ended.stopped' });
    case 'ended':
      return intl.formatMessage({ id: 'playback.ended.ended' });
    case 'gone':
      return intl.formatMessage({ id: 'playback.ended.gone' });
    case 'finished':
      return intl.formatMessage({ id: 'playback.ended.finished' });
    case 'file_error':
      return intl.formatMessage({ id: 'playback.ended.fileError' });
    case 'source_error':
      return intl.formatMessage({ id: 'playback.ended.sourceError' });
    case 'source_lost':
      return intl.formatMessage({ id: 'playback.ended.sourceLost' });
    case 'pause_expired':
      return intl.formatMessage({ id: 'playback.ended.pauseExpired' });
    case 'files_lost':
      return intl.formatMessage({ id: 'playback.ended.filesLost' });
  }
}

/** The play sheet route of an origin (start-playback SP-5), the target of Play again. */
export function playSheetPath(origin: Origin): string {
  switch (origin.kind) {
    case 'speaker':
      return `/speakers/${origin.id}/play`;
    case 'room':
      return `/rooms/${origin.id}/play`;
    case 'speakerGroup':
      return `/speaker-groups/${origin.id}/play`;
  }
}
