import type { IntlShape } from 'react-intl';
import { memoByIntl } from './textMemo';

/**
 * The words of the append dialog (CD6 queue QU-11, QU-12, E11 to E16, wireframe libraries/queue.html
 * states 11 to 14). Names are file and folder names, never paths or IDs.
 */
export const appendText = memoByIntl((intl: IntlShape) => ({
  ADD_FILES_LABEL: intl.formatMessage({ id: 'playback.append.addFilesLabel' }),
  ADD_FILES_BUTTON: intl.formatMessage({ id: 'playback.append.addFilesButton' }),
  /** E13, override of 5.3: says what is still possible. */
  APPEND_FORBIDDEN_TEXT: intl.formatMessage({ id: 'playback.append.forbidden' }),
  APPEND_CLOSE_LABEL: intl.formatMessage({ id: 'playback.append.close' }),
  /** E11 (5.3): the retry also met a newer queue. */
  APPEND_CONFLICT_TEXT: intl.formatMessage({ id: 'playback.append.conflict' }),
  APPEND_CONFLICT_BODY: intl.formatMessage({ id: 'playback.append.conflictBody' }),
  /** E14 (5.3). */
  UNSUPPORTED_TEXT: intl.formatMessage({ id: 'playback.append.unsupported' }),
  UNSUPPORTED_BODY: intl.formatMessage({ id: 'playback.append.unsupportedBody' }),
  /** E15: override of 5.3 for `not_found`, 5.3 for `library_unavailable`. */
  GONE_TEXT: intl.formatMessage({ id: 'playback.append.gone' }),
  GONE_BODY: intl.formatMessage({ id: 'playback.append.goneBody' }),
  UNAVAILABLE_TEXT: intl.formatMessage({ id: 'playback.append.unavailable' }),
  UNAVAILABLE_BODY: intl.formatMessage({ id: 'playback.append.unavailableBody' }),
  TRY_AGAIN: intl.formatMessage({ id: 'playback.append.tryAgain' }),
  BACK_TO_LIBRARIES: intl.formatMessage({ id: 'playback.append.backToLibraries' }),
  /** QU-11: the status while the append is in flight. */
  ADDING_TEXT: intl.formatMessage({ id: 'playback.append.adding' }),
}));

/** QU-11: "Added So What.flac to the end of the queue." */
export function addedFileText(intl: IntlShape, name: string): string {
  return intl.formatMessage({ id: 'playback.append.addedFile' }, { name });
}

/**
 * QU-11 (D-207 G9): from the answer's `added` and `skipped`: "Added 3 files to the end of the queue."
 * or "3 files added, 1 skipped because it cannot be played."; no skipped part when none was skipped.
 */
export function addedFolderText(intl: IntlShape, added: number, skipped: number): string {
  return intl.formatMessage(
    { id: skipped > 0 ? 'playback.append.addedFolderSkipped' : 'playback.append.addedFolder' },
    { added, skipped },
  );
}
