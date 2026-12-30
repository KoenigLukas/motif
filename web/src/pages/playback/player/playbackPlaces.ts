import type { PlaybackSession, SessionMember, SpeakerRef, SymbolBearer, TargetKind } from '../../../api';
import { placeNames, type PlacesAndSpeakersRead } from '../../libraries/play';

/** `rooms` holds each room and the speakers it opens to. `also`: members the user's lists do not contain. */
export type PlaceSection = 'rooms' | 'groups' | 'speakers' | 'also';

/** What the playback has to do with a place (FEAT-159, the state table). */
export type RowState =
  | { readonly kind: 'in' | 'out' | 'inUse' }
  /** `present` of the `total` speakers that are in or could join. */
  | { readonly kind: 'partly'; readonly present: number; readonly total: number }
  /** `member` is the one whose status the row shows. */
  | { readonly kind: 'joining' | 'failed'; readonly member: SessionMember }
  /** The other playbacks that hold speakers of the place. */
  | { readonly kind: 'elsewhere'; readonly playbacks: readonly PlaybackSession[] }
  | { readonly kind: 'unavailable'; readonly reason: 'offline' | 'noOnlineSpeaker' | 'emptyGroup' };

export interface PlaceRow {
  /** `kind:id`, unique among the rows. */
  readonly key: string;
  readonly section: PlaceSection;
  readonly kind: TargetKind;
  readonly id: string;
  readonly name: string;
  /** The room or group with its symbol, as `EntityIcon` takes it. */
  readonly entity: SymbolBearer | undefined;
  /** The key of the room that opens to this speaker; null: the row always shows. */
  readonly room: string | null;
  /** A room with several speakers, whose rows follow it once it is open. */
  readonly opens: boolean;
  readonly speakers: readonly SpeakerRef[];
  /** The speaker the row stands for: itself, or the only speaker of a room. */
  readonly speakerId: string | null;
  /** That speaker in this playback: what the level and the badge show. */
  readonly member: SessionMember | null;
  readonly state: RowState;
  /** What the button of the row does; null: the row has none. */
  readonly action: 'add' | 'remove' | null;
  /** Why the check of a `remove` row does nothing. */
  readonly blocked: 'phoneSpeaker' | 'lastPlace' | null;
}

/** What a takeover does to another playback. */
export type TakenPlayback =
  | { readonly session: PlaybackSession; readonly outcome: 'ends' }
  | { readonly session: PlaybackSession; readonly outcome: 'playsOn'; readonly places: readonly string[] };

interface PlaceEntry {
  readonly section: PlaceSection;
  readonly kind: TargetKind;
  readonly id: string;
  readonly name: string;
  readonly entity: SymbolBearer | undefined;
  readonly room: string | null;
  readonly opens: boolean;
  readonly speakerId: string | null;
  readonly speakers: readonly SpeakerRef[];
  /** Its speakers that such a playback holds. */
  readonly hiddenSpeakers: ReadonlySet<string>;
}

/** A place only changes while the playback is active and its source has not failed. */
export function takesPlaces(session: Pick<PlaybackSession, 'lifecycle' | 'sourceStatus'>): boolean {
  return session.lifecycle === 'active' && session.sourceStatus !== 'source_error';
}

/** The online speakers of a place that are not in the playback, so would join it. */
function joiningOf(speakers: readonly SpeakerRef[], session: PlaybackSession): readonly SpeakerRef[] {
  return speakers.filter(({ id, online }) => online && !session.members.some(({ speaker }) => speaker.id === id));
}

function stateOf(place: PlaceEntry, session: PlaybackSession, others: readonly PlaybackSession[]): RowState {
  const members = session.members.filter(({ speaker }) => place.speakers.some(({ id }) => id === speaker.id));
  const missing = joiningOf(place.speakers, session);
  if (members.length > 0 && missing.length === 0) {
    const failed = members.find(({ status }) => status === 'output_fault' || status === 'recovering');
    if (failed) return { kind: 'failed', member: failed };
    const joining = members.find(({ status }) => status === 'starting');
    return joining ? { kind: 'joining', member: joining } : { kind: 'in' };
  }
  // Only the speakers that would join count: an offline one is not asked for, whoever holds it.
  const isHidden = missing.some(({ id }) => place.hiddenSpeakers.has(id));
  if (members.length === 0 && missing.length === 0) {
    const reason =
      place.kind === 'speaker' ? 'offline' : place.kind === 'speakerGroup' && place.speakers.length === 0 ? 'emptyGroup' : 'noOnlineSpeaker';
    return { kind: 'unavailable', reason };
  }
  if (isHidden) return { kind: 'inUse' };
  if (members.length > 0) return { kind: 'partly', present: members.length, total: members.length + missing.length };
  const playbacks = others.filter((other) => other.members.some(({ speaker }) => missing.some(({ id }) => id === speaker.id)));
  return playbacks.length > 0 ? { kind: 'elsewhere', playbacks } : { kind: 'out' };
}

