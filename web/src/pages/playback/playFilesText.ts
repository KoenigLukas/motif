import type { IntlShape } from 'react-intl';
import type { PlayChoice } from './playMemory';
import type { StartAlert } from './playText';
import { memoByIntl } from './textMemo';

/** Texts of the Files source of the play sheet (browse-library BL-1, BL-2, BL-9, BL-12, E3, E8 to E10). */
export const filesText = memoByIntl((intl: IntlShape) => ({
  FILES_DESCRIPTION: intl.formatMessage({ id: 'playback.files.description' }),
  FILES_LOAD_FAILED: intl.formatMessage({ id: 'playback.files.loadFailed' }),
  CHOOSE_REASON: intl.formatMessage({ id: 'playback.files.chooseReason' }),
  SHUFFLE_LABEL: intl.formatMessage({ id: 'playback.files.shuffleLabel' }),
}));

/** E3: the library right is gone (the pane's onRightsLost, a refused start, a live re-read). */
export function noFilesRight(intl: IntlShape): StartAlert {
  return {
    title: intl.formatMessage({ id: 'playback.files.noRight' }),
    body: intl.formatMessage({ id: 'playback.files.noRightBody' }),
  };
}

/** The same text as an info alert when it was found by a re-read, not by a refused request. */
export function noFilesRightInfo(intl: IntlShape): StartAlert {
  return { ...noFilesRight(intl), variant: 'info' };
}

/** E8, `item_unsupported`: the start-playback E2 text. */
export function itemUnsupportedAlert(intl: IntlShape): StartAlert {
  return {
    title: intl.formatMessage({ id: 'playback.files.itemUnsupported' }),
    body: intl.formatMessage({ id: 'playback.files.itemUnsupportedBody' }),
  };
}

/** `item_unsupported` of a folder or library: there is no song in it or below it (D-251). */
export function noSongsAlert(intl: IntlShape, name: string): StartAlert {
  return { title: intl.formatMessage({ id: 'libraryPlay.noSongs' }, { name }) };
}

/** E9, `library_unavailable`: the start-playback E8 text. */
export function libraryUnavailableAlert(intl: IntlShape): StartAlert {
  return {
    title: intl.formatMessage({ id: 'playback.files.libraryUnavailable' }),
    body: intl.formatMessage({ id: 'playback.files.libraryUnavailableBody' }),
  };
}

/** E10: a `404` while the target can still be read. */
export function fileGoneAlert(intl: IntlShape): StartAlert {
  return { title: intl.formatMessage({ id: 'playback.files.gone' }) };
}

/** The most files one start or addition takes from a folder or library (contract, D-251). */
const FILE_LIMIT = 5000;

/** Said when an answer to a start or an addition has `limited` (D-251). */
export function limitedText(intl: IntlShape): string {
  return intl.formatMessage({ id: 'playback.files.limited' }, { count: FILE_LIMIT });
}

/** The second line of a choice (BL-9): how much of it plays, where it lies and in which order. */
export function choiceDetail(intl: IntlShape, choice: PlayChoice): string {
  const { supportedFileCount: count, unsupportedFileCount: skipped } = choice;
  const isFolder = choice.kind === 'folder';
  // Absent: the folder was not read, or the choice was remembered before D-251. Neither is then claimed.
  const hasFolders = isFolder && choice.hasFolders === true;
  const isCounted = isFolder && choice.hasFolders === false;
  const where = isFolder ? choice.trail.slice(0, -1) : choice.trail;
  return [
    choice.kind === 'library' ? intl.formatMessage({ id: 'playback.files.wholeLibrary' }) : where.join(', '),
    // The count is known once the folder was read; with subfolders it is not known at all (D-251).
    hasFolders ? intl.formatMessage({ id: 'playback.files.withFolders' }) : '',
    isCounted && count > 0 ? intl.formatMessage({ id: 'playback.files.count' }, { count }) : '',
    isCounted && skipped > 0 ? intl.formatMessage({ id: 'playback.files.skipped' }, { count: skipped }) : '',
    choice.kind === 'file' || choice.sort === 'default' ? '' : intl.formatMessage({ id: 'playback.files.order' }, { sort: choice.sort }),
  ]
    .filter((part) => part !== '')
    .join(' \u00b7 ');
}
