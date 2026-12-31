import type { IntlShape } from 'react-intl';
import type { QueueItem } from '../../api';
import { memoByIntl } from './textMemo';

/**
 * The words of the queue section of a file session (CD6 queue QU-7 to QU-12, E10, E12, E16, and
 * wireframe libraries/queue.html states 1 to 10). Names are file names, never paths or IDs.
 */
export const queueText = memoByIntl((intl: IntlShape) => ({
  /** QU-7 and the wireframe: the section heading. */
  QUEUE_HEADING: intl.formatMessage({ id: 'playback.queue.heading' }),
  /** E10 (5.3): a move or remove met a newer queue; the new queue is already on screen. */
  CHANGED_TEXT: intl.formatMessage({ id: 'playback.queue.changed' }),
  CONFLICT_TEXT: intl.formatMessage({ id: 'playback.queue.conflict' }),
  /** E12, override of 5.3 (names the cause). */
  INVALID_EDIT_TEXT: intl.formatMessage({ id: 'playback.queue.invalidEdit' }),
  NOTHING_CHANGED_TEXT: intl.formatMessage({ id: 'playback.queue.nothingChanged' }),
  /** QU-18: `item_unsupported`, the pressed song cannot be opened. */
  UNPLAYABLE_TEXT: intl.formatMessage({ id: 'playback.queue.unplayable' }),
  /** M9: a pending edit after 10 seconds; there is no cancel. */
  SLOW_TEXT: intl.formatMessage({ id: 'playback.queue.slow' }),
  /** QU-7a: the Shuffle toggle, its tooltips, its pending text and its polite statuses. */
  SHUFFLED_ON_TEXT: intl.formatMessage({ id: 'playback.queue.shuffledOn' }),
  SHUFFLED_OFF_TEXT: intl.formatMessage({ id: 'playback.queue.shuffledOff' }),
  /** E16: Retry is a read, never a repeated write. */
  TRY_AGAIN_LABEL: intl.formatMessage({ id: 'playback.queue.tryAgain' }),
}));

/**
 * QU-12, N8: a newer queue arrived while a gesture is held. The drag wording is the design's; the
 * menu wording follows it for an open row menu.
 */
export function newerQueueWaitingText(intl: IntlShape, gesture: 'drag' | 'menu'): string {
  return intl.formatMessage({
    id: gesture === 'drag' ? 'playback.queue.newerDrag' : 'playback.queue.newerMenu',
  });
}

/** QU-7: "7 songs, 4 up next" (from `items` and `currentPosition`). */
export function countLine(intl: IntlShape, total: number, upNext: number): string {
  return intl.formatMessage({ id: 'playback.queue.count' }, { total, upNext });
}

/** E10: the hint under the alert; says what did not happen. */
export function conflictBody(intl: IntlShape, kind: 'move' | 'remove' | 'shuffle' | 'play'): string {
  return intl.formatMessage({
    id:
      kind === 'move'
        ? 'playback.queue.conflictMove'
        : kind === 'remove'
          ? 'playback.queue.conflictRemove'
          : kind === 'shuffle'
            ? 'playback.queue.conflictShuffle'
            : 'playback.queue.conflictPlay',
  });
}

/**
 * QU-8, QU-9: the polite status after the server confirmed a move. A one-step move (the menu's
 * Move up and Move down) names its direction: "Moved Moon.flac up, to position 1 of 5 up next."
 * A longer move (a drag): "Moved Moon.flac to position 2 of 5 up next."
 */
export function movedText(
  intl: IntlShape,
  name: string,
  direction: 'up' | 'down' | null,
  place: number,
  upNext: number,
): string {
  const values = { name, place, upNext };
  if (direction === null) {
    return intl.formatMessage({ id: 'playback.queue.moved' }, values);
  }
  return intl.formatMessage(
    { id: direction === 'up' ? 'playback.queue.movedUp' : 'playback.queue.movedDown' },
    values,
  );
}

/** QU-10: the polite status after the server confirmed a remove. */
export function removedText(intl: IntlShape, name: string): string {
  return intl.formatMessage({ id: 'playback.queue.removed' }, { name });
}

/**
 * QU-7 (D-207 G1): where a queued file comes from, "Music / Album" from `libraryName` and
 * `folderNames` (display names, never a path). Undefined when the server sent neither. A song with title and
 * artist names its folder only, so that a row stays short.
 */
export function queueItemTrail(item: Pick<QueueItem, 'title' | 'artist' | 'libraryName' | 'folderNames'>): string | undefined {
  // A song with its names needs only its folder, mostly the album; the whole way is for files that say nothing else.
  if (item.title && item.artist && item.folderNames?.length) return item.folderNames.at(-1);
  const parts = [...(item.libraryName ? [item.libraryName] : []), ...(item.folderNames ?? [])];
  return parts.length > 0 ? parts.join(' / ') : undefined;
}

/** QU-13 (D-207 G4): the row text of a skipped item, "Skipped: it could not be read"; text, not colour alone. */
export function queueItemErrorText(intl: IntlShape, code: 'unreadable' | 'unsupported' | 'corrupt'): string {
  switch (code) {
    case 'unsupported':
      return intl.formatMessage({ id: 'playback.queue.partSkippedUnsupported' });
    case 'corrupt':
      return intl.formatMessage({ id: 'playback.queue.partSkippedCorrupt' });
    default:
      return intl.formatMessage({ id: 'playback.queue.partSkippedUnreadable' });
  }
}
