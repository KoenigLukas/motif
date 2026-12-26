import type { MotifApiClient } from '../api/client';
import type { NormalizedApiError } from '../errors/catalogue';
import { decodeChangeEvent, type LiveEvent } from './changeEvent';
import { createSseParser, type SseFrame } from './sseParser';

/**
 * Framework-free manager of the tab's one event stream (CD2, web/design/flows/live-updates.md
 * sections 1 to 4). It owns the lifecycle state, the notice flag, backoff, the watchdog and
 * the in-memory Last-Event-ID. It never reads views itself: subscribers get the facts
 * (opened, events, session end, readiness gate) and decide (C2.5 scheduler, C2.6 wiring).
 */

/** Timing constants T1 to T7 (live-updates.md section 2). */
export const LIVE_TIMING = {
  /** T1: base and cap of the equal-jitter reconnect delay. */
  backoffBaseMs: 1_000,
  backoffCapMs: 30_000,
  /** T2: the attempt counter resets after this long Open. */
  backoffResetMs: 10_000,
  /** T4: time allowed until the response headers. */
  connectTimeoutMs: 10_000,
  /** T5: silence that counts as lost, checked every watchdogTickMs. */
  watchdogMs: 35_000,
  watchdogTickMs: 5_000,
  /** T6: the notice flag is set this long after lostAt. */
  noticeMs: 5_000,
  /** T7: too_many_streams retry interval (random in this range). */
  refusedRetryMinMs: 30_000,
  refusedRetryMaxMs: 60_000,
} as const;

export type LiveState =
  | 'closed'
  | 'connecting'
  | 'open'
  | 'reconnecting'
  | 'interrupted'
  | 'refreshing'
  | 'refused';

/**
 * Why the stream is not open, for the notice text and its Details line (E3, E4, E6 to E10).
 * network, timeout (T4), clean_close and stream_error share the E8 text; watchdog is E9,
 * offline E10, too_many_streams E3, rate_limited E4, server_error E6, origin_rejected E7.
 * unexpected_status is an undeclared answer (contract gaps Q5 to Q7) and is shown like E8.
 */
export type LiveFailureKind =
  | 'network'
  | 'timeout'
  | 'clean_close'
  | 'stream_error'
  | 'watchdog'
  | 'offline'
  | 'too_many_streams'
  | 'rate_limited'
  | 'server_error'
  | 'origin_rejected'
  | 'unexpected_status';

export interface LiveFailure {
  readonly kind: LiveFailureKind;
  readonly status: number | null;
  readonly code: string | null;
  readonly retryAfterSeconds?: number;
}

export interface LiveStatus {
  readonly state: LiveState;
  /** The connection status notice flag (T6); separate from state. */
  readonly noticeShown: boolean;
  /** The last failure since the stream was last Open; null while Open or Closed. */
  readonly lastFailure: LiveFailure | null;
  /** True while no automatic attempt is made until the `online` event (E10). */
  readonly waitingForOnline: boolean;
  /** False after origin_rejected (E7): no retry loop, the notice offers no Retry. */
  readonly autoRetry: boolean;
}

/** Facts about an `Open` for the re-read scheduler (LU-2, LU-6, LU-7, section 4). */
export interface LiveOpenedInfo {
  /** The first Open since start(): views read before it are re-read once (LU-2). */
  readonly firstOpen: boolean;
  /** The notice had been shown before this Open (LU-6, LU-7). */
  readonly afterNotice: boolean;
  /** The attempt was made because the tab became visible or was restored (section 4). */
  readonly afterVisibleRecovery: boolean;
  /** Any of the three above: a one-time reload of the on-screen views is due. */
  readonly reloadDue: boolean;
}

export type LiveSessionEndReason = 'signed_out' | 'unauthenticated' | 'refresh_failed';

export interface LiveSessionEndInfo {
  readonly reason: LiveSessionEndReason;
  /** True when the API client's onSessionEnded has already been called for this end. */
  readonly notifiedByApiClient: boolean;
}

