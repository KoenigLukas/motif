import { describe, expect, it } from 'vitest';
import type { LiveFailureKind, LiveStatus } from '../live';
import { noticeViewFor } from './LiveConnectionNotice';

function status(
  kind: LiveFailureKind | null,
  overrides: Partial<LiveStatus> & { code?: string | null } = {},
): LiveStatus {
  const { code = null, ...rest } = overrides;
  return {
    state: 'interrupted',
    noticeShown: true,
    lastFailure: kind === null ? null : { kind, status: null, code },
    waitingForOnline: false,
    autoRetry: kind !== 'origin_rejected',
    ...rest,
  };
}

describe('noticeViewFor (live-updates.md E3 to E10)', () => {
  // Verifies: NFR-APP-001 (Language audit: each failure gets its own notice text)
  it.each([
    ['too_many_streams', null, { state: 'tooManyTabs' }],
    ['rate_limited', 'rate_limited', { state: 'interrupted', kind: 'rateLimited' }],
    ['server_error', 'internal_error', { state: 'interrupted', kind: 'serverError' }],
    // A 5xx without a catalogue code is E8, not E6.
    ['server_error', null, { state: 'interrupted', kind: 'network' }],
    ['origin_rejected', 'origin_rejected', { state: 'interfaceDefect' }],
    ['network', null, { state: 'interrupted', kind: 'network' }],
    ['timeout', null, { state: 'interrupted', kind: 'network' }],
    ['clean_close', null, { state: 'interrupted', kind: 'network' }],
    ['stream_error', null, { state: 'interrupted', kind: 'network' }],
    ['unexpected_status', null, { state: 'interrupted', kind: 'network' }],
    ['watchdog', null, { state: 'interrupted', kind: 'watchdog' }],
    ['offline', null, { state: 'interrupted', kind: 'offline' }],
  ] as const)('maps %s (code %s)', (kind, code, expected) => {
    expect(noticeViewFor(status(kind, { code }))).toEqual(expected);
  });

  // Verifies: CON-APP-002 (E7: no Retry after origin_rejected, also when the device goes offline)
  it('keeps the interface-defect text after origin_rejected when an offline failure follows', () => {
    expect(
      noticeViewFor(status('offline', { autoRetry: false, waitingForOnline: true })),
    ).toEqual({ state: 'interfaceDefect' });
  });

  it('is hidden until the notice flag is set and says offline while waiting for online (E10)', () => {
    expect(noticeViewFor(status('rate_limited', { noticeShown: false }))).toEqual({
      state: 'hidden',
    });
    expect(
      noticeViewFor(status('rate_limited', { code: 'rate_limited', waitingForOnline: true })),
    ).toEqual({ state: 'interrupted', kind: 'offline' });
  });
});
