import type { PlaybackSession, PlaybackSummary } from '../../api';
import { sessionCoverUrl } from '../../components';
import { useSession } from '../../session/SessionContext';
import { usePlaceLight, type Light } from '../../theme';
import { sessionWave } from '../playback/playbackPresentation';

export interface PlacePlayback {
  /** The playback the place is part of; undefined while it is quiet or its playback is not known. */
  readonly session: PlaybackSession | undefined;
  /** The light of what plays there; null: gray (ADR 0124). */
  readonly light: Light | null;
  /** A playback that makes no sound now (paused, waiting for a phone): its light is lower. */
  readonly low: boolean;
}

/**
 * What a room, speaker group or speaker plays and the light it wears. All places of one playback share
 * that playback's light; without a cover it is the own colour of the place it was started on. `playback`
 * is null for a place whose surroundings already wear the light. In use by others is quiet: this user is not
 * shown what plays.
 */
export function usePlacePlayback(placeId: string, playback: PlaybackSummary | null): PlacePlayback {
  const { sessions } = useSession();
  const session = playback?.sessionId ? sessions.find(({ id }) => id === playback.sessionId) : undefined;
  const music = session ? { coverUrl: sessionCoverUrl(session) } : null;
  const { light } = usePlaceLight(session?.origin.id ?? placeId, music);
  return { session, light, low: session !== undefined && sessionWave(session) !== 'moving' };
}
