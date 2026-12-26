import type { IntlShape } from 'react-intl';
import type { PlaybackSession } from '../../../api';
import { stateReason } from '../../playback/playText';
import { isSamePlace, type Place } from './readPlaces';

/** What starting music in a place means now (the state table of FEAT-162, section 5). */
export type PlaceOffer =
  | { readonly kind: 'play' }
  /** It plays: "Play now" ends all of `ending`; "Add to queue" goes to `appendTo`, null where no queue takes it. */
  | { readonly kind: 'ask'; readonly ending: readonly PlaybackSession[]; readonly appendTo: PlaybackSession | null }
  /** `ending` holds the playbacks that are stopping, for a second try at a refused stop. */
  | { readonly kind: 'blocked'; readonly reason: string; readonly ending: readonly PlaybackSession[] };

/** A queue can be edited where the playback has one, whatever its source is. */
export function hasQueue(session: Pick<PlaybackSession, 'file'>): boolean {
  return session.file !== undefined;
}

export function placeOffer(intl: IntlShape, place: Place, sessions: readonly PlaybackSession[]): PlaceOffer {
  const blocked = (reason: string, ending: readonly PlaybackSession[] = []): PlaceOffer => ({ kind: 'blocked', reason, ending });
  const target = { kind: place.kind, id: place.id, name: place.name };

  const unreachable = stateReason(intl, target, place.speakers[0]?.online, place.speakers);
  if (unreachable !== null) return blocked(unreachable);
  if (place.isBusy) return blocked(intl.formatMessage({ id: 'libraryPlay.reason.inUse' }, { place: place.name }));

  const own = new Set(place.speakers.map(({ id }) => id));
  const held = sessions.filter(
    (session) => isSamePlace(session.origin, place) || session.members.some(({ speaker }) => own.has(speaker.id)),
  );
  if (held.some(({ lifecycle }) => lifecycle === 'stopping' || lifecycle === 'ending')) {
    return blocked(intl.formatMessage({ id: 'libraryPlay.reason.stopping' }, { place: place.name }), held);
  }
  // Active without a listed playback: the list is about to follow.
  if (held.some(({ lifecycle }) => lifecycle === 'starting') || (held.length === 0 && place.playback.state !== 'idle')) {
    return blocked(intl.formatMessage({ id: 'libraryPlay.reason.starting' }, { place: place.name }));
  }
  if (held.length === 0) return { kind: 'play' };
  const [first] = held;
  const isOwn = held.length === 1 && first !== undefined && isSamePlace(first.origin, place);
  return { kind: 'ask', ending: held, appendTo: isOwn && hasQueue(first) ? first : null };
}