/** `member_required` of removePlaybackTarget, known before the request. */
function blockedOf(speakers: readonly SpeakerRef[], session: PlaybackSession): PlaceRow['blocked'] {
  const leaving = new Set(
    session.members.map(({ speaker }) => speaker.id).filter((memberId) => speakers.some(({ id }) => id === memberId)),
  );
  if (session.sourceSpeakerId !== undefined && leaving.has(session.sourceSpeakerId)) return 'phoneSpeaker';
  return session.members.some(({ speaker }) => speaker.online && !leaving.has(speaker.id)) ? null : 'lastPlace';
}

function toPlaceRow(place: PlaceEntry, session: PlaybackSession, others: readonly PlaybackSession[]): PlaceRow {
  const { section, kind, id, name, entity, room, opens, speakerId, speakers } = place;
  const state = stateOf(place, session, others);
  const action = !takesPlaces(session)
    ? null
    : state.kind === 'in' || state.kind === 'joining' || state.kind === 'failed'
      ? 'remove'
      : state.kind === 'partly' || state.kind === 'out' || state.kind === 'elsewhere'
        ? 'add'
        : null;
  return {
    key: `${kind}:${id}`,
    section,
    kind,
    id,
    name,
    entity,
    room,
    opens,
    speakers,
    speakerId,
    member: session.members.find(({ speaker }) => speaker.id === speakerId) ?? null,
    state,
    action,
    blocked: action === 'remove' ? blockedOf(speakers, session) : null,
  };
}

/**
 * The rows of a playback's places, in an order that no join or leave changes: rooms in server order, each
 * with its speakers, or in one row with its only speaker; speaker groups; speakers without a listed room; then the members none of these show.
 * No speaker has two rows. `sessions` are the playbacks this user is shown.
 */
export function playbackPlaces(
  session: PlaybackSession,
  read: PlacesAndSpeakersRead,
  sessions: readonly PlaybackSession[],
): readonly PlaceRow[] {
  const others = sessions.filter(({ id, lifecycle }) => id !== session.id && lifecycle !== 'ending');
  const usable = new Map(read.speakers.map((speaker) => [speaker.id, speaker]));
  const hidden = new Set(read.speakers.filter(({ playback }) => playback.state === 'busy').map(({ id }) => id));
  const shown = new Set<string>();

  const single = (section: PlaceSection, speaker: SpeakerRef, room: string | null = null): PlaceEntry => {
    shown.add(speaker.id);
    return {
      section,
      kind: 'speaker',
      id: speaker.id,
      name: speaker.name,
      entity: undefined,
      room,
      opens: false,
      speakerId: speaker.id,
      speakers: [speaker],
      hiddenSpeakers: hidden,
    };
  };
  const many = (section: PlaceSection, kind: TargetKind): PlaceEntry[] =>
    read.places
      .filter((place) => place.kind === kind)
      .map(({ id, name, entity, speakers }) => ({
        section,
        kind,
        id,
        name,
        entity,
        room: null,
        opens: false,
        speakerId: null,
        speakers,
        hiddenSpeakers: hidden,
      }));

  const rooms = many('rooms', 'room').flatMap((room): PlaceEntry[] => {
    const own = room.speakers.flatMap(({ id }) => usable.get(id) ?? []);
    if (room.speakers.length === 1 && own[0]) {
      shown.add(own[0].id);
      return [{ ...room, speakerId: own[0].id }];
    }
    return [{ ...room, opens: own.length > 0 }, ...own.map((speaker) => single('rooms', speaker, `room:${room.id}`))];
  });
  const groups = many('groups', 'speakerGroup');
  const loose = read.speakers.filter(({ id }) => !shown.has(id)).map((speaker) => single('speakers', speaker));
  const also = session.members.filter(({ speaker }) => !shown.has(speaker.id)).map(({ speaker }) => single('also', speaker));
  const rows = [...rooms, ...groups, ...loose, ...also].map((place) => toPlaceRow(place, session, others));
  // FR-AUDIO-004: a Spotify session stays where Spotify started it, so only the places it plays in are listed.
  return session.source.kind === 'spotify'
    ? rows
        .filter(({ member, state }) => member !== null || ['in', 'joining', 'failed', 'partly'].includes(state.kind))
        .map((row) => ({ ...row, action: null, blocked: null }))
    : rows;
}

/**
 * What adding a place takes from the playbacks named by the `speaker_busy` answer, from the list as it is
 * now: one that no longer holds a speaker of the place is left out.
 */
export function takenPlaybacks(
  speakers: readonly SpeakerRef[],
  session: PlaybackSession,
  sessions: readonly PlaybackSession[],
  sessionIds: readonly string[],
  roomNames: ReadonlyMap<string, string>,
): readonly TakenPlayback[] {
  const joining = new Set(joiningOf(speakers, session).map(({ id }) => id));
  return sessions
    .filter(({ id, lifecycle }) => sessionIds.includes(id) && lifecycle !== 'ending')
    .flatMap((other): TakenPlayback[] => {
      const remaining = other.members.filter(({ speaker }) => !joining.has(speaker.id));
      if (remaining.length === other.members.length) return [];
      const ends =
        (other.sourceSpeakerId !== undefined && joining.has(other.sourceSpeakerId)) ||
        !remaining.some(({ speaker }) => speaker.online);
      return [
        ends
          ? { session: other, outcome: 'ends' }
          : { session: other, outcome: 'playsOn', places: placeNames(remaining.filter(({ speaker }) => speaker.online), roomNames) },
      ];
    });
}
