import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { noteServerTime, serverNow } from './serverClock';

const NOON = Date.parse('2026-12-28T12:00:00Z');
const answeredAt = (time: number): Response => new Response(null, { headers: { Date: new Date(time).toUTCString() } });

beforeEach(() => {
  vi.useFakeTimers({ now: NOON });
});
afterEach(() => {
  noteServerTime(answeredAt(Date.now()), Date.now());
  vi.useRealTimers();
});

describe('the clock of the server', () => {
  // Verifies: FR-AUDIO-002 (a device with a wrong clock)
  it('is an hour behind a device that is an hour ahead', () => {
    noteServerTime(answeredAt(NOON - 3_600_000), NOON - 40);
    expect(Math.abs(serverNow() - (NOON - 3_600_000))).toBeLessThan(1000);
    vi.advanceTimersByTime(5000);
    expect(Math.abs(serverNow() - (NOON - 3_595_000))).toBeLessThan(1000);
  });

  // Verifies: FR-AUDIO-002
  it('stays the clock of the device while an answer does not prove another', () => {
    // Whole seconds, a slow answer, and one without the header.
    noteServerTime(answeredAt(NOON - 900), NOON - 40);
    noteServerTime(answeredAt(NOON - 4000), NOON - 6000);
    noteServerTime(new Response(null), NOON);
    expect(serverNow()).toBe(NOON);
  });

  // Verifies: FR-AUDIO-002
  it('comes back once the clock of the device was corrected', () => {
    noteServerTime(answeredAt(NOON + 120_000), NOON - 40);
    expect(serverNow()).toBeGreaterThan(NOON + 119_000);
    vi.setSystemTime(NOON + 120_000);
    noteServerTime(answeredAt(NOON + 120_000), NOON + 119_960);
    expect(serverNow()).toBe(NOON + 120_000);
  });
});
