import { useCallback, useEffect, useMemo, useRef } from 'react';
import { callApi, noClient, type ApiResult, type MotifApiClient, type Room, type Speaker, type SpeakerGroup, type TargetKind } from '../../api';
import type { NormalizedApiError } from '../../errors';
import { useLiveRead, type LiveRead } from '../../hooks/useLiveRead';
import { useResource, type RefreshResult, type Resource } from '../../hooks/useResource';
import { useSession } from '../../session/SessionContext';
import type { HomePlace } from '../shared/PlaceCard';

type Items<T> = ApiResult<{ readonly items: readonly T[] }>;

function useList<T>(name: 'rooms' | 'speakerGroups' | 'speakers', read: (api: MotifApiClient, signal: AbortSignal) => Promise<Items<T>>): Resource<readonly T[]> {
  const { api, held } = useSession();
  return useResource<readonly T[]>(async (signal) => {
    if (!api) return noClient();
    const result = await read(api, signal);
    return result.ok ? { ...result, data: result.data.items } : result;
  }, held.list(name));
}

/** Keeps a list of rooms or groups current; a speaker counts only while it is a member. */
function useLiveMembers<T extends { readonly members: readonly { readonly id: string }[] }>(
  resourceType: 'room' | 'speakerGroup',
  { state, refresh }: Resource<readonly T[]>,
): LiveRead {
  const held = useRef<readonly T[]>([]);
  useEffect(() => {
    if (state.status === 'ready') held.current = state.data;
  }, [state]);
  return useLiveRead({
    resourceTypes: [resourceType, 'speaker', 'playbackSession', 'rights'],
    match: (event) =>
      event.resourceType !== 'speaker' ||
      event.resourceId === undefined ||
      held.current.some(({ members }) => members.some(({ id }) => id === event.resourceId)),
    read: refresh,
  });
}

export interface HomePlaces {
  /** Rooms, speaker groups, then speakers without a room, of the lists that are read. */
  readonly places: readonly HomePlace[];
  /** The lists still on their way. */
  readonly loading: readonly TargetKind[];
  readonly failed: readonly { readonly kind: TargetKind; readonly error: NormalizedApiError; readonly retry: () => void }[];
  /** A silent re-read failed; the places shown may be old. */
  readonly stale: LiveRead | null;
  readonly retry: () => void;
  readonly refresh: (kind: TargetKind) => Promise<RefreshResult<readonly { readonly id: string }[]>>;
  /** The rooms as they were read, for the house. */
  readonly rooms: Resource<readonly Room[]>;
  /** Every speaker this user is shown, also those in a room. */
  readonly speakers: Resource<readonly Speaker[]>;
}

/** Everything on Home that can play. Each list is read alone, so one that fails hides no other. */
export function useHomePlaces(): HomePlaces {
  const rooms = useList<Room>('rooms', (api, signal) => callApi(() => api.client.GET('/rooms', { signal })));
  const groups = useList<SpeakerGroup>('speakerGroups', (api, signal) => callApi(() => api.client.GET('/speaker-groups', { signal })));
  const speakers = useList<Speaker>('speakers', (api, signal) => callApi(() => api.client.GET('/speakers', { signal })));
  const live = [
    useLiveMembers('room', rooms),
    useLiveMembers('speakerGroup', groups),
    useLiveRead({ resourceTypes: ['speaker', 'room', 'playbackSession', 'rights'], read: speakers.refresh }),
  ];

  const [roomState, groupState, speakerState] = [rooms.state, groups.state, speakers.state];
  const places = useMemo(
    (): readonly HomePlace[] => [
      ...(roomState.status === 'ready' ? roomState.data.map((room) => ({ ...room, kind: 'room' as const })) : []),
      ...(groupState.status === 'ready' ? groupState.data.map((group) => ({ ...group, kind: 'speakerGroup' as const })) : []),
      ...(speakerState.status === 'ready'
        ? speakerState.data
            // A room this user is not shown has no card: its speaker stands here by itself.
            .filter(({ roomAssignment }) => roomAssignment.state !== 'assigned')
            .map(({ id, name, online, playback, rights }) => ({
              kind: 'speaker' as const, id, name, playback, rights, members: [{ id, name, online }],
            }))
        : []),
    ],
    [roomState, groupState, speakerState],
  );

  const lists = [
    { kind: 'room', state: roomState, retry: rooms.retry },
    { kind: 'speakerGroup', state: groupState, retry: groups.retry },
    { kind: 'speaker', state: speakerState, retry: speakers.retry },
  ] as const;
  const { refresh: readRooms } = rooms;
  const { refresh: readGroups } = groups;
  const { refresh: readSpeakers } = speakers;
  const refresh = useCallback(
    (kind: TargetKind): Promise<RefreshResult<readonly { readonly id: string }[]>> =>
      kind === 'room' ? readRooms() : kind === 'speakerGroup' ? readGroups() : readSpeakers(),
    [readRooms, readGroups, readSpeakers],
  );
  return {
    places,
    loading: lists.filter(({ state }) => state.status === 'loading').map(({ kind }) => kind),
    failed: lists.flatMap(({ kind, state, retry }) => (state.status === 'error' ? [{ kind, error: state.error, retry }] : [])),
    stale: live.find(({ failure }) => failure !== null) ?? null,
    retry: () => lists.forEach(({ state, retry }) => state.status !== 'ready' && retry()),
    refresh,
    rooms,
    speakers,
  };
}
