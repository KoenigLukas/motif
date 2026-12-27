import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MessagePlaceProvider, ToastProvider } from '../components';
import type { LiveConnection, LiveFailureKind, LiveListener, LiveStatus } from '../live';
import { failures } from '../test/mockApp';
import { LiveConnectionNotice, noticeViewFor } from './LiveConnectionNotice';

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

afterEach(cleanup);

/** A connection whose status the test sets. */
function heldConnection() {
  let now = status(null, { state: 'open', noticeShown: false });
  const listeners = new Set<LiveListener>();
  const retry = vi.fn();
  const connection = {
    retry,
    getStatus: () => now,
    subscribe: (listener: LiveListener) => {
      listeners.add(listener);
      return () => void listeners.delete(listener);
    },
  } as unknown as LiveConnection;
  const turn = (next: LiveStatus) =>
    act(() => {
      now = next;
      listeners.forEach((listener) => listener.onStatus?.(next));
    });
  render(
    <ToastProvider>
      <MessagePlaceProvider value="row">
        <LiveConnectionNotice connection={connection} />
      </MessagePlaceProvider>
    </ToastProvider>,
  );
  return { turn, retry };
}

describe('The message of a lost connection (live-updates.md section 7, D-277)', () => {
  const OPEN = status(null, { state: 'open', noticeShown: false });

  // Verifies: CON-APP-002, NFR-APP-001
  it('stands in the row of messages with Retry, and says when live updates are back', async () => {
    const user = userEvent.setup();
    const { turn, retry } = heldConnection();
    expect(failures()).toHaveLength(0);
    turn(status('network'));
    expect(failures()).toHaveLength(1);
    expect(failures()[0]).toHaveTextContent("Can't reach the motif server.What you see may be out of date.");
    const button = within(failures()[0]!).getByRole('button', { name: 'Retry' });
    await user.click(button);
    expect(retry).toHaveBeenCalledTimes(1);
    turn(status('network', { state: 'connecting' }));
    await user.click(within(failures()[0]!).getByRole('button', { name: /Retry/ }));
    expect(retry).toHaveBeenCalledTimes(1);
    turn(OPEN);
    expect(failures()).toHaveLength(0);
    expect(screen.getByRole('status')).toHaveTextContent('Live updates are back.');
  });

  // Verifies: CON-APP-002, NFR-APP-002
  it('stays closed until the connection was back', async () => {
    const user = userEvent.setup();
    const { turn } = heldConnection();
    turn(status('network'));
    await user.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    turn(status('watchdog', { state: 'reconnecting' }));
    expect(failures()).toHaveLength(0);
    turn(OPEN);
    turn(status('network'));
    expect(failures()).toHaveLength(1);
  });

  // Verifies: NFR-APP-001
  it.each([
    ['too_many_streams', null, 'motif is open in too many tabs.', true],
    ['rate_limited', 'rate_limited', 'The server is busy. Live updates are paused.', true],
    ['server_error', 'internal_error', 'The server had a problem. Live updates are paused.', true],
    ['offline', null, 'This device is offline. What you see may be out of date.', true],
    ['origin_rejected', 'origin_rejected', "This page was opened from an address the server doesn't accept.", false],
  ] as const)('has its own words for %s', (kind, code, text, hasRetry) => {
    const { turn } = heldConnection();
    turn(status(kind, { code }));
    expect(failures()[0]).toHaveTextContent(text);
    expect(screen.queryAllByRole('button', { name: 'Retry' })).toHaveLength(hasRetry ? 1 : 0);
  });
});
