import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ApiResult, StreamEventsOptions } from '../api';
import { normalizeHttpError, normalizeNetworkError } from '../errors/catalogue';
import {
  LIVE_TIMING,
  createLiveConnection,
  type LiveConnection,
  type LiveListener,
  type LiveOpenedInfo,
  type LiveStatus,
} from './connection';

type StreamResult = ApiResult<ReadableStream<Uint8Array>>;

interface ScriptedCall {
  readonly options: StreamEventsOptions;
  readonly at: number;
  resolve(result: StreamResult): void;
  reject(error: unknown): void;
}

interface FakeStream {
  readonly stream: ReadableStream<Uint8Array>;
  push(text: string): void;
  close(): void;
  fail(): void;
  readonly cancelled: () => boolean;
}

function fakeStream(): FakeStream {
  let controller!: ReadableStreamDefaultController<Uint8Array>;
  let cancelled = false;
  const encoder = new TextEncoder();
  const stream = new ReadableStream<Uint8Array>({
    start(c) {
      controller = c;
    },
    cancel() {
      cancelled = true;
    },
  });
  return {
    stream,
    push: (text) => controller.enqueue(encoder.encode(text)),
    close: () => controller.close(),
    fail: () => controller.error(new TypeError('network error')),
    cancelled: () => cancelled,
  };
}

function httpError(
  status: number,
  code: string,
  headers?: Record<string, string>,
): StreamResult {
  return {
    ok: false,
    error: normalizeHttpError({
      status,
      body: { error: { code, message: 'x' } },
      headers: headers ?? null,
    }),
  };
}

const NETWORK: StreamResult = { ok: false, error: normalizeNetworkError(new TypeError('fetch failed')) };
const SPEAKER_ID = '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b';
const speakerFrame = (id: number): string =>
  `id: ${id}\nevent: resource_changed\ndata: {"type":"resource_changed","resourceType":"speaker","resourceId":"${SPEAKER_ID}"}\n\n`;

class FakeDocument extends EventTarget {
  visibilityState: DocumentVisibilityState = 'visible';
  setVisibility(value: DocumentVisibilityState): void {
    this.visibilityState = value;
    this.dispatchEvent(new Event('visibilitychange'));
  }
}

function pageTransition(type: 'pageshow' | 'pagehide', persisted: boolean): Event {
  const event = new Event(type);
  Object.defineProperty(event, 'persisted', { value: persisted });
  return event;
}

interface Harness {
  readonly live: LiveConnection;
  readonly calls: ScriptedCall[];
  readonly statuses: LiveStatus[];
  readonly opened: LiveOpenedInfo[];
  readonly listener: Required<LiveListener>;
  readonly doc: FakeDocument;
  readonly win: EventTarget;
  readonly nav: { onLine: boolean };
  /** Resolves the latest call with a 200 stream and returns the stream. */
  openLatest(): Promise<FakeStream>;
  last(): ScriptedCall;
}

let random = 0.5;

function harness(): Harness {
  const calls: ScriptedCall[] = [];
  const statuses: LiveStatus[] = [];
  const opened: LiveOpenedInfo[] = [];
  const doc = new FakeDocument();
  const win = new EventTarget();
  const nav = { onLine: true };
  const api = {
    streamEvents: (options?: StreamEventsOptions): Promise<StreamResult> =>
      new Promise<StreamResult>((resolve, reject) => {
        calls.push({ options: options ?? {}, at: Date.now(), resolve, reject });
      }),
  };
  const live = createLiveConnection({
    api,
    random: () => random,
    document: doc,
    window: win,
    navigator: nav,
  });
  const listener: Required<LiveListener> = {
    onStatus: vi.fn((s: LiveStatus) => statuses.push(s)),
    onEvent: vi.fn(),
    onOpened: vi.fn((info: LiveOpenedInfo) => opened.push(info)),
    onSessionEnded: vi.fn(),
    onReadinessGate: vi.fn(),
  };
  live.subscribe(listener);
  const last = (): ScriptedCall => {
    const call = calls.at(-1);
    if (call === undefined) {
      throw new Error('no stream call');
    }
    return call;
  };
  return {
    live,
    calls,
    statuses,
    opened,
    listener,
    doc,
    win,
    nav,
    last,
    async openLatest() {
      const stream = fakeStream();
      last().resolve({ ok: true, data: stream.stream, status: 200 });
      await flush();
      return stream;
    },
  };
}

