import { describe, expect, it } from 'vitest';
import type { LogEntry } from '../../api';
import { barPath } from './MonitoringChart';
import { foldRepeats, logsHref, splitAtMatches, readLogQuery, worstSources } from './logText';

const line = (n: number, more: Partial<LogEntry> = {}): LogEntry => ({ cursor: `c${n}`, at: `t${n}`, source: 'server', level: 'info', text: `line ${n}`, ...more });

describe('log lines', () => {
  // Verifies: FR-OPS-008
  it('counts the same line in a row and keeps its newest time', () => {
    const again = { text: 'again' };
    const rows = foldRepeats([line(4, again), line(3, again), line(2), line(1, again), line(0, { ...again, source: 'audio' })]);
    expect(rows.map((row) => [row.line.at, row.count])).toEqual([['t4', 2], ['t2', 1], ['t1', 1], ['t0', 1]]);
  });

  // Verifies: FR-OPS-008
  it('marks the searched words, also those with signs of a pattern', () => {
    expect(splitAtMatches('Room (a) of ROOMS', 'room (a').filter((part) => part.isMatch).map((part) => part.text)).toEqual(['Room', '(a', 'ROOM']);
    expect(splitAtMatches('as it is', '')).toEqual([{ text: 'as it is', isMatch: false }]);
  });
});

describe('the address and the counts of the logs', () => {
  // Verifies: FR-OPS-008
  it('takes a link back as it was made and ignores what it does not know', () => {
    const query = { range: 'week', level: 'error', speakerId: 's1', search: 'a & b' } as const;
    expect(readLogQuery(new URL(logsHref(query), 'https://motif.test').searchParams)).toEqual(query);
    expect(readLogQuery(new URLSearchParams('range=year&level=loud&source=cat'))).toEqual({ range: 'day', level: 'info' });
  });

  // Verifies: FR-OPS-008
  it('names who wrote the most errors first, and draws nothing where nothing was', () => {
    const counts = { available: true, from: '', stepSeconds: 60, items: [
      { source: 'audio' as const, warnings: [5, 4], errors: [0, 0] },
      { source: 'speaker' as const, speakerId: 's1', warnings: [0, 0], errors: [0, 2] },
    ] };
    expect(worstSources(counts)).toEqual([{ source: 'speaker', speakerId: 's1', warnings: 0, errors: 2 }, { source: 'audio', warnings: 9, errors: 0 }]);
    expect(barPath([0, 2], [], 4)).toBe('M57.50 40.00v-20.00h35.00V40.00z');
  });
});
