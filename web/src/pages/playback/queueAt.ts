import type { PlaybackSession, Queue } from '../../api';

/**
 * Whether `queue` is still what the server has, but for the song that plays: a newer song changes neither the
 * order nor the revision. A song the server skipped on the way got its error in the queue (D-207), which only
 * the playback tells: then the queue is read again.
 */
function isStillTheQueue(queue: Queue, session: PlaybackSession): boolean {
  const { file } = session;
  if (!file || session.id !== queue.sessionId || file.queueRevision !== queue.queueRevision) return false;
  const skipped = file.lastItemError;
  if (!skipped) return true;
  return Math.abs(file.currentPosition - queue.currentPosition) === 1 && queue.items[skipped.position]?.error !== undefined;
}

/**
 * The queue as it is with the song that `session` says plays, without reading thousands of songs anew for each
 * one; the same object when the playback tells nothing newer, or when the queue has to be read again.
 */
export function queueAt(queue: Queue, session: PlaybackSession): Queue {
  const position = session.file?.currentPosition;
  if (
    position === undefined ||
    position === queue.currentPosition ||
    session.incarnation <= queue.incarnation ||
    queue.items[position]?.position !== position ||
    !isStillTheQueue(queue, session)
  ) {
    return queue;
  }
  // What plays has no error any more.
  const { error, ...playing } = queue.items[position];
  const items = error === undefined ? queue.items : queue.items.map((item) => (item.position === position ? playing : item));
  return { ...queue, incarnation: session.incarnation, currentPosition: position, items };
}
