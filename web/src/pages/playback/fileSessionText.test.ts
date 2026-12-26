import { describe, expect, it } from 'vitest';
import { createAppIntl } from '../../i18n';
import {
  filePositionLine,
  formatMediaPosition,
  notApplicableText,
  notConfirmedText,
  pausedLineText,
  skippedSummary,
  skippedText,
  sourceFailedText,
  successText,
} from './fileSessionText';
import { endedText, inferEndedReason, memberCountLine } from './sessionText';

const intl = createAppIntl('en');
const file = (currentPosition: number, currentFileName = 'So What.flac') => ({
  queueRevision: 1,
  currentPosition,
  currentFileName,
  itemCount: 4,
  repeatMode: 'off' as const,
  shuffle: false,
});

describe('C6.9 file session texts (CD6 queue QU-2 to QU-6, QU-13, E1)', () => {
  // Verifies: DR-AUDIO-003 (Pause position retained)
  it('QU-2, QU-3 position lines, the plain line without a known position', () => {
    expect(filePositionLine(intl, 1, 7)).toBe('File 2 of 7');
    expect(formatMediaPosition(intl, 83_000)).toBe('1:23');
    expect(formatMediaPosition(intl, 0)).toBe('0:00');
    expect(formatMediaPosition(intl, 3_723_000)).toBe('1:02:03');
    expect(pausedLineText(intl, 83_000)).toBe('Paused at 1:23. The speakers stay reserved.');
    expect(pausedLineText(intl, null)).toBe('Paused. The speakers stay reserved.');
    expect(pausedLineText(intl, undefined)).toBe('Paused. The speakers stay reserved.');
  });

  // Verifies: IR-AUDIO-003 (Item failure has a safe body)
  // Verifies: FR-APP-016 (D-228: the title tag in place of the file name)
  it('QU-13 names the file, never the code', () => {
    expect(skippedText(intl, { position: 3, fileName: 'notes.flac', code: 'unreadable' })).toBe(
      'Skipped notes.flac: it could not be read.',
    );
    expect(skippedText(intl, { position: 3, fileName: 'notes.txt', code: 'unsupported' })).toBe(
      'Skipped notes.txt: it is not a supported audio file.',
    );
    expect(skippedText(intl, { position: 3, fileName: 'broken.mp3', code: 'corrupt' })).toBe(
      'Skipped broken.mp3: the file looks damaged.',
    );
    expect(skippedText(intl, { position: 3, fileName: '01 dawn.mp3', title: 'Dawn', code: 'corrupt' })).toBe(
      'Skipped Dawn: the file looks damaged.',
    );
    expect(skippedSummary(intl, 2)).toBe('Skipped in this playback: 2 files');
    expect(sourceFailedText(intl, { ...file(2), lastItemError: { position: 2, fileName: 'Moon.flac', code: 'corrupt' } })).toBe(
      'Playback ended because Moon.flac could not be read.',
    );
    expect(sourceFailedText(intl, { ...file(2), lastItemError: null })).toBe('Playback ended because a file could not be read.');
  });

  it('QU-4 statuses follow the returned state only', () => {
    const before = { file: file(1) };
    expect(successText(intl, 'pause', before, { lifecycle: 'active', sourceStatus: 'paused', file: file(1) })).toBe('Paused.');
    expect(successText(intl, 'pause', before, { lifecycle: 'active', sourceStatus: 'connected', file: file(1) })).toBeNull();
    expect(successText(intl, 'resume', before, { lifecycle: 'active', sourceStatus: 'paused', file: file(1) })).toBeNull();
    expect(successText(intl, 'next', before, { lifecycle: 'active', sourceStatus: 'connected', file: file(2, 'Moon.flac') })).toBe(
      'Now playing Moon.flac.',
    );
    expect(successText(intl, 'previous', before, { lifecycle: 'active', sourceStatus: 'paused', file: file(1, 'Moon.flac') })).toBe(
      'Back to the start of Moon.flac.',
    );
    expect(
      successText(intl, 'repeat', before, {
        lifecycle: 'active',
        sourceStatus: 'connected',
        file: { ...file(1), repeatMode: 'all' },
      }),
    ).toBe('Repeat all is on.');
    expect(notApplicableText(intl, 'resume', before, { lifecycle: 'active', sourceStatus: 'connected', file: file(1) })).toBe(
      'Already playing.',
    );
    expect(notApplicableText(intl, 'next', before, { lifecycle: 'active', sourceStatus: 'connected', file: file(2, 'Moon.flac') })).toBe(
      'The playback moved on to Moon.flac.',
    );
    expect(notApplicableText(intl, 'pause', before, { lifecycle: 'stopping', sourceStatus: 'paused', file: file(1) })).toBeNull();
    // The same file: nothing moved on.
    expect(notApplicableText(intl, 'previous', before, { lifecycle: 'active', sourceStatus: 'connected', file: file(1) })).toBeNull();
  });

  it('E1 names the speakers and what may still be true', () => {
    expect(notConfirmedText(intl, 'pause', ['Grill'])).toBe("Grill didn't confirm the pause. It may still be playing.");
    expect(notConfirmedText(intl, 'resume', ['Grill', 'Deck'])).toBe("Grill and Deck didn't confirm. Playback may still be paused.");
    expect(notConfirmedText(intl, 'next', [])).toBe("A speaker didn't confirm the change. The file may not have changed.");
    expect(notConfirmedText(intl, 'repeat', ['Grill'])).toBe("Grill didn't confirm the change. Repeat may not have changed.");
  });

  // Verifies: FR-PLAY-007 (File pause)
  it('QU-3 counts playing members as paused; QU-5, QU-6 ended texts', () => {
    const members = [{ status: 'playing' }, { status: 'playing' }, { status: 'offline' }] as const;
    expect(memberCountLine(intl, members, 'paused')).toBe('3 speakers: 2 paused, 1 offline.');
    expect(memberCountLine(intl, members)).toBe('3 speakers: 2 playing, 1 offline.');
    expect(endedText(intl, 'finished')).toBe('Playback finished.');
    expect(endedText(intl, 'file_error')).toBe('Playback ended because a file could not be read.');
    const failed = { lifecycle: 'active', sourceStatus: 'source_error', sourceDeadlineAt: null, file: file(1) } as const;
    expect(inferEndedReason(failed, 'ending', Date.now())).toBe('file_error');
    expect(inferEndedReason({ ...failed, file: undefined }, 'ending', Date.now())).toBe('ended');
  });
});
