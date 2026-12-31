import { useEffect, useState } from 'react';
import { callApi, type PlaybackSession, type Queue, type QueueItem } from '../../api';
import { useHeldAnswer } from '../../hooks/useHeldAnswer';
import { useSession } from '../../session/SessionContext';
import { sessionWave } from '../playback/playbackPresentation';

/**
 * The song of a playback with the place it has in its library; null while it is silent (unless `alsoSilent`),
 * unknown or has no queue.
 */
export function useCurrentSong(session: PlaybackSession | undefined, alsoSilent = false): QueueItem | null {
  const { api, held } = useSession();
  const sessionId = session?.id;
  const revision = session?.file?.queueRevision;
  const position = session?.file?.currentPosition;
  const [read, setRead] = useState<Queue | null>(null);
  const ask = useHeldAnswer(sessionId === undefined ? undefined : held.queues.of(sessionId), sessionId);
  // One read per order of the queue: the next song is in it as well.
  const isRead = (queue: Queue | null | undefined): queue is Queue =>
    queue !== null && queue !== undefined && queue.sessionId === sessionId && queue.queueRevision === revision;
  const known = sessionId === undefined ? undefined : held.queues.get(sessionId);
  const queue = isRead(read) ? read : isRead(known) ? known : null;
  const isMissing = queue === null;
  useEffect(() => {
    if (!api || sessionId === undefined || revision === undefined || !isMissing) return undefined;
    const abort = new AbortController();
    const turn = ask();
    void callApi(() =>
      api.client.GET('/playback/sessions/{sessionId}/queue', { params: { path: { sessionId } }, signal: abort.signal }),
    ).then((result) => {
      if (abort.signal.aborted) return;
      // Only a mark hangs on this: without an answer there is none.
      if (result.ok) setRead(turn.accept(result.data));
      else if (!turn.keepsAfter(result.error)) setRead(null);
    });
    return () => abort.abort();
  }, [api, ask, sessionId, revision, isMissing]);
  if (!session || (!alsoSilent && sessionWave(session) !== 'moving') || queue === null) return null;
  return queue.items.find((item) => item.position === position) ?? null;
}
