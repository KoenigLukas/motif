import { describe, expect, it } from 'vitest';
import type { Monitoring } from '../../api';
import { normalizeNetworkError } from '../../errors';
import { createAppIntl } from '../../i18n';
import { linePath } from './MonitoringChart';
import { formatBytes } from '../../components/formatBytes';
import { axisEnd, formatMs, monitoringProblems, reachRuns, reachShare } from './monitoringText';

const intl = createAppIntl('en');
const FINE: Monitoring = {
  at: '2026-12-30T20:00:00Z',
  range: 'hour',
  server: { version: 'x', startedAt: '2026-12-30T10:00:00Z', memoryBytes: 5e7, openPages: 1 },
  requests: { count: 100, failed: 0, medianMs: 2, p95Ms: 20 },
  database: { reachable: true, answerMs: 1, sizeBytes: 1e7, connectionsInUse: 1, connectionsMax: 10 },
  playback: { engineReady: true, sessions: 0, playing: 0, bySource: [], songsStarted: 0, songsFailed: 0 },
  speakers: { total: 3, online: 3 },
  host: { cores: 4 },
  libraries: { total: 1, unavailable: 0 },
  history: false,
  series: [],
};
const said = (state: Partial<Monitoring>, failure: Parameters<typeof monitoringProblems>[2] = null) =>
  monitoringProblems(intl, { ...FINE, ...state }, failure).map((problem) => problem.text);

describe('system status in words', () => {
  // Verifies: FR-OPS-008
  it('has nothing to say while everything runs, also in a home without speakers', () => {
    expect(said({})).toEqual([]);
    expect(said({ speakers: { total: 0, online: 0 }, requests: { count: 0, failed: 0 } })).toEqual([]);
  });

  // Verifies: FR-OPS-008
  it('names the worst first and keeps the rest', () => {
    expect(
      said({
        playback: { ...FINE.playback, engineReady: false },
        speakers: { total: 3, online: 2 },
        requests: { count: 100, failed: 2, medianMs: 10, p95Ms: 4000 },
      }),
    ).toEqual([
      "Music from files can't be played right now.",
      "The server couldn't answer 2 requests in the last five minutes.",
      'One speaker is offline.',
      'The server is answering slowly.',
    ]);
    expect(said({ speakers: { total: 3, online: 0 } })).toEqual(['All speakers are offline.']);
    // A few slow answers after a quiet time are no trouble.
    expect(said({ requests: { count: 3, failed: 0, medianMs: 10, p95Ms: 4000 } })).toEqual([]);
  });

  // Verifies: FR-OPS-008
  it('warns of a machine that runs full or hot, and of a silent log store', () => {
    expect(said({ host: { diskUsedBytes: 90, diskTotalBytes: 100, memoryUsedBytes: 96, memoryTotalBytes: 100, temperatureCelsius: 83 }, logs: false })).toEqual([
      'The disk is nearly full.',
      'The machine has almost no free memory.',
      'The machine is hot and may slow down.',
      "The store with the logs isn't answering.",
    ]);
    expect(said({ host: { diskUsedBytes: 89, diskTotalBytes: 100 }, logs: true })).toEqual([]);
  });

  // Verifies: FR-OPS-008
  it('says only that the database is gone, since the counts come from it, and nothing old after a failed read', () => {
    const gone = { database: { reachable: false, connectionsInUse: 0, connectionsMax: 10 }, speakers: { total: 0, online: 0 } };
    expect(said(gone)).toEqual(["The database isn't answering."]);
    expect(said({ speakers: { total: 3, online: 2 } }, normalizeNetworkError(new TypeError('x')))).toEqual(["The server can't be reached."]);
  });
});

describe('numbers of the system status', () => {
  // Verifies: FR-OPS-008
  it('writes sizes and times short and ends an axis on a round number', () => {
    expect([formatBytes(intl, 48_400_000), formatBytes(intl, 1_250_000_000)]).toEqual(['48 MB', '1.3 GB']);
    expect([formatMs(intl, 0.42), formatMs(intl, 18.4), formatMs(intl, 1200)]).toEqual(['0.4 ms', '18 ms', '1.2 secs']);
    expect([0, 1, 1.1, 2.3, 48e6, 51].map(axisEnd)).toEqual([1, 1, 2, 2.5, 5e7, 100]);
  });

  // Verifies: FR-OPS-008
  it('joins the time a speaker was away and leaves out what was not measured', () => {
    const course = [null, null, 1, 1, 0.5, 0, 0, 1];
    expect(reachRuns(course).map((run) => `${run.reach} ${run.steps}`)).toEqual(['unknown 2', 'on 2', 'partly 1', 'off 2', 'on 1']);
    expect(reachShare(course)).toBeCloseTo(3.5 / 6);
    expect(reachShare([null])).toBeNull();
  });

  // Verifies: FR-OPS-008
  it('leaves a gap where nothing was measured', () => {
    expect(linePath([1, null, 2, 2, 0], 2, false)).toBe('M0.00 20.00h0M50.00 0.00h0L75.00 0.00L100.00 40.00');
  });
});
