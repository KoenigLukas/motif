import {
  type ApiResult,
  callApi,
  type MotifApiClient,
  type PlaybackSession,
  type PlaybackSummary,
  type Speaker,
  type SpeakerRef,
  type SymbolBearer,
  type TargetKind,
} from '../../../api';

/** A room, a speaker group or a speaker without a room this user may play in. */
export interface Place {
  readonly kind: TargetKind;
  readonly id: string;
  readonly name: string;
  /** The room or group with its symbol, as `EntityIcon` takes it. */
  readonly entity: SymbolBearer | undefined;
  readonly playback: PlaybackSummary;
  /** The speakers that would play; of a single speaker, itself. */
  readonly speakers: readonly SpeakerRef[];
  /** One of its speakers is held by a playback this user is not shown. */
  readonly isBusy: boolean;
}

export interface PlacesRead {
  /** Rooms, then speaker groups, then speakers without a room; only those with Use. */
  readonly places: readonly Place[];
  /** The room of each speaker this user is shown, to name where a playback ends. */
  readonly roomNames: ReadonlyMap<string, string>;
}

/** The places, and every speaker this user may use, with those listed inside a room. */
export interface PlacesAndSpeakersRead extends PlacesRead {
  readonly speakers: readonly Speaker[];
}

/** Reads the three lists together (listRooms, listSpeakerGroups, listSpeakers). */
export async function readPlaces(api: MotifApiClient, signal?: AbortSignal): Promise<ApiResult<PlacesAndSpeakersRead>> {
  const [rooms, groups, speakers] = await Promise.all([
    callApi(() => api.client.GET('/rooms', { signal })),
    callApi(() => api.client.GET('/speaker-groups', { signal })),
    callApi(() => api.client.GET('/speakers', { signal })),
  ]);
  if (!rooms.ok) return rooms;
  if (!groups.ok) return groups;
  if (!speakers.ok) return speakers;

  const busy = new Set(speakers.data.items.filter(({ playback }) => playback.state === 'busy').map(({ id }) => id));
  const roomNames = roomNamesOf(speakers.data.items);
  const many = (kind: 'room' | 'speakerGroup') => (item: (typeof rooms.data.items)[number] | (typeof groups.data.items)[number]): Place => ({
    kind,
    id: item.id,
    name: item.name,
    entity: item,
    playback: item.playback,
    speakers: item.members,
    isBusy: item.playback.state === 'busy' || item.members.some(({ id }) => busy.has(id)),
  });
  const places = [
    ...rooms.data.items.filter(({ rights }) => rights.use).map(many('room')),
    ...groups.data.items.filter(({ rights }) => rights.use).map(many('speakerGroup')),
    ...speakers.data.items
      // A room this user cannot see is not listed above: its speaker stands here by itself.
      .filter(({ rights, roomAssignment }) => rights.use && roomAssignment.state !== 'assigned')
      .map(
        (speaker): Place => ({
          kind: 'speaker',
          id: speaker.id,
          name: speaker.name,
          entity: undefined,
          playback: speaker.playback,
          speakers: [{ id: speaker.id, name: speaker.name, online: speaker.online }],
          isBusy: speaker.playback.state === 'busy',
        }),
      ),
  ];
  const usable = speakers.data.items.filter(({ rights }) => rights.use);
  return { ok: true, data: { places, roomNames, speakers: usable }, status: 200 };
}

export function isSamePlace(a: Pick<Place, 'kind' | 'id'>, b: Pick<Place, 'kind' | 'id'>): boolean {
  return a.kind === b.kind && a.id === b.id;
}

/**
 * Whether a playback is the music of a place: it was started there, or it holds every speaker of the place
 * that is on. One speaker of a room or group that plays elsewhere is not the place playing.
 */
export function playsIn(session: Pick<PlaybackSession, 'origin' | 'members'>, place: Pick<Place, 'kind' | 'id' | 'speakers'>): boolean {
  if (isSamePlace(session.origin, place)) return true;
  const on = place.speakers.filter(({ online }) => online);
  return on.length > 0 && on.every(({ id }) => session.members.some(({ speaker }) => speaker.id === id));
}

/** The room of every speaker that stands in one, as `placeNames` takes it. */
export function roomNamesOf(speakers: readonly Speaker[]): ReadonlyMap<string, string> {
  return new Map(
    speakers.flatMap(({ id, roomAssignment }) =>
      roomAssignment.state === 'assigned' ? [[id, roomAssignment.room.name] as const] : [],
    ),
  );
}

/** The rooms (else the speakers themselves) the given members of a playback stand in, each once. */
export function placeNames(
  members: PlaybackSession['members'],
  roomNames: ReadonlyMap<string, string>,
): readonly string[] {
  return [...new Set(members.map(({ speaker }) => roomNames.get(speaker.id) ?? speaker.name))];
}
