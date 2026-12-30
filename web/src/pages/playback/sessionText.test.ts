import { describe, expect, it } from 'vitest';
import type { SessionFile } from '../../api';
import { createAppIntl } from '../../i18n';
import {
  countdownText,
  endedReasonOf,
  endedByItself,
  endedText,
  inferEndedReason,
  memberCountLine,
  playSheetPath,
  reconnectText,
  sessionStateLabel,
  sessionTrack,
  skippedLines,
  startedLine,
  trackLine,
} from './sessionText';

const intl = createAppIntl('en');
const status = (...statuses: string[]) => statuses.map((value) => ({ status: value as 'playing' }));

describe('C5.6 session view texts', () => {
  // Verifies: FR-PLAY-007 (Song of a phone), FR-APP-016
  it('reads the song of a file and of a phone, with what there is of title and artist', () => {
    const file = { currentFileName: 'paper-moons.flac', currentTitle: 'Paper Moons', currentArtist: 'Test Ensemble' } as SessionFile;
    const line = (session: Parameters<typeof sessionTrack>[0]) => {
      const track = sessionTrack(session);
      return track && trackLine(track);
    };
    expect(line({ file })).toBe('Paper Moons · Test Ensemble');
    expect(line({ file: { currentFileName: 'paper-moons.flac' } as SessionFile })).toBe('paper-moons.flac');
    expect(line({ bluetoothTrack: { title: 'Glass Harbour', artist: 'Mock Duo' } })).toBe('Glass Harbour · Mock Duo');
    expect(line({ bluetoothTrack: { title: 'Glass Harbour' } })).toBe('Glass Harbour');
    expect(line({ spotifyTrack: { title: 'Paper Lanterns', artist: 'The Invented Tides' } })).toBe(
      'Paper Lanterns · The Invented Tides',
    );
    expect(line({ bluetoothTrack: { artist: 'Mock Duo' } })).toBe('Mock Duo');
    expect(line({ bluetoothTrack: {} })).toBeNull();
    expect(line({})).toBeNull();
  });

  // Verifies: FR-PLAY-007 (Phone reconnect)
  it('PB-2 labels every lifecycle and source status, never more than the server said', () => {
    expect(sessionStateLabel(intl, { lifecycle: 'starting', sourceStatus: 'waiting' })).toBe('Starting');
    expect(sessionStateLabel(intl, { lifecycle: 'active', sourceStatus: 'waiting' })).toBe('Waiting for a phone');
    expect(sessionStateLabel(intl, { lifecycle: 'active', sourceStatus: 'connected' })).toBe('Playing');
    expect(sessionStateLabel(intl, { lifecycle: 'active', sourceStatus: 'paused' })).toBe('Paused');
    expect(sessionStateLabel(intl, { lifecycle: 'active', sourceStatus: 'reconnect_wait' })).toBe(
      'Phone disconnected',
    );
    expect(sessionStateLabel(intl, { lifecycle: 'active', sourceStatus: 'source_error' })).toBe('Source failed');
    expect(sessionStateLabel(intl, { lifecycle: 'stopping', sourceStatus: 'connected' })).toBe('Stopping');
    expect(sessionStateLabel(intl, { lifecycle: 'ending', sourceStatus: 'connected' })).toBe('Ending');
    const now = Date.parse('2026-11-22T14:00:00Z');
    const waiting = (kind: 'bluetooth' | 'file', sourceDeadlineAt: string | null) =>
      reconnectText(intl, { source: { kind, displayName: 'Kitchen' }, sourceDeadlineAt }, now);
    expect(waiting('bluetooth', '2026-11-22T14:00:48Z')).toBe('Phone disconnected. It can reconnect for 0:48.');
    expect(waiting('bluetooth', null)).toBe('Phone disconnected.');
    expect(waiting('file', '2026-11-22T14:09:57Z')).toBe(
      'The music is not reachable right now. Playback goes on by itself when it is back, and waits 9:57 longer.',
    );
    expect(waiting('file', null)).toBe('The music is not reachable right now. Playback goes on by itself when it is back.');
  });

  it('PB-10 counts playing and offline members and names the rest', () => {
    expect(memberCountLine(intl, status('playing', 'playing', 'offline'))).toBe('3 speakers: 2 playing, 1 offline.');
    expect(memberCountLine(intl, status('playing', 'recovering'))).toBe('2 speakers: 1 playing, 1 in another state.');
    expect(memberCountLine(intl, status('starting', 'starting'))).toBe('2 speakers: 2 starting.');
    expect(memberCountLine(intl, status('stopping', 'stop_unconfirmed'))).toBe(
      '2 speakers: 1 stopping, 1 not confirmed to have stopped.',
    );
    expect(
      memberCountLine(intl, 
        status('playing', 'starting', 'offline', 'recovering', 'output_fault', 'stopping', 'stop_unconfirmed', 'x'),
      ),
    ).toBe('8 speakers: 1 playing, 1 offline, 6 in another state.');
    expect(memberCountLine(intl, status('playing'))).toBe('1 speaker: 1 playing.');
  });

  // Verifies: FR-PLAY-006 (Some members offline)
  it('PB-12 names skipped speakers and counts the unknown ones', () => {
    const names = new Map([
      ['a', 'Porch'],
      ['b', 'Grill'],
    ]);
    expect(skippedLines(intl, ['a'], names)).toEqual([
      "Not playing: Porch was offline when playback started. It won't join later.",
    ]);
    expect(skippedLines(intl, ['a', 'b', 'z'], names)).toEqual([
      "Not playing: Porch and Grill were offline when playback started. They won't join later.",
      "Not playing: 1 other speaker was offline when playback started. It won't join later.",
    ]);
    expect(skippedLines(intl, ['y', 'z'], names)).toEqual([
      "Not playing: 2 other speakers were offline when playback started. They won't join later.",
    ]);
    expect(skippedLines(intl, [], names)).toEqual([]);
  });

  it('SP-16 counts down to the deadline and gives no time on clock skew', () => {
    const now = Date.parse('2026-11-22T14:30:15Z');
    expect(countdownText(intl, '2026-11-22T14:32:00Z', now, now)).toMatch(
      /^Time left to connect: 1:45 \(until \d\d:\d\d\)\.$/,
    );
    expect(countdownText(intl, '2026-11-22T14:32:00Z', Date.parse('2026-11-22T14:32:01Z'), now)).toBe(
      'Time is up. Waiting for the server to end the playback.',
    );
    expect(countdownText(intl, '2026-11-22T14:00:00Z', now, now)).toBeNull();
    expect(countdownText(intl, '2026-11-22T15:00:00Z', now, now)).toBeNull();
    expect(countdownText(intl, null, now, now)).toBeNull();
  });

  it('PB-16, E18 infer the ended text only from what the last read proved', () => {
    const now = Date.parse('2026-11-22T14:33:00Z');
    const waiting = { lifecycle: 'active', sourceStatus: 'waiting', sourceDeadlineAt: '2026-11-22T14:32:00Z' } as const;
    expect(inferEndedReason(waiting, 'not_found', now)).toBe('deadline');
    expect(inferEndedReason(waiting, 'not_found', Date.parse('2026-11-22T14:31:00Z'))).toBe('gone');
    expect(
      inferEndedReason({ lifecycle: 'stopping', sourceStatus: 'connected', sourceDeadlineAt: null }, 'not_found', now),
    ).toBe('stopped');
    expect(
      inferEndedReason({ lifecycle: 'active', sourceStatus: 'connected', sourceDeadlineAt: null }, 'ending', now),
    ).toBe('ended');
    expect(endedText(intl, 'deadline')).toBe('No phone connected in time, so playback ended.');
    expect(endedText(intl, 'stopped')).toBe('Playback was stopped.');
    expect(endedText(intl, 'ended')).toBe('This playback has already ended.');
    expect(endedText(intl, 'gone')).toBe('This playback has ended or is no longer available to you.');
    // A Spotify session that stayed paused for its 10 minutes (FR-AUDIO-004): read or inferred.
    const paused = {
      lifecycle: 'active',
      sourceStatus: 'paused',
      sourceDeadlineAt: '2026-11-22T14:29:00Z',
      source: { kind: 'spotify', displayName: 'Deck' },
    } as const;
    expect(inferEndedReason(paused, 'not_found', now)).toBe('pause_expired');
    expect(endedReasonOf('wait_expired', { kind: 'spotify', displayName: 'Deck' })).toBe('pause_expired');
    expect(endedReasonOf('wait_expired', { kind: 'bluetooth', displayName: 'Deck' })).toBe('deadline');
  });

  // Verifies: FR-AUDIO-017 (Natural end)
  it('QU-6 the last song was over only for a connected file session, repeat off, at its known end', () => {
    const file = {
      queueRevision: 1,
      currentPosition: 2,
      itemCount: 3,
      currentFileName: 'A.mp3',
      repeatMode: 'off',
      shuffle: false,
      mediaPositionMs: 1_000,
      mediaDurationMs: 10_000,
    } as const;
    const session = {
      lifecycle: 'active',
      sourceStatus: 'connected',
      source: { kind: 'file', displayName: 'A' },
      file,
    } as const;
    const at = 50_000;
    expect(endedByItself({ session, at }, at + 9_000)).toBe(true);
    expect(endedByItself({ session, at }, at + 7_000)).toBe(true);
    expect(endedByItself({ session, at }, at + 6_999)).toBe(false);
    expect(endedByItself(null, at)).toBe(false);
    const late = at + 60_000;
    expect(endedByItself({ session: { ...session, sourceStatus: 'paused' }, at }, late)).toBe(false);
    expect(endedByItself({ session: { ...session, source: { kind: 'bluetooth', displayName: 'A' } }, at }, late)).toBe(false);
    expect(endedByItself({ session: { ...session, file: undefined }, at }, late)).toBe(false);
    for (const change of [
      { repeatMode: 'all' },
      { repeatMode: 'one' },
      { currentPosition: 1 },
      { mediaDurationMs: undefined },
      { mediaPositionMs: null },
    ] as const) {
      expect(endedByItself({ session: { ...session, file: { ...file, ...change } }, at }, late)).toBe(false);
    }
  });

  it('PB-8 names the starter and PB-16 opens the play sheet of the origin', () => {
    expect(startedLine(intl, { startedBy: { id: 'u', username: 'anna' }, startedAt: '2026-11-22T14:05:00Z' })).toMatch(
      /^anna, since \d\d:05$/,
    );
    expect(startedLine(intl, { startedBy: null, startedAt: '2026-11-22T14:05:00Z' })).toMatch(/^Since \d\d:05$/);
    expect(playSheetPath({ kind: 'speaker', id: 's' })).toBe('/speakers/s/play');
    expect(playSheetPath({ kind: 'room', id: 'r' })).toBe('/rooms/r/play');
    expect(playSheetPath({ kind: 'speakerGroup', id: 'g' })).toBe('/speaker-groups/g/play');
  });
});
