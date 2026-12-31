import { useCallback, useLayoutEffect, useRef, type RefObject } from 'react';
import type { EntitySymbol, PlaybackSession, PlaybackSummary, Speaker, SpeakerRef, TargetKind } from '../../api';
import { useSession } from '../../session/SessionContext';
import { useSessionStop, type SessionStopState } from '../playback/PlaybackBarStop';
import { playbackAbilities, type PlaybackAbilities } from '../playback/player/PlaybackBarAbilities';
import { useFileControl, type FileControl } from '../playback/player/PlaybackBarFile';
import { usePlaybackVolume, type PlaybackVolume } from '../playback/player/PlaybackBarVolume';

/** What can play on its own: a room, a speaker group or a speaker. */
export interface HomePlace {
  readonly kind: TargetKind;
  readonly id: string;
  readonly name: string;
  readonly description?: string | null;
  /** The chosen symbol (ADR 0118); absent or null shows the one suggested by the name. */
  readonly symbol?: EntitySymbol | null;
  /** The speakers that would play; of a single speaker, itself. */
  readonly members: readonly SpeakerRef[];
  readonly playback: PlaybackSummary;
  readonly rights: { readonly use: boolean; readonly manage: boolean };
}

/** A speaker as a place of its own: itself is its only member. */
export function speakerPlace(speaker: Speaker): HomePlace {
  const { id, name, description, playback, rights, online } = speaker;
  return { kind: 'speaker', id, name, description, members: [{ id, name, online }], playback, rights };
}

export type PlaceState =
  /** It plays its own music: only this playback is controlled here. */
  | { readonly kind: 'own'; readonly session: PlaybackSession }
  /**
   * Its speakers play in playbacks started elsewhere. `worn` is set when all that can sound take part in one
   * of them: only then does the place wear that music. `held` counts the speakers in the first one.
   */
  | {
      readonly kind: 'guest';
      readonly sessions: readonly [PlaybackSession, ...PlaybackSession[]];
      readonly worn: PlaybackSession | undefined;
      readonly held: number;
    }
  /** In use by someone whose music this user may not see. */
  | { readonly kind: 'busy' }
  /** Its playback is not in the list yet, or not any more. */
  | { readonly kind: 'pending'; readonly status: 'starting' | 'playing' }
  /** It has no speakers. */
  | { readonly kind: 'empty' }
  /** All its speakers are off. */
  | { readonly kind: 'offline' }
  | { readonly kind: 'quiet' };

/** What goes on in a place, from its own summary and the playbacks this user may see. */
export function placeState(place: HomePlace, sessions: readonly PlaybackSession[]): PlaceState {
  const { id, kind, members, playback } = place;
  const own = sessions.find(({ origin }) => origin.kind === kind && origin.id === id);
  if (own) return { kind: 'own', session: own };
  const memberIds = new Set(members.map((member) => member.id));
  // The summary names one playback for a place; every room can play its own music, so its speakers say the rest.
  const [guest, ...guests] = sessions.filter(
    (session) => session.id === playback.sessionId || session.members.some(({ speaker }) => memberIds.has(speaker.id)),
  );
  if (guest) {
    const inside = new Set(guest.members.map(({ speaker }) => speaker.id));
    const isWhole = guests.length === 0 && members.every((member) => inside.has(member.id) || !member.online);
    return {
      kind: 'guest',
      sessions: [guest, ...guests],
      worn: isWhole ? guest : undefined,
      held: members.filter((member) => inside.has(member.id)).length,
    };
  }
  if (playback.state === 'busy') return { kind: 'busy' };
  if (playback.state !== 'idle') return { kind: 'pending', status: playback.state };
  if (members.length === 0) return { kind: 'empty' };
  return { kind: members.every(({ online }) => !online) ? 'offline' : 'quiet' };
}

export function usePlaceState(place: HomePlace): PlaceState {
  const { sessions } = useSession();
  return placeState(place, sessions);
}

export interface PlaceControls {
  readonly can: PlaybackAbilities;
  readonly stop: SessionStopState;
  readonly file: FileControl;
  readonly volume: PlaybackVolume;
}

/** The controls of the playback a place started itself, with what it offers this user now. */
export function usePlaceControls(session: PlaybackSession, place: Pick<HomePlace, 'name' | 'rights'>): PlaceControls {
  const stop = useSessionStop(session, place.name);
  const file = useFileControl(session);
  const volume = usePlaybackVolume(session);
  const offered = playbackAbilities(session);
  // As in the bar: a refused stop or a refusal for good leaves only what still works.
  const mayUse = place.rights.use && stop.outcome?.kind !== 'refused';
  const hasTransport = mayUse && file.error?.kind !== 'removed';
  const can: PlaybackAbilities = {
    ...offered,
    toggle: hasTransport ? offered.toggle : null,
    next: hasTransport && offered.next,
    previous: hasTransport && offered.previous,
    seek: hasTransport && offered.seek,
    shuffle: hasTransport && offered.shuffle,
    repeat: hasTransport && offered.repeat,
    volume: mayUse && offered.volume,
    stop: mayUse && offered.stop,
  };
  return { can, stop, file, volume };
}

/** Calls `onLost` when the part of the page in `boxRef` goes while it holds the focus. */
export function useFocusLost(boxRef: RefObject<HTMLElement | null>, onLost: () => void): void {
  const lost = useRef(onLost);
  useLayoutEffect(() => {
    lost.current = onLost;
  });
  useLayoutEffect(() => {
    const box = boxRef.current;
    return () => {
      if (box?.contains(document.activeElement)) lost.current();
    };
  }, [boxRef]);
}

/** Stop goes with the music it ends: the focus stays with the place. Returns what `useFocusLost` calls. */
export function useFocusStays(targetRef: RefObject<HTMLElement | null>): () => void {
  const isLost = useRef(false);
  useLayoutEffect(() => {
    if (isLost.current) {
      isLost.current = false;
      targetRef.current?.focus({ preventScroll: true });
    }
  });
  return useCallback(() => {
    isLost.current = true;
  }, []);
}
