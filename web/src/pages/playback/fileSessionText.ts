import type { IntlShape } from 'react-intl';
import { type LastItemError, type PlaybackSession, type SessionFile, shownTitle } from '../../api';
import { memoByIntl } from './textMemo';

/** A transport action of the session view (queue QU-4). */
export type FileAction = 'pause' | 'resume' | 'next' | 'previous' | 'repeat';

export const fileSessionText = memoByIntl((intl: IntlShape) => ({
  /** QU-4: the visible text while Pause and Next wait for the session to start. */
  STARTING_REASON: intl.formatMessage({ id: 'playback.file.startingReason' }),
  /** QU-13: the same while the playback waits for its library. */
  UNREACHABLE_REASON: intl.formatMessage({ id: 'playback.file.unreachableReason' }),
  /** QU-3: while paused; claims the reservation only, never silence. */
  /** E1: the member warning until the next read confirms (session-file.html f-errors). */
  CHECK_SPEAKER_TEXT: intl.formatMessage({ id: 'playback.file.checkSpeaker' }),
  /** E7: an unknown `409` (status-class text, accessibility.md 5.3). */
  REFUSED_TEXT: intl.formatMessage({ id: 'playback.file.refused' }),
  /** QU-1, E17: the queue read failed while the session read worked. */
  QUEUE_FAILED_TEXT: intl.formatMessage({ id: 'playback.file.queueFailed' }),
  /** README C8: after no answer the controls wait for a successful re-read (Retry). */
  BLOCKED_REASON: intl.formatMessage({ id: 'playback.file.blockedReason' }),
}));

/** QU-2: "File 2 of 7" (`position + 1` of the queue length). */
export function filePositionLine(intl: IntlShape, currentPosition: number, length: number): string {
  return intl.formatMessage({ id: 'playback.file.position' }, { position: currentPosition + 1, length });
}

/** QU-2: "Music · Night drive", the library and the folder of the song; the library alone for a song in its root. */
export function sourceLibraryLine(intl: IntlShape, libraryName: string, folderNames: readonly string[] = []): string {
  const folder = folderNames[folderNames.length - 1];
  return folder === undefined ? libraryName : intl.formatMessage({ id: 'playback.file.sourceFolder' }, { library: libraryName, folder });
}

/** A media position as m:ss, or h:mm:ss from one hour (QU-3). */
export function formatMediaPosition(intl: IntlShape, ms: number): string {
  const total = Math.floor(Math.max(0, ms) / 1000);
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const two = (n: number) => intl.formatNumber(n, { minimumIntegerDigits: 2 });
  const seconds = two(total % 60);
  return hours > 0
    ? `${intl.formatNumber(hours)}:${two(minutes)}:${seconds}`
    : `${intl.formatNumber(minutes)}:${seconds}`;
}

/** QU-3: "Paused at 1:23"; without a known position, "Paused. The speakers stay reserved." */
export function pausedLineText(intl: IntlShape, mediaPositionMs: number | null | undefined): string {
  return mediaPositionMs === null || mediaPositionMs === undefined
    ? intl.formatMessage({ id: 'playback.file.pausedNoPosition' })
    : intl.formatMessage({ id: 'playback.file.pausedLine' }, { position: formatMediaPosition(intl, mediaPositionMs) });
}

/** QU-13: the skipped-file notice; the title or the file name (D-228), never a path or the raw code. */
export function skippedText(intl: IntlShape, error: LastItemError): string {
  const name = shownTitle(error.title, error.fileName);
  switch (error.code) {
    case 'unsupported':
      return intl.formatMessage({ id: 'playback.file.skippedUnsupported' }, { name });
    case 'corrupt':
      return intl.formatMessage({ id: 'playback.file.skippedCorrupt' }, { name });
    default:
      return intl.formatMessage({ id: 'playback.file.skippedUnreadable' }, { name });
  }
}

/** QU-13: the files this tab saw skipped, never claimed complete (G4). */
export function skippedSummary(intl: IntlShape, count: number): string {
  return intl.formatMessage({ id: 'playback.file.skippedSummary' }, { count });
}