const flush = async (): Promise<void> => {
  await vi.advanceTimersByTimeAsync(0);
};

describe('createLiveConnection', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    random = 0.5;
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  // Verifies: CON-APP-002 (Online change pushed)
  // Verifies: FR-PLAY-010 (State follows another user's action: the event is delivered at once)
  it('opens after start, delivers parsed events and reports the first open as reload due (LU-1, LU-2)', async () => {
    const h = harness();
    expect(h.live.getStatus().state).toBe('closed');
    h.live.start();
    expect(h.live.getStatus().state).toBe('connecting');
    expect(h.calls).toHaveLength(1);
    expect(h.last().options.lastEventId).toBeUndefined();

    const stream = await h.openLatest();
    expect(h.live.getStatus()).toMatchObject({ state: 'open', noticeShown: false, lastFailure: null });
    expect(h.opened).toEqual([
      { firstOpen: true, afterNotice: false, afterVisibleRecovery: false, reloadDue: true },
    ]);

    stream.push(speakerFrame(1).slice(0, 20));
    await flush();
    expect(h.listener.onEvent).not.toHaveBeenCalled();
    stream.push(speakerFrame(1).slice(20));
    await flush();
    expect(h.listener.onEvent).toHaveBeenCalledWith({
      type: 'resource_changed',
      resourceType: 'speaker',
      resourceId: SPEAKER_ID,
      id: '1',
    });
    expect(h.live.getLastEventId()).toBe('1');
  });

  // Verifies: CON-APP-002 (E11 and Last-Event-ID including resync)
  it('ignores malformed frames but keeps their id, delivers resync, and sends the id on reopen', async () => {
    const h = harness();
    const setItem = vi.spyOn(Storage.prototype, 'setItem');
    h.live.start();
    const stream = await h.openLatest();
    stream.push('id: 5\ndata: {broken\n\n');
    stream.push('id: 6\nevent: resource_changed\ndata: {"type":"resource_changed"}\n\n');
    stream.push('id: 7\nevent: resync\ndata: {"type":"resync"}\n\n');
    stream.push('id: 8\ndata: {"type":"new_thing"}\n\n');
    await flush();
    expect(h.live.getStats()).toEqual({ deliveredEvents: 2, ignoredFrames: 2 });
    expect(h.listener.onEvent).toHaveBeenNthCalledWith(1, {
      type: 'resync',
      origin: 'missing_resource_type',
      id: '6',
    });
    expect(h.listener.onEvent).toHaveBeenNthCalledWith(2, { type: 'resync', origin: 'server', id: '7' });
    expect(h.live.getLastEventId()).toBe('8');

    stream.close();
    await flush();
    expect(h.live.getStatus().state).toBe('reconnecting');
    await vi.advanceTimersByTimeAsync(1_000);
    expect(h.calls).toHaveLength(2);
    expect(h.last().options.lastEventId).toBe('8');

    // S2: never in storage.
    expect(setItem).not.toHaveBeenCalled();
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
  });

  // Verifies: FR-PLAY-010 (T6: no notice for a blip under 5 s, LU-4, LU-7)
  it('shows no notice and asks for no reload when a dropped stream returns within 5 s', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    await vi.advanceTimersByTimeAsync(11_000); // stable: T2 reset
    stream.fail();
    await flush();
    expect(h.live.getStatus()).toMatchObject({
      state: 'reconnecting',
      noticeShown: false,
      lastFailure: { kind: 'stream_error' },
    });
    await vi.advanceTimersByTimeAsync(750); // T1 n=1 with random 0.5
    expect(h.calls).toHaveLength(2);
    await h.openLatest();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(h.statuses.some((s) => s.noticeShown)).toBe(false);
    expect(h.opened.at(-1)).toEqual({
      firstOpen: false,
      afterNotice: false,
      afterVisibleRecovery: false,
      reloadDue: false,
    });
  });

  // Verifies: FR-PLAY-010 (T6 notice flag kept during retries, cleared only by Open, LU-5, LU-7)
  it('sets the notice at lostAt + 5 s, keeps it through retries and clears it on Open', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    stream.close();
    await flush();
    const lostAt = Date.now();
    // Every attempt fails with a network error.
    for (let i = 0; i < 4; i += 1) {
      await vi.advanceTimersByTimeAsync(LIVE_TIMING.backoffCapMs);
      if (h.live.getStatus().state === 'connecting') {
        h.last().resolve(NETWORK);
        await flush();
      }
    }
    const firstNotice = h.statuses.find((s) => s.noticeShown);
    expect(firstNotice).toBeDefined();
    // Never switched off while retrying; waiting between attempts shows as Interrupted.
    const afterFirst = h.statuses.slice(h.statuses.indexOf(firstNotice!));
    expect(afterFirst.every((s) => s.noticeShown)).toBe(true);
    expect(afterFirst.some((s) => s.state === 'connecting')).toBe(true);
    expect(afterFirst.some((s) => s.state === 'interrupted')).toBe(true);
    expect(afterFirst.some((s) => s.state === 'reconnecting')).toBe(false);
    expect(Date.now() - lostAt).toBeGreaterThan(LIVE_TIMING.noticeMs);

    h.live.retry(); // no-op when an attempt is already in flight
    expect(h.live.getStatus().state).toBe('connecting');
    await h.openLatest();
    expect(h.live.getStatus()).toMatchObject({ state: 'open', noticeShown: false });
    expect(h.opened.at(-1)).toMatchObject({ afterNotice: true, reloadDue: true });
  });

  it('enters Interrupted exactly 5 s after the loss', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    random = 0.999; // keep attempts away from the threshold
    stream.close();
    await flush();
    await vi.advanceTimersByTimeAsync(LIVE_TIMING.noticeMs - 1);
    expect(h.live.getStatus().noticeShown).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    expect(h.live.getStatus().noticeShown).toBe(true);
  });

  // Verifies: CON-APP-002 (T1 equal-jitter backoff)
  it('waits min(30 s, 1 s x 2^(n-1)) with equal jitter between attempts', async () => {
    random = 0;
    const h = harness();
    h.live.start();
    h.last().resolve(NETWORK);
    await flush();
    const delays: number[] = [];
    for (let i = 0; i < 7; i += 1) {
      const before = Date.now();
      const count = h.calls.length;
      while (h.calls.length === count) {
        await vi.advanceTimersByTimeAsync(100);
      }
      delays.push(h.last().at - before);
      h.last().resolve(NETWORK);
      await flush();
    }
    expect(delays).toEqual([500, 1_000, 2_000, 4_000, 8_000, 15_000, 15_000]);
  });

  it('uses the full delay at the top of the jitter range', async () => {
    random = 0.99; // 500 + 0.99 * 500 = 995 ms
    const h = harness();
    h.live.start();
    h.last().resolve(NETWORK);
    await flush();
    await vi.advanceTimersByTimeAsync(994);
    expect(h.calls).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(h.calls).toHaveLength(2);
  });

  // Verifies: CON-APP-002 (T2 backoff reset only after 10 s Open)
  it('resets the attempt counter after 10 s Open, not after a shorter Open', async () => {
    random = 0;
    const h = harness();
    h.live.start();
    h.last().resolve(NETWORK);
    await flush();
    await vi.advanceTimersByTimeAsync(500); // n=1
    h.last().resolve(NETWORK);
    await flush();
    await vi.advanceTimersByTimeAsync(1_000); // n=2
    let stream = await h.openLatest();
    await vi.advanceTimersByTimeAsync(9_000);
    stream.close();
    await flush();
    let before = Date.now();
    await vi.advanceTimersByTimeAsync(1_999);
    expect(h.calls).toHaveLength(3);
    await vi.advanceTimersByTimeAsync(1); // n=3: 2 s
    expect(h.calls).toHaveLength(4);
    expect(h.last().at - before).toBe(2_000);

    stream = await h.openLatest();
    await vi.advanceTimersByTimeAsync(LIVE_TIMING.backoffResetMs);
    stream.close();
    await flush();
    before = Date.now();
    await vi.advanceTimersByTimeAsync(500); // n=1 again
    expect(h.calls).toHaveLength(5);
    expect(h.last().at - before).toBe(500);
  });

  // Verifies: NFR-SEC-001 (Authenticated session limit: T3 follows Retry-After, E4)
  it('waits at least Retry-After after a 429 rate_limited answer', async () => {
    const h = harness();
    h.live.start();
    h.last().resolve(httpError(429, 'rate_limited', { 'Retry-After': '20' }));
    await flush();
    expect(h.live.getStatus().lastFailure).toEqual({
      kind: 'rate_limited',
      status: 429,
      code: 'rate_limited',
      retryAfterSeconds: 20,
    });
    expect(h.live.getStatus().state).toBe('reconnecting');
    await vi.advanceTimersByTimeAsync(19_999);
    expect(h.calls).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(h.calls).toHaveLength(2);
  });

  // Verifies: CON-APP-002 (T4 connect timeout)
  it('aborts an attempt without headers after 10 s and reconnects with backoff', async () => {
    const h = harness();
    h.live.start();
    const signal = h.last().options.signal!;
    await vi.advanceTimersByTimeAsync(LIVE_TIMING.connectTimeoutMs - 1);
    expect(signal.aborted).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    expect(signal.aborted).toBe(true);
    expect(h.live.getStatus()).toMatchObject({
      state: 'interrupted', // lostAt was the first attempt, 10 s ago
      noticeShown: true,
      lastFailure: { kind: 'timeout' },
    });
    // A late answer of the aborted attempt is ignored.
    h.calls[0]!.resolve({ ok: true, data: fakeStream().stream, status: 200 });
    await flush();
    expect(h.live.getStatus().state).toBe('interrupted');
    await vi.advanceTimersByTimeAsync(1_000);
    expect(h.calls).toHaveLength(2);
  });

  // Verifies: CON-APP-002 (T5 watchdog, E9)
  it('keeps a stream alive on keep-alive comments and reconnects at once after 35 s of silence', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    for (let i = 0; i < 6; i += 1) {
      await vi.advanceTimersByTimeAsync(15_000);
      stream.push(': keep-alive\n\n');
      await flush();
    }
    expect(h.live.getStatus().state).toBe('open');
    expect(h.calls).toHaveLength(1);

    await vi.advanceTimersByTimeAsync(LIVE_TIMING.watchdogMs - LIVE_TIMING.watchdogTickMs);
    expect(h.calls).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(LIVE_TIMING.watchdogTickMs);
    expect(h.live.getStatus().lastFailure).toMatchObject({ kind: 'watchdog' });
    expect(h.calls).toHaveLength(2);
    expect(h.live.getStatus().state).toBe('connecting');
    expect(stream.cancelled()).toBe(true);
  });

  it('checks the watchdog at once when the tab becomes visible, on online and on pageshow', async () => {
    for (const trigger of ['visible', 'online', 'pageshow'] as const) {
      const h = harness();
      h.live.start();
      await h.openLatest();
      // Simulate a hidden tab whose ticker did not run (laptop sleep): move the clock only.
      vi.setSystemTime(Date.now() + 40_000);
      if (trigger === 'visible') {
        h.doc.setVisibility('hidden');
        h.doc.setVisibility('visible');
      } else if (trigger === 'online') {
        h.win.dispatchEvent(new Event('online'));
      } else {
        h.win.dispatchEvent(pageTransition('pageshow', true));
      }
      expect(h.live.getStatus().lastFailure).toMatchObject({ kind: 'watchdog' });
      expect(h.calls).toHaveLength(2);
      h.live.dispose();
    }
  });

  // Verifies: NFR-SEC-001 (Authenticated session limit: 429 too_many_streams without a retry storm, E3, LU-10)
  it('enters Refused on too_many_streams, shows the notice after 5 s and retries every 30 to 60 s while visible', async () => {
    const h = harness();
    h.live.start();
    h.last().resolve(httpError(429, 'too_many_streams', { 'Retry-After': '5' }));
    await flush();
    expect(h.live.getStatus()).toMatchObject({
      state: 'refused',
      noticeShown: false,
      lastFailure: { kind: 'too_many_streams', code: 'too_many_streams' },
    });
    await vi.advanceTimersByTimeAsync(LIVE_TIMING.noticeMs);
    expect(h.live.getStatus()).toMatchObject({ state: 'refused', noticeShown: true });
    await vi.advanceTimersByTimeAsync(45_000 - LIVE_TIMING.noticeMs - 1); // random 0.5 -> 45 s
    expect(h.calls).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(h.calls).toHaveLength(2);
    expect(h.live.getStatus()).toMatchObject({ state: 'connecting', noticeShown: true });

    // Refused again while hidden: no attempt until visible.
    h.last().resolve(httpError(429, 'too_many_streams'));
    await flush();
    h.doc.setVisibility('hidden');
    await vi.advanceTimersByTimeAsync(120_000);
    expect(h.calls).toHaveLength(2);
    h.doc.setVisibility('visible');
    expect(h.calls).toHaveLength(3);

    // Retry tries at once.
    h.last().resolve(httpError(429, 'too_many_streams'));
    await flush();
    h.live.retry();
    expect(h.calls).toHaveLength(4);
    await h.openLatest();
    expect(h.live.getStatus()).toMatchObject({ state: 'open', noticeShown: false });
  });

  it('does not retry a too_many_streams answer sooner than Retry-After (T3 over T7)', async () => {
    const h = harness();
    h.live.start();
    h.last().resolve(httpError(429, 'too_many_streams', { 'Retry-After': '90' }));
    await flush();
    await vi.advanceTimersByTimeAsync(89_999);
    expect(h.calls).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(h.calls).toHaveLength(2);
  });

  // Verifies: FR-APP-004 (Silent renewal: Refreshing, then the retried stream opens, LU-8)
  it('shows Refreshing while the client renews an access_expired answer and opens on the retried answer', async () => {
    const h = harness();
    h.live.start();
    h.last().options.onAccessExpired?.();
    expect(h.live.getStatus().state).toBe('refreshing');
    await h.openLatest();
    expect(h.calls).toHaveLength(1);
    expect(h.live.getStatus()).toMatchObject({ state: 'open', noticeShown: false });
  });

  // Verifies: FR-APP-002 (Exception: when the session ends, all sections are replaced by the sign-in screen, LU-9)
  it('closes and reports session end on 401 unauthenticated, forgetting Last-Event-ID', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    stream.push(speakerFrame(3));
    stream.close();
    await flush();
    await vi.advanceTimersByTimeAsync(1_000);
    h.last().resolve(httpError(401, 'unauthenticated'));
    await flush();
    expect(h.live.getStatus()).toMatchObject({ state: 'closed', noticeShown: false });
    expect(h.listener.onSessionEnded).toHaveBeenCalledWith({
      reason: 'unauthenticated',
      notifiedByApiClient: true,
    });
    expect(h.live.getLastEventId()).toBeUndefined();
    await vi.advanceTimersByTimeAsync(120_000);
    expect(h.calls).toHaveLength(2);
  });

  it('reports refresh_failed when the refresh was refused (LU-9)', async () => {
    const h = harness();
    h.live.start();
    h.last().options.onAccessExpired?.();
    h.last().resolve(httpError(401, 'unauthenticated'));
    await flush();
    expect(h.listener.onSessionEnded).toHaveBeenCalledWith({
      reason: 'refresh_failed',
      notifiedByApiClient: true,
    });
    expect(h.live.getStatus().state).toBe('closed');
  });

  // Verifies: CON-APP-002 (Stream ends with the session, E15)
  // Verifies: FR-AUTH-016 (End a lost device's session: the tab receives signed_out)
  it('closes on signed_out with no reconnect and reports the session end', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    stream.push(`${speakerFrame(4)}id: 5\nevent: signed_out\ndata: {"type":"signed_out"}\n\n${speakerFrame(6)}`);
    await flush();
    expect(h.listener.onEvent).toHaveBeenCalledTimes(1);
    expect(h.listener.onSessionEnded).toHaveBeenCalledWith({
      reason: 'signed_out',
      notifiedByApiClient: false,
    });
    expect(h.live.getStatus().state).toBe('closed');
    expect(h.live.getLastEventId()).toBeUndefined();
    expect(stream.cancelled()).toBe(true);
    await vi.advanceTimersByTimeAsync(120_000);
    expect(h.calls).toHaveLength(1);
  });

  // Verifies: CON-APP-002 (503 database_unavailable: readiness gate, LU-11, E5)
  it('closes for the readiness gate on 503 database_unavailable and keeps Last-Event-ID for the next start', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    stream.push(speakerFrame(9));
    stream.close();
    await flush();
    await vi.advanceTimersByTimeAsync(1_000);
    h.last().resolve(httpError(503, 'database_unavailable', { 'Retry-After': '3' }));
    await flush();
    expect(h.live.getStatus()).toMatchObject({ state: 'closed', noticeShown: false });
    expect(h.listener.onReadinessGate).toHaveBeenCalledWith({
      retryAfterSeconds: 3,
      notifiedByApiClient: true,
    });
    await vi.advanceTimersByTimeAsync(120_000);
    expect(h.calls).toHaveLength(2);

    h.live.start();
    expect(h.last().options.lastEventId).toBe('9');
    await h.openLatest();
    expect(h.opened.at(-1)).toMatchObject({ firstOpen: true, reloadDue: true });
  });

  it('keeps Last-Event-ID when the caller closes for the readiness gate, drops it on sign-out', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    stream.push(speakerFrame(11));
    await flush();
    h.live.close('readiness_gate');
    expect(h.live.getLastEventId()).toBe('11');
    h.live.start();
    expect(h.last().options.lastEventId).toBe('11');
    h.live.close('sign_out');
    expect(h.live.getLastEventId()).toBeUndefined();
  });

  // Verifies: FR-APP-013 (LU-19: the stream is aborted before logout is sent)
  it('aborts synchronously on close for sign-out and never reconnects', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    const signal = h.last().options.signal!;
    h.live.close('sign_out');
    expect(signal.aborted).toBe(true);
    expect(h.live.getStatus()).toMatchObject({ state: 'closed', noticeShown: false, lastFailure: null });
    await flush();
    expect(stream.cancelled()).toBe(true);
    await vi.advanceTimersByTimeAsync(120_000);
    expect(h.calls).toHaveLength(1);
    expect(h.listener.onSessionEnded).not.toHaveBeenCalled();
  });

  // Verifies: CON-APP-002 (offline and online, LU-15, E10)
  it('aborts on offline, waits for online, shows the notice after 5 s, and connects at once on online', async () => {
    const h = harness();
    h.live.start();
    await h.openLatest();
    const signal = h.last().options.signal!;
    h.nav.onLine = false;
    h.win.dispatchEvent(new Event('offline'));
    expect(signal.aborted).toBe(true);
    expect(h.live.getStatus()).toMatchObject({
      state: 'reconnecting',
      waitingForOnline: true,
      lastFailure: { kind: 'offline' },
    });
    await vi.advanceTimersByTimeAsync(LIVE_TIMING.noticeMs);
    expect(h.live.getStatus()).toMatchObject({ state: 'interrupted', noticeShown: true });
    await vi.advanceTimersByTimeAsync(300_000);
    expect(h.calls).toHaveLength(1);

    // Retry still makes one attempt while offline.
    h.live.retry();
    expect(h.calls).toHaveLength(2);
    h.last().resolve(NETWORK);
    await flush();
    await vi.advanceTimersByTimeAsync(300_000);
    expect(h.calls).toHaveLength(2);
    expect(h.live.getStatus().waitingForOnline).toBe(true);

    h.nav.onLine = true;
    h.win.dispatchEvent(new Event('online'));
    expect(h.calls).toHaveLength(3);
    await h.openLatest();
    expect(h.live.getStatus()).toMatchObject({ state: 'open', noticeShown: false, waitingForOnline: false });
  });

  // Verifies: NFR-SEC-001 (LU-14: a hidden tab keeps its stream and costs no requests)
  it('keeps the stream open while hidden and attempts at once when shown while not Open', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    h.doc.setVisibility('hidden');
    stream.push(speakerFrame(20));
    await flush();
    expect(h.live.getStatus().state).toBe('open');
    expect(h.listener.onEvent).toHaveBeenCalledTimes(1);
    expect(h.calls).toHaveLength(1);

    random = 0.999;
    stream.close();
    await flush();
    await vi.advanceTimersByTimeAsync(800); // n=1 delay is ~1 s
    expect(h.calls).toHaveLength(1);
    h.doc.setVisibility('visible');
    expect(h.calls).toHaveLength(2);
    await h.openLatest();
    expect(h.opened.at(-1)).toMatchObject({ afterVisibleRecovery: true, reloadDue: true });
  });

  // Verifies: CON-APP-002 (pagehide closes; pageshow persisted reopens with Last-Event-ID)
  it('closes on pagehide and reopens on a persisted pageshow', async () => {
    const h = harness();
    h.live.start();
    const stream = await h.openLatest();
    stream.push(speakerFrame(30));
    await flush();
    const signal = h.last().options.signal!;
    h.win.dispatchEvent(pageTransition('pagehide', true));
    expect(signal.aborted).toBe(true);
    expect(h.live.getStatus().state).toBe('closed');
    await vi.advanceTimersByTimeAsync(60_000);
    expect(h.calls).toHaveLength(1);

    h.win.dispatchEvent(pageTransition('pageshow', false));
    expect(h.calls).toHaveLength(1);
    h.win.dispatchEvent(pageTransition('pageshow', true));
    expect(h.calls).toHaveLength(2);
    expect(h.last().options.lastEventId).toBe('30');
    await h.openLatest();
    expect(h.opened.at(-1)).toMatchObject({ afterVisibleRecovery: true, reloadDue: true });
  });

  // Verifies: CON-APP-002 (E7 origin_rejected: no retry loop)
  it('stops automatic attempts after origin_rejected and still allows Retry', async () => {
    const h = harness();
    h.live.start();
    h.last().resolve(httpError(403, 'origin_rejected'));
    await flush();
    expect(h.live.getStatus()).toMatchObject({
      autoRetry: false,
      lastFailure: { kind: 'origin_rejected' },
    });
    await vi.advanceTimersByTimeAsync(300_000);
    h.doc.setVisibility('hidden');
    h.doc.setVisibility('visible');
    h.win.dispatchEvent(new Event('online'));
    expect(h.calls).toHaveLength(1);
    h.live.retry();
    expect(h.calls).toHaveLength(2);
  });

  // Verifies: CON-APP-002 (E6 server fault and undeclared answers reconnect with T1)
  it('reconnects with backoff after 500 internal_error and an undeclared 404', async () => {
    const h = harness();
    h.live.start();
    h.last().resolve(httpError(500, 'internal_error'));
    await flush();
    expect(h.live.getStatus().lastFailure).toMatchObject({ kind: 'server_error', status: 500 });
    await vi.advanceTimersByTimeAsync(750);
    expect(h.calls).toHaveLength(2);
    h.last().resolve(httpError(404, 'not_found'));
    await flush();
    expect(h.live.getStatus().lastFailure).toMatchObject({ kind: 'unexpected_status', status: 404 });
    await vi.advanceTimersByTimeAsync(1_500);
    expect(h.calls).toHaveLength(3);
  });

  it('treats a rejected stream call as a network failure and a first failed open sets lostAt at start', async () => {
    const h = harness();
    h.live.start();
    h.last().reject(new TypeError('boom'));
    await flush();
    expect(h.live.getStatus().lastFailure).toMatchObject({ kind: 'network' });
    await vi.advanceTimersByTimeAsync(LIVE_TIMING.noticeMs);
    expect(h.live.getStatus().noticeShown).toBe(true);
  });

  it('ignores retry while Closed, Connecting or Open, and start while running', async () => {
    const h = harness();
    h.live.retry();
    expect(h.calls).toHaveLength(0);
    h.live.start();
    h.live.start();
    h.live.retry();
    expect(h.calls).toHaveLength(1);
    await h.openLatest();
    h.live.retry();
    expect(h.calls).toHaveLength(1);
  });
});
