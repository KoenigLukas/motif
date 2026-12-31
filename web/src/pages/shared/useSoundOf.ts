import { useMemo } from 'react';
import type { PlaybackSession, SpeakerRef } from '../../api';
import { useSession } from '../../session/SessionContext';
import { sessionWave } from '../playback/playbackPresentation';

/** The playback each speaker is heard in. */
export function useSoundOf(): (member: SpeakerRef) => PlaybackSession | undefined {
  const { sessions } = useSession();
  const sounding = useMemo(() => sessions.filter((session) => sessionWave(session) === 'moving'), [sessions]);
  return (member) =>
    member.online ? sounding.find(({ members }) => members.some(({ speaker }) => speaker.id === member.id)) : undefined;
}
