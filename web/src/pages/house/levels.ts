/** Which level of the house is shown, and its name in the address (pure functions). */
import type { PlaybackSession } from '../../api';
import { sessionWave } from '../playback/playbackPresentation';
import { placeState, type HomePlace } from '../shared/usePlaceState';
import type { HouseLevel } from './HouseView';

/** A level in the address and in the switch: the ID of its floor, or `none`. */
export const floorKey = (id: string | null): string => id ?? 'none';

/** What is heard in a place, all of it or a part; null: nothing this user may see. */
export function musicIn(place: HomePlace, sessions: readonly PlaybackSession[]): PlaybackSession | null {
  const state = placeState(place, sessions);
  if (state.kind === 'own') return state.session;
  return state.kind === 'guest' ? (state.worn ?? state.sessions[0]) : null;
}

/** The playback a level is marked with: one that sounds before one that is paused. */
export function musicOn(level: HouseLevel, places: readonly HomePlace[], sessions: readonly PlaybackSession[]): PlaybackSession | null {
  const on = new Set([...level.rooms, ...level.speakers.filter(({ roomId }) => roomId === null)].map(({ id }) => id));
  const heard = places.filter(({ id }) => on.has(id)).flatMap((place) => musicIn(place, sessions) ?? []);
  return heard.find((session) => sessionWave(session) === 'moving') ?? heard[0] ?? null;
}

/** Where the house opens: a level with music, else the one with the most rooms. */
export function firstLevel(levels: readonly HouseLevel[], hasMusic: (level: HouseLevel) => boolean): HouseLevel {
  const playing = levels.filter(hasMusic);
  return (playing.length > 0 ? playing : levels).reduce((best, level) => (level.rooms.length > best.rooms.length ? level : best));
}