/** QU-13: `source_error`, named when `lastItemError` names the current position. */
export function sourceFailedText(intl: IntlShape, file: SessionFile): string {
  const error = file.lastItemError;
  return error && error.position === file.currentPosition
    ? intl.formatMessage({ id: 'playback.file.sourceFailedNamed' }, { name: shownTitle(error.title, error.fileName) })
    : intl.formatMessage({ id: 'playback.ended.fileError' });
}

/** The repeat mode as a polite status. */
function repeatText(intl: IntlShape, mode: SessionFile['repeatMode']): string {
  switch (mode) {
    case 'off':
      return intl.formatMessage({ id: 'playback.file.repeatOff' });
    case 'all':
      return intl.formatMessage({ id: 'playback.file.repeatAll' });
    case 'one':
      return intl.formatMessage({ id: 'playback.file.repeatOne' });
  }
}

/** "Now playing So What.flac.", from the returned session. */
export function nowPlayingText(intl: IntlShape, session: Pick<PlaybackSession, 'file'>): string | null {
  return session.file
    ? intl.formatMessage(
        { id: 'playback.file.successNext' },
        { name: shownTitle(session.file.currentTitle, session.file.currentFileName) },
      )
    : null;
}

/** QU-4: the polite status after a `200`, or null when the answer does not show the asked-for state. */
export function successText(
  intl: IntlShape,
  action: FileAction,
  before: Pick<PlaybackSession, 'file'>,
  after: Pick<PlaybackSession, 'lifecycle' | 'sourceStatus' | 'file'>,
): string | null {
  if (after.lifecycle !== 'active') {
    return null;
  }
  switch (action) {
    case 'pause':
      return after.sourceStatus === 'paused' ? intl.formatMessage({ id: 'playback.file.successPaused' }) : null;
    case 'resume':
      return after.sourceStatus === 'connected' ? intl.formatMessage({ id: 'playback.file.successPlaying' }) : null;
    case 'next':
    case 'previous':
      if (!after.file) {
        return null;
      }
      if (after.file.currentPosition !== before.file?.currentPosition) {
        return nowPlayingText(intl, after);
      }
      return intl.formatMessage(
        { id: 'playback.file.successRestart' },
        { name: shownTitle(after.file.currentTitle, after.file.currentFileName) },
      );
    case 'repeat':
      return after.file ? repeatText(intl, after.file.repeatMode) : null;
  }
}

/** QU-4: the polite status when a stale action no longer applies (not an error), or null. */
export function notApplicableText(
  intl: IntlShape,
  action: FileAction,
  before: Pick<PlaybackSession, 'file'>,
  fresh: Pick<PlaybackSession, 'lifecycle' | 'sourceStatus' | 'file'>,
): string | null {
  if (fresh.lifecycle !== 'active') {
    return null;
  }
  switch (action) {
    case 'pause':
      return fresh.sourceStatus === 'paused' ? intl.formatMessage({ id: 'playback.file.alreadyPaused' }) : null;
    case 'resume':
      return fresh.sourceStatus === 'connected' ? intl.formatMessage({ id: 'playback.file.alreadyPlaying' }) : null;
    case 'next':
    case 'previous':
      // The same file (another queue, a restart): no claim that it moved on.
      return fresh.file && fresh.file.currentPosition !== before.file?.currentPosition
        ? intl.formatMessage({ id: 'playback.file.movedOn' }, { name: shownTitle(fresh.file.currentTitle, fresh.file.currentFileName) })
        : null;
    case 'repeat':
      return fresh.file ? repeatText(intl, fresh.file.repeatMode) : null;
  }
}

/** E1: a speaker refused or did not confirm; names the speaker and what may still be true. */
export function notConfirmedText(intl: IntlShape, action: FileAction, names: readonly string[]): string {
  const who =
    names.length > 0
      ? intl.formatList(names, { type: 'conjunction' })
      : intl.formatMessage({ id: 'playback.file.aSpeaker' });
  const values = { who, count: Math.max(names.length, 1) };
  switch (action) {
    case 'pause':
      return intl.formatMessage({ id: 'playback.file.notConfirmedPause' }, values);
    case 'resume':
      return intl.formatMessage({ id: 'playback.file.notConfirmedResume' }, values);
    case 'next':
    case 'previous':
      return intl.formatMessage({ id: 'playback.file.notConfirmedNext' }, values);
    case 'repeat':
      return intl.formatMessage({ id: 'playback.file.notConfirmedRepeat' }, values);
  }
}
