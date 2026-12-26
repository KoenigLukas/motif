import { useEffect, useState } from 'react';
import { callApi, type PlaybackSession, type QueueItem } from '../../api';
import { useSession } from '../../session/SessionContext';
import { sessionWave } from '../playback/playbackPresentation';

/** The song of a playback with the place it has in its library; null while it is silent, unknown or has no queue. */
export function useCurrentSong(session: PlaybackSession | undefined): QueueItem | null {
  const { api } = useSession();
  const sessionId = session?.id;
  const revision = session?.file?.queueRevision;
  const position = session?.file?.currentPosition;
  const key = `${sessionId}|${revision}|${position}`;
  const [held, setHeld] = useState<{ readonly key: string; readonly item: QueueItem | null } | null>(null);
  useEffect(() => {
    if (!api || sessionId === undefined || revision === undefined) return undefined;
    const abort = new AbortController();
    void callApi(() =>
      api.client.GET('/playback/sessions/{sessionId}/queue', { params: { path: { sessionId } }, signal: abort.signal }),
    ).then((result) => {
      // Only a mark hangs on this: without an answer there is none.
      if (result.ok && !abort.signal.aborted) {
        setHeld({ key, item: result.data.items.find((item) => item.position === result.data.currentPosition) ?? null });
      }
    });
    return () => abort.abort();
  }, [api, sessionId, revision, key]);
  return session && sessionWave(session) === 'moving' && held?.key === key ? held.item : null;
}