export interface LiveReadinessGateInfo {
  readonly retryAfterSeconds?: number;
  /** Always true: the API client's onDatabaseUnavailable has already been called. */
  readonly notifiedByApiClient: true;
}

export interface LiveListener {
  readonly onStatus?: (status: LiveStatus) => void;
  /** Each understood frame except signed_out (which ends the session instead). */
  readonly onEvent?: (event: Exclude<LiveEvent, { type: 'signed_out' }>) => void;
  readonly onOpened?: (info: LiveOpenedInfo) => void;
  readonly onSessionEnded?: (info: LiveSessionEndInfo) => void;
  readonly onReadinessGate?: (info: LiveReadinessGateInfo) => void;
}

/** Why the caller closes the stream; only readiness_gate keeps the Last-Event-ID. */
export type LiveCloseReason = 'sign_out' | 'session_end' | 'readiness_gate' | 'account_deleted';

type TimerHandle = unknown;

export interface LiveTimers {
  setTimeout(callback: () => void, ms: number): TimerHandle;
  clearTimeout(handle: TimerHandle): void;
  setInterval(callback: () => void, ms: number): TimerHandle;
  clearInterval(handle: TimerHandle): void;
}

interface EventTargetLike {
  addEventListener(type: string, listener: (event: Event) => void): void;
  removeEventListener(type: string, listener: (event: Event) => void): void;
}

export interface LiveDocumentLike extends EventTargetLike {
  readonly visibilityState: DocumentVisibilityState;
}

export interface LiveConnectionOptions {
  readonly api: Pick<MotifApiClient, 'streamEvents'>;
  readonly now?: () => number;
  readonly timers?: LiveTimers;
  /** Returns a value in [0, 1), as Math.random. */
  readonly random?: () => number;
  /** null disables the hook; undefined uses the global. */
  readonly document?: LiveDocumentLike | null;
  readonly window?: EventTargetLike | null;
  readonly navigator?: { readonly onLine: boolean } | null;
}

export interface LiveStats {
  readonly deliveredEvents: number;
  /** Frames ignored under E11 (their id still counts as seen). */
  readonly ignoredFrames: number;
}

export interface LiveConnection {
  /** Closed to Connecting, after getMe or login succeeded (LU-1) or the gate cleared. */
  start(): void;
  /** Aborts synchronously, so sign-out can send logout right after (LU-19). */
  close(reason: LiveCloseReason): void;
  /** One attempt now (LU-6), also while offline; no-op while Closed, Connecting or Open. */
  retry(): void;
  subscribe(listener: LiveListener): () => void;
  getStatus(): LiveStatus;
  /** In memory only (S2): never written to storage, URL or history. */
  getLastEventId(): string | undefined;
  getStats(): LiveStats;
  /** Closes and removes the document and window hooks. */
  dispose(): void;
}

const defaultTimers: LiveTimers = {
  setTimeout: (callback, ms) => globalThis.setTimeout(callback, ms),
  clearTimeout: (handle) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>),
  setInterval: (callback, ms) => globalThis.setInterval(callback, ms),
  clearInterval: (handle) => globalThis.clearInterval(handle as ReturnType<typeof setInterval>),
};

function reportListenerError(error: unknown): void {
  if (typeof globalThis.reportError === 'function') {
    globalThis.reportError(error);
  } else {
    console.error(error);
  }
}

