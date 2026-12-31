import { useCallback, useMemo, useState } from 'react';
import { noClient, type PlaybackSession } from '../../../api';
import type { NormalizedApiError } from '../../../errors';
import { useLiveRead } from '../../../hooks/useLiveRead';
import { useResource } from '../../../hooks/useResource';
import { useSession } from '../../../session/SessionContext';
import { readPlayMemory } from '../../playback/playMemory';
import { readLibraryPlace, storeLibraryPlace, type PlaceRef } from './placeMemory';
import { isSamePlace, readPlaces, type Place, type PlacesRead } from './readPlaces';

export interface Places {
  readonly status: 'loading' | 'error' | 'ready';
  readonly error: NormalizedApiError | null;
  /** Rooms, speaker groups, then speakers without a room; only those this user may use. */
  readonly places: readonly Place[];
  /** Where music would start; null while the lists load, and without any place. */
  readonly chosen: Place | null;
  readonly choose: (place: PlaceRef) => void;
  readonly retry: () => void;
  /** Reads the lists again, silently. */
  readonly refresh: () => void;
}

const NONE: PlacesRead = { places: [], roomNames: new Map() };

/** The place this browser started music in last (FR-PLAY-009). */
function lastPlayed(userId: string | undefined, places: readonly Place[]): Place | undefined {
  let last: Place | undefined;
  let lastAt = '';
  for (const place of userId === undefined ? [] : places) {
    const savedAt = readPlayMemory(userId!, place)?.savedAt ?? '';
    if (savedAt > lastAt) {
      last = place;
      lastAt = savedAt;
    }
  }
  return last;
}

/**
 * Where the Library can play. The first that is listed: the last pick in this tab, the place of the
 * chosen playback, the place played last, the first place that can play, one that is online.
 */
export function usePlaces(chosenSession: PlaybackSession | null): Places {
  const { api, me, held: heldAnswers } = useSession();
  const userId = me?.id;
  const { state, retry, refresh: read } = useResource<PlacesRead>(
    async (signal) => (api ? readPlaces(api, signal) : noClient()),
    heldAnswers.list('places'),
  );
  useLiveRead({ resourceTypes: ['room', 'speakerGroup', 'speaker', 'playbackSession', 'rights'], read });

  const [picked, setPicked] = useState<PlaceRef | null>(() => readLibraryPlace(userId));
  const [held, setHeld] = useState<PlaceRef | null>(null);
  const { places } = state.status === 'ready' ? state.data : NONE;
  const listed = (ref: PlaceRef | null | undefined) => (ref ? places.find((place) => isSamePlace(place, ref)) : undefined);

  const ofSession =
    listed(chosenSession?.origin) ??
    // Started on a single speaker of a room: the room.
    (chosenSession && chosenSession.members.length > 0
      ? places.find((place) => chosenSession.members.every((member) => place.speakers.some(({ id }) => id === member.speaker.id)))
      : undefined);
  const isOnline = (place: Place) => place.speakers.some(({ online }) => online);
  // Kept until a playback or a pick says otherwise: the buttons never move to another place by themselves.
  const chosen =
    listed(picked) ??
    ofSession ??
    listed(held) ??
    lastPlayed(userId, places) ??
    places.find((place) => !place.isBusy && isOnline(place)) ??
    places.find(isOnline) ??
    places[0] ??
    null;
  // While no speaker is online, as right after a start of the server, nothing is kept: the first that comes takes over.
  if (chosen !== null && places.some(isOnline) && (held === null || !isSamePlace(chosen, held))) setHeld({ kind: chosen.kind, id: chosen.id });

  const choose = useCallback(
    ({ kind, id }: PlaceRef) => {
      setPicked({ kind, id });
      storeLibraryPlace(userId, { kind, id });
    },
    [userId],
  );
  const refresh = useCallback(() => void read(), [read]);
  return useMemo(
    () => ({
      status: state.status,
      error: state.status === 'error' ? state.error : null,
      places,
      chosen,
      choose,
      retry,
      refresh,
    }),
    [state, places, chosen, choose, retry, refresh],
  );
}
