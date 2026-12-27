import { useState } from 'react';
import type { PlaybackSession } from '../../api';
import { useSession } from '../../session/SessionContext';
import type { SessionVolumeContext } from './SessionVolume';

/**
 * A playback of the shell's list for its volume sliders. The server's answer shows at once, until the shell's
 * next read brings the session again. A read that began before the change brings an older one, which must not
 * move a slider back.
 */
export function useAnsweredSession(session: PlaybackSession): SessionVolumeContext {
  const { shellReads } = useSession();
  const [answer, setAnswer] = useState<{ readonly to: PlaybackSession; readonly session: PlaybackSession; readonly isAhead: boolean } | null>(null);
  const isCurrent =
    answer !== null &&
    (answer.to === session ||
      (answer.session.id === session.id && answer.session.incarnation + (answer.isAhead ? 1 : 0) > session.incarnation));
  const refresh = () => void shellReads.sessions();
  return {
    session: isCurrent ? answer.session : session,
    setSession: (next, isAhead = false) => {
      setAnswer({ to: session, session: next, isAhead });
      refresh();
    },
    refresh,
    markGone: refresh,
  };
}