export function createLiveConnection(options: LiveConnectionOptions): LiveConnection {
  const api = options.api;
  const now = options.now ?? (() => Date.now());
  const timers = options.timers ?? defaultTimers;
  const random = options.random ?? Math.random;
  const doc = options.document === undefined ? (globalThis.document ?? null) : options.document;
  const win =
    options.window === undefined
      ? ((globalThis.window as EventTargetLike | undefined) ?? null)
      : options.window;
  const nav =
    options.navigator === undefined ? (globalThis.navigator ?? null) : options.navigator;

  const listeners = new Set<LiveListener>();

  let state: LiveState = 'closed';
  let noticeShown = false;
  let lastFailure: LiveFailure | null = null;
  let waitingForOnline = false;
  let haltAuto = false;
  let status: LiveStatus = snapshot();

  let lastEventId: string | undefined;
  let lostAt: number | null = null;
  let lastByteAt = 0;
  let attempts = 0;
  let generation = 0;
  let controller: AbortController | null = null;
  let reader: ReadableStreamDefaultReader<Uint8Array> | null = null;
  let openedOnce = false;
  let pendingVisibleRecovery = false;
  let refusedRetryDue = false;
  let suspendedByPagehide = false;
  let disposed = false;
  let deliveredEvents = 0;
  let ignoredFrames = 0;

  let noticeTimer: TimerHandle | null = null;
  let backoffTimer: TimerHandle | null = null;
  let connectTimer: TimerHandle | null = null;
  let stableTimer: TimerHandle | null = null;
  let refusedTimer: TimerHandle | null = null;
  let watchdogInterval: TimerHandle | null = null;

  function snapshot(): LiveStatus {
    return { state, noticeShown, lastFailure, waitingForOnline, autoRetry: !haltAuto };
  }

  function emit<K extends keyof LiveListener>(
    key: K,
    arg: Parameters<NonNullable<LiveListener[K]>>[0],
  ): void {
    for (const listener of [...listeners]) {
      const fn = listener[key] as ((value: typeof arg) => void) | undefined;
      if (fn === undefined) {
        continue;
      }
      try {
        fn(arg);
      } catch (error) {
        reportListenerError(error);
      }
    }
  }

  function publish(): void {
    const next = snapshot();
    if (
      next.state === status.state &&
      next.noticeShown === status.noticeShown &&
      next.lastFailure === status.lastFailure &&
      next.waitingForOnline === status.waitingForOnline &&
      next.autoRetry === status.autoRetry
    ) {
      return;
    }
    status = next;
    emit('onStatus', next);
  }

  const isOffline = (): boolean => nav?.onLine === false;
  const isVisible = (): boolean => doc?.visibilityState !== 'hidden';

  function clearTimer(handle: TimerHandle | null): null {
    if (handle !== null) {
      timers.clearTimeout(handle);
    }
    return null;
  }

  function stopWatchdog(): void {
    if (watchdogInterval !== null) {
      timers.clearInterval(watchdogInterval);
      watchdogInterval = null;
    }
  }

  function clearAllTimers(): void {
    noticeTimer = clearTimer(noticeTimer);
    backoffTimer = clearTimer(backoffTimer);
    connectTimer = clearTimer(connectTimer);
    stableTimer = clearTimer(stableTimer);
    refusedTimer = clearTimer(refusedTimer);
    stopWatchdog();
  }

  /** Ends the current attempt or stream; its late results are ignored. */
  function abortCurrent(): void {
    generation += 1;
    connectTimer = clearTimer(connectTimer);
    stableTimer = clearTimer(stableTimer);
    stopWatchdog();
    const activeController = controller;
    const activeReader = reader;
    controller = null;
    reader = null;
    activeController?.abort();
    if (activeReader !== null) {
      activeReader.cancel().catch(() => undefined);
    }
  }

  function markLost(): void {
    if (lostAt !== null) {
      return;
    }
    lostAt = now();
    noticeTimer = clearTimer(noticeTimer);
    noticeTimer = timers.setTimeout(
      () => {
        noticeTimer = null;
        if (state === 'open' || state === 'closed') {
          return;
        }
        noticeShown = true;
        if (state === 'reconnecting') {
          state = 'interrupted';
        }
        publish();
      },
      Math.max(0, lostAt + LIVE_TIMING.noticeMs - now()),
    );
  }

  function waitingState(): LiveState {
    return noticeShown ? 'interrupted' : 'reconnecting';
  }

  function connectNow(): void {
    backoffTimer = clearTimer(backoffTimer);
    refusedTimer = clearTimer(refusedTimer);
    refusedRetryDue = false;
    waitingForOnline = false;
    abortCurrent();
    const myGeneration = generation;
    const attemptController = new AbortController();
    controller = attemptController;
    let refreshed = false;
    state = 'connecting';
    publish();

    const armConnectTimeout = (): void => {
      connectTimer = clearTimer(connectTimer);
      connectTimer = timers.setTimeout(() => {
        connectTimer = null;
        if (myGeneration === generation) {
          lose({ kind: 'timeout', status: null, code: null });
        }
      }, LIVE_TIMING.connectTimeoutMs);
    };
    armConnectTimeout();

    api
      .streamEvents({
        lastEventId,
        signal: attemptController.signal,
        onAccessExpired: () => {
          if (myGeneration !== generation) {
            return;
          }
          refreshed = true;
          state = 'refreshing';
          armConnectTimeout();
          publish();
        },
      })
      .then(
        (result) => {
          if (myGeneration !== generation) {
            if (result.ok) {
              result.data.cancel().catch(() => undefined);
            }
            return;
          }
          connectTimer = clearTimer(connectTimer);
          if (result.ok) {
            onOpen(myGeneration, result.data);
          } else {
            onRefusedAnswer(result.error, refreshed);
          }
        },
        () => {
          if (myGeneration === generation) {
            lose({ kind: 'network', status: null, code: null });
          }
        },
      );
  }

  function onOpen(myGeneration: number, body: ReadableStream<Uint8Array>): void {
    const info: LiveOpenedInfo = {
      firstOpen: !openedOnce,
      afterNotice: noticeShown,
      afterVisibleRecovery: pendingVisibleRecovery,
      reloadDue: !openedOnce || noticeShown || pendingVisibleRecovery,
    };
    openedOnce = true;
    pendingVisibleRecovery = false;
    noticeShown = false;
    lostAt = null;
    noticeTimer = clearTimer(noticeTimer);
    lastFailure = null;
    waitingForOnline = false;
    haltAuto = false;
    state = 'open';
    lastByteAt = now();
    watchdogInterval = timers.setInterval(checkWatchdog, LIVE_TIMING.watchdogTickMs);
    stableTimer = timers.setTimeout(() => {
      stableTimer = null;
      attempts = 0;
    }, LIVE_TIMING.backoffResetMs);
    const streamReader = body.getReader();
    reader = streamReader;
    publish();
    emit('onOpened', info);
    if (myGeneration === generation) {
      void readLoop(myGeneration, streamReader);
    }
  }

  async function readLoop(
    myGeneration: number,
    streamReader: ReadableStreamDefaultReader<Uint8Array>,
  ): Promise<void> {
    const decoder = new TextDecoder();
    const parser = createSseParser({
      onFrame: (frame) => handleFrame(myGeneration, frame),
    });
    try {
      for (;;) {
        const { done, value } = await streamReader.read();
        if (myGeneration !== generation) {
          return;
        }
        if (done) {
          parser.push(decoder.decode());
          parser.end();
          if (myGeneration === generation) {
            lose({ kind: 'clean_close', status: null, code: null });
          }
          return;
        }
        lastByteAt = now();
        parser.push(decoder.decode(value, { stream: true }));
        if (myGeneration !== generation) {
          return;
        }
      }
    } catch {
      if (myGeneration === generation) {
        lose({ kind: 'stream_error', status: null, code: null });
      }
    }
  }

  function handleFrame(myGeneration: number, frame: SseFrame): void {
    if (myGeneration !== generation) {
      return;
    }
    if (frame.id !== undefined) {
      lastEventId = frame.id;
    }
    const event = decodeChangeEvent(frame.data, frame.id);
    if (event === null) {
      ignoredFrames += 1;
      return;
    }
    if (event.type === 'signed_out') {
      endSession({ reason: 'signed_out', notifiedByApiClient: false });
      return;
    }
    deliveredEvents += 1;
    emit('onEvent', event);
  }

  function checkWatchdog(): void {
    if (state === 'open' && now() - lastByteAt >= LIVE_TIMING.watchdogMs) {
      lose({ kind: 'watchdog', status: null, code: null });
    }
  }

  function onRefusedAnswer(error: NormalizedApiError, refreshed: boolean): void {
    const retryAfterSeconds = error.details.retryAfterSeconds;
    const failure = (kind: LiveFailureKind): LiveFailure => ({
      kind,
      status: error.status,
      code: error.code,
      ...(retryAfterSeconds !== undefined ? { retryAfterSeconds } : {}),
    });
    if (error.kind === 'network') {
      lose({ kind: 'network', status: null, code: null });
      return;
    }
    if (error.status === 401) {
      const unauthenticated = error.code === 'unauthenticated';
      endSession({
        reason: unauthenticated && !refreshed ? 'unauthenticated' : 'refresh_failed',
        notifiedByApiClient: unauthenticated || refreshed,
      });
      return;
    }
    if (error.status === 503 && error.code === 'database_unavailable') {
      closeInternal(false);
      emit('onReadinessGate', {
        ...(retryAfterSeconds !== undefined ? { retryAfterSeconds } : {}),
        notifiedByApiClient: true,
      });
      return;
    }
    if (error.status === 429) {
      lose(failure(error.code === 'too_many_streams' ? 'too_many_streams' : 'rate_limited'));
      return;
    }
    if (error.status === 403 && error.code === 'origin_rejected') {
      lose(failure('origin_rejected'));
      return;
    }
    lose(failure(error.status >= 500 ? 'server_error' : 'unexpected_status'));
  }

  /** The connection was lost or an attempt failed: pick the next step (sections 1 to 4). */
  function lose(failure: LiveFailure): void {
    abortCurrent();
    backoffTimer = clearTimer(backoffTimer);
    refusedTimer = clearTimer(refusedTimer);
    refusedRetryDue = false;
    markLost();
    lastFailure = failure;
    const floorMs = (failure.retryAfterSeconds ?? 0) * 1000;

    switch (failure.kind) {
      case 'too_many_streams':
        state = 'refused';
        scheduleRefusedRetry(floorMs);
        publish();
        return;
      case 'origin_rejected':
        haltAuto = true;
        state = waitingState();
        publish();
        return;
      case 'offline':
        waitingForOnline = true;
        state = waitingState();
        publish();
        return;
      case 'watchdog':
        // E9: the first attempt after the watchdog is made at once.
        state = waitingState();
        publish();
        if (isOffline()) {
          waitingForOnline = true;
          publish();
          return;
        }
        connectNow();
        return;
      default:
        state = waitingState();
        scheduleBackoff(floorMs);
        publish();
    }
  }

  function scheduleBackoff(floorMs: number): void {
    attempts += 1;
    const cap = Math.min(
      LIVE_TIMING.backoffCapMs,
      LIVE_TIMING.backoffBaseMs * 2 ** (attempts - 1),
    );
    const delay = Math.max(cap / 2 + random() * (cap / 2), floorMs);
    backoffTimer = timers.setTimeout(() => {
      backoffTimer = null;
      if (isOffline()) {
        waitingForOnline = true;
        publish();
        return;
      }
      connectNow();
    }, delay);
  }

  function scheduleRefusedRetry(floorMs: number): void {
    const span = LIVE_TIMING.refusedRetryMaxMs - LIVE_TIMING.refusedRetryMinMs;
    const delay = Math.max(LIVE_TIMING.refusedRetryMinMs + random() * span, floorMs);
    refusedTimer = timers.setTimeout(() => {
      refusedTimer = null;
      if (isVisible() && !isOffline()) {
        connectNow();
      } else {
        refusedRetryDue = true;
      }
    }, delay);
  }

  function closeInternal(dropLastEventId: boolean): void {
    abortCurrent();
    clearAllTimers();
    state = 'closed';
    noticeShown = false;
    lastFailure = null;
    lostAt = null;
    waitingForOnline = false;
    haltAuto = false;
    refusedRetryDue = false;
    pendingVisibleRecovery = false;
    suspendedByPagehide = false;
    if (dropLastEventId) {
      lastEventId = undefined;
    }
    publish();
  }

  function endSession(info: LiveSessionEndInfo): void {
    closeInternal(true);
    emit('onSessionEnded', info);
  }

  /** Becoming visible, `pageshow` persisted or focus (section 4). */
  function visibleCheck(): void {
    if (state === 'closed') {
      return;
    }
    checkWatchdog();
    if (state === 'open' || state === 'connecting' || state === 'refreshing') {
      return;
    }
    if (haltAuto || isOffline()) {
      return;
    }
    if (state === 'refused') {
      if (refusedRetryDue) {
        connectNow();
      }
      return;
    }
    attempts = 0;
    pendingVisibleRecovery = true;
    connectNow();
  }

  const onVisibilityChange = (): void => {
    if (isVisible()) {
      visibleCheck();
    }
  };

  const onFocus = (): void => {
    visibleCheck();
  };

  const onOnline = (): void => {
    if (state === 'closed') {
      return;
    }
    waitingForOnline = false;
    checkWatchdog();
    if (state === 'open' || state === 'connecting' || state === 'refreshing') {
      publish();
      return;
    }
    if (haltAuto) {
      publish();
      return;
    }
    attempts = 0;
    connectNow();
  };

  const onOffline = (): void => {
    if (state === 'closed') {
      return;
    }
    lose({ kind: 'offline', status: null, code: null });
  };

  const onPageHide = (): void => {
    if (state === 'closed') {
      return;
    }
    closeInternal(false);
    suspendedByPagehide = true;
  };

  const onPageShow = (event: Event): void => {
    if (!(event as PageTransitionEvent).persisted) {
      return;
    }
    if (suspendedByPagehide) {
      suspendedByPagehide = false;
      attempts = 0;
      pendingVisibleRecovery = true;
      markLost();
      if (isOffline()) {
        state = 'reconnecting';
        waitingForOnline = true;
        publish();
        return;
      }
      connectNow();
      return;
    }
    visibleCheck();
  };

  doc?.addEventListener('visibilitychange', onVisibilityChange);
  win?.addEventListener('focus', onFocus);
  win?.addEventListener('online', onOnline);
  win?.addEventListener('offline', onOffline);
  win?.addEventListener('pagehide', onPageHide);
  win?.addEventListener('pageshow', onPageShow);

  return {
    start(): void {
      if (disposed || state !== 'closed') {
        return;
      }
      suspendedByPagehide = false;
      openedOnce = false;
      attempts = 0;
      haltAuto = false;
      markLost();
      if (isOffline()) {
        state = 'reconnecting';
        waitingForOnline = true;
        lastFailure = { kind: 'offline', status: null, code: null };
        publish();
        return;
      }
      connectNow();
    },

    close(reason: LiveCloseReason): void {
      closeInternal(reason !== 'readiness_gate');
    },

    retry(): void {
      if (state === 'closed' || state === 'open' || state === 'connecting' || state === 'refreshing') {
        return;
      }
      connectNow();
    },

    subscribe(listener: LiveListener): () => void {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },

    getStatus: () => status,

    getLastEventId: () => lastEventId,

    getStats: () => ({ deliveredEvents, ignoredFrames }),

    dispose(): void {
      closeInternal(true);
      disposed = true;
      listeners.clear();
      doc?.removeEventListener('visibilitychange', onVisibilityChange);
      win?.removeEventListener('focus', onFocus);
      win?.removeEventListener('online', onOnline);
      win?.removeEventListener('offline', onOffline);
      win?.removeEventListener('pagehide', onPageHide);
      win?.removeEventListener('pageshow', onPageShow);
    },
  };
}
