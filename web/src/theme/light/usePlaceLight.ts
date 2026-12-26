import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { PlaybackSession } from '../../api';
import type { Light } from '../bounds';
import { usePlaceIds } from '../Household';
import { COVER_ASK_AGAIN_MS, coverSampler } from './coverSampler';
import { placeColourLight, placeFigure, placeHue, type Figure } from './placeColour';

/**
 * The light of a place or playback and where it comes from: the cover, or the place's own colour.
 * Both null: a gray card, for a quiet place and until the first cover of a playback is read.
 */
export interface PlaceLight {
  readonly light: Light | null;
  readonly source: 'cover' | 'place' | null;
}

const CLEAR: PlaceLight = { light: null, source: null };

/** What plays in a place; `coverUrl` is `coverUrl()` of src/components, null for music without a cover. */
export interface PlaceMusic {
  readonly coverUrl: string | null;
}

/** The hue of a place's own colour (ADR 0142); null, so gray, for no place and until the household is known. */
export function usePlaceHue(placeId: string | null | undefined): number | null {
  const listed = usePlaceIds();
  return useMemo(() => (listed === null || !placeId ? null : placeHue(placeId, listed)), [placeId, listed]);
}

/** The figure of five notes of a place (ADR 0144); null for no place and until the household is known, as its hue. */
export function usePlaceFigure(placeId: string | null | undefined): Figure | null {
  const listed = usePlaceIds();
  return useMemo(() => (listed === null || !placeId ? null : placeFigure(placeId, listed)), [placeId, listed]);
}

/** `holder` names whose previous light may stay while a cover loads. */
function useLight(placeId: string, music: PlaceMusic | null, holder: string): PlaceLight {
  const listed = usePlaceIds();
  const own = useMemo(() => (listed === null ? null : placeColourLight(placeId, listed)), [placeId, listed]);
  const url = music?.coverUrl ?? null;
  const cover = useSyncExternalStore(coverSampler.subscribe, () => (url === null ? null : coverSampler.peek(url)));
  const isUnread = cover === null;
  useEffect(() => {
    if (url === null) return undefined;
    coverSampler.load(url);
    if (!isUnread) return undefined;
    const timer = setInterval(() => coverSampler.load(url), COVER_ASK_AGAIN_MS);
    return () => clearInterval(timer);
  }, [url, isUnread]);

  const [held, setHeld] = useState({ holder, shown: CLEAR });
  const previous = held.holder === holder ? held.shown : CLEAR;
  let next: PlaceLight;
  if (music === null) next = CLEAR;
  else if (cover === undefined) next = previous;
  // Its own colour is not known before the household is: a guess would change under the reader's eyes.
  else if (cover === null) next = own === null ? previous : { light: own, source: 'place' };
  else next = { light: cover, source: 'cover' };

  const shown = next.light === previous.light && next.source === previous.source ? previous : next;
  // Kept in state while rendering (not in an effect), so the light never lags a frame behind.
  if (held.holder !== holder || held.shown !== shown) setHeld({ holder, shown });
  return shown;
}

/**
 * The light of a room, speaker group or speaker by its ID, with the music that plays there now
 * (null: quiet). Each place has its own; the previous light stays while its next cover loads.
 */
export function usePlaceLight(placeId: string, music: PlaceMusic | null): PlaceLight {
  return useLight(placeId, music, placeId);
}

/**
 * The light of a playback, for the player bar and Playing: as usePlaceLight, with the place it was
 * started on. When the surface turns to another playback, the light stays until that one's is known.
 */
export function useSessionLight(
  session: Pick<PlaybackSession, 'origin'> | null,
  coverUrl: string | null,
): PlaceLight {
  return useLight(session?.origin.id ?? '', session && { coverUrl }, 'session');
}
