import type { ApiResult } from '../api';
import type { LiveEvent, ResourceType } from './changeEvent';
import type { LiveDocumentLike, LiveListener, LiveOpenedInfo, LiveTimers } from './connection';

/**
 * Framework-free re-read scheduler (CD2, web/design/flows/live-updates.md sections 2 (T8, T9),
 * 4 and 5). It turns the connection manager's facts into paced, deduplicated REST re-reads of
 * the views on screen. Events carry no data: the only reaction is a view's own read.
 */

/** Timing constants T8 and T9 (live-updates.md section 2). */
export const REREAD_TIMING = {
  /** T8: a view that keeps changing is read once in this time. */
  paceMs: 1_000,
  /** T8: so many reads of a view that was quiet before come without that wait. */
  burst: 8,
  /** T8: also those are this far apart, for the events that one change sends right after each other. */
  gapMs: 100,
  /** T8: more than this many events within paceMs count as one resync. */
  stormEvents: 50,
  /** T9: a failed background read is retried once after a random delay in this range. */
  retryMinMs: 2_000,
  retryMaxMs: 4_000,
  /** A resync this soon after a reload on open does not repeat the reload (LU-7). */
  resyncAfterOpenMs: 2_000,
  /** LU-10: while the stream is refused, a visible tab re-reads at most this often. */
  refusedVisibleReloadMs: 15_000,
} as const;

/** Where the scheduler gets events from: a LiveConnection or anything with its listener shape. */
export interface RereadSource {
  subscribe(listener: LiveListener): () => void;
}

export interface RereadView {
  /** Label for stats and tests. */
  readonly name?: string;
  /** The resource types this view shows. */
  readonly resourceTypes: readonly ResourceType[];
  /**
   * Whether a change event applies to this view. Default: any id. An event without a
   * `resourceId` always matches every view of its type (section 5, Matching).
   */
  readonly match?: (event: ResourceEvent) => boolean;
  /** The view's silent read. A failed result (or a rejection) counts as a failed read. */
  readonly read: () => Promise<ApiResult<unknown> | boolean>;
  /** The retry also failed (T9): the old data stays and the view shows its own alert. */
  readonly onFailure?: () => void;
}

export type ResourceEvent = Extract<LiveEvent, { type: 'resource_changed' | 'resource_deleted' }>;

export interface RereadHandle {
  unregister(): void;
  /** Reads started for this view so far (including retries). */
  readonly reads: () => number;
}

export interface RereadViewRegistry {
  register(view: RereadView): RereadHandle;
}

export interface RereadStats {
  readonly resyncs: number;
  readonly storms: number;
  readonly views: number;
}

export interface RereadScheduler extends RereadViewRegistry {
  getStats(): RereadStats;
  /** Reloads every registered view (what the shell does for a reconnect or Retry). */
  reloadAll(): void;
  dispose(): void;
}

export interface RereadSchedulerOptions {
  readonly source: RereadSource;
  readonly timers?: LiveTimers;
  readonly random?: () => number;
  readonly now?: () => number;
  readonly document?: LiveDocumentLike;
}

const defaultTimers: LiveTimers = {
  setTimeout: (callback, ms) => globalThis.setTimeout(callback, ms),
  clearTimeout: (handle) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>),
  setInterval: (callback, ms) => globalThis.setInterval(callback, ms),
  clearInterval: (handle) => globalThis.clearInterval(handle as ReturnType<typeof setInterval>),
};

interface ViewState {
  readonly view: RereadView;
  active: boolean;
  inFlight: boolean;
  dirty: boolean;
  lastStart: number | undefined;
  /** Reads that need no wait, `burst` at most; one comes back per `paceMs`. */
  spare: number;
  timer: unknown;
  retried: boolean;
  reads: number;
}

function succeeded(result: ApiResult<unknown> | boolean): boolean {
  return typeof result === 'boolean' ? result : result.ok;
}

export function createRereadScheduler(options: RereadSchedulerOptions): RereadScheduler {
  const timers = options.timers ?? defaultTimers;
  const random = options.random ?? Math.random;
  const now = options.now ?? (() => Date.now());
  const doc: LiveDocumentLike | undefined =
    options.document ?? (typeof document === 'undefined' ? undefined : document);

  const views = new Set<ViewState>();
  let eventTimes: number[] = [];
  let lastOpenReloadAt: number | undefined;
  let resyncs = 0;
  let storms = 0;
  let disposed = false;

  /** The time since `at`. A clock that was set back in between counts as a long time. */
  function passed(at: number): number {
    const ms = now() - at;
    return ms < 0 ? Infinity : ms;
  }

  const hidden = (): boolean => doc?.visibilityState === 'hidden';

  function clearTimer(state: ViewState): void {
    if (state.timer !== undefined) {
      timers.clearTimeout(state.timer);
      state.timer = undefined;
    }
  }

  function spareOf(state: ViewState): number {
    const back = state.lastStart === undefined ? 0 : passed(state.lastStart) / REREAD_TIMING.paceMs;
    return Math.min(REREAD_TIMING.burst, state.spare + back);
  }

  /** How long the view's next read has to wait (T8). */
  function waitOf(state: ViewState): number {
    if (state.lastStart === undefined) return 0;
    return Math.max(0, REREAD_TIMING.gapMs - passed(state.lastStart), (1 - spareOf(state)) * REREAD_TIMING.paceMs);
  }

  function start(state: ViewState): void {
    clearTimer(state);
    // A retry (T9) does not ask for a spare read.
    state.spare = Math.max(0, spareOf(state) - 1);
    state.dirty = false;
    state.inFlight = true;
    state.lastStart = now();
    state.reads += 1;
    let promise: Promise<ApiResult<unknown> | boolean>;
    try {
      promise = state.view.read();
    } catch {
      promise = Promise.resolve(false);
    }
    void promise.then(
      (result) => finish(state, succeeded(result)),
      () => finish(state, false),
    );
  }

  function scheduleTrailing(state: ViewState): void {
    if (state.timer !== undefined || !state.active) {
      return;
    }
    state.timer = timers.setTimeout(() => {
      state.timer = undefined;
      if (state.active && state.dirty && !state.inFlight && !hidden()) {
        start(state);
      }
    }, waitOf(state));
  }

  function finish(state: ViewState, ok: boolean): void {
    state.inFlight = false;
    if (!state.active || disposed) {
      return;
    }
    if (ok) {
      state.retried = false;
      if (state.dirty && !hidden()) {
        scheduleTrailing(state);
      }
      return;
    }
    if (state.dirty) {
      // A newer trigger arrived while this read ran: its trailing read replaces the retry.
      state.retried = false;
      if (!hidden()) {
        scheduleTrailing(state);
      }
      return;
    }
    if (!state.retried) {
      state.retried = true;
      const delay =
        REREAD_TIMING.retryMinMs + random() * (REREAD_TIMING.retryMaxMs - REREAD_TIMING.retryMinMs);
      clearTimer(state);
      state.timer = timers.setTimeout(() => {
        state.timer = undefined;
        if (!state.active) {
          return;
        }
        if (hidden()) {
          state.dirty = true;
          return;
        }
        if (!state.inFlight) {
          start(state);
        }
      }, delay);
      return;
    }
    state.retried = false;
    state.view.onFailure?.();
  }

  function trigger(state: ViewState): void {
    if (!state.active) {
      return;
    }
    state.dirty = true;
    if (hidden()) {
      return;
    }
    if (state.inFlight) {
      return; // P5: the trailing read starts when the one in flight ends.
    }
    // A fresh trigger supersedes a pending retry.
    state.retried = false;
    if (waitOf(state) === 0) {
      start(state);
    } else {
      clearTimer(state);
      scheduleTrailing(state);
    }
  }

  function reloadAll(): void {
    for (const state of [...views]) {
      trigger(state);
    }
  }

  function matches(state: ViewState, event: ResourceEvent): boolean {
    if (!state.view.resourceTypes.includes(event.resourceType)) {
      return false;
    }
    if (event.resourceId === undefined || state.view.match === undefined) {
      return true;
    }
    return state.view.match(event);
  }

  function resync(fromServer: boolean): void {
    if (
      fromServer &&
      lastOpenReloadAt !== undefined &&
      passed(lastOpenReloadAt) <= REREAD_TIMING.resyncAfterOpenMs
    ) {
      return;
    }
    resyncs += 1;
    reloadAll();
  }

  function onEvent(event: LiveEvent): void {
    if (event.type === 'resync') {
      resync(event.origin === 'server');
      return;
    }
    if (event.type !== 'resource_changed' && event.type !== 'resource_deleted') {
      return;
    }
    eventTimes = eventTimes.filter((at) => passed(at) < REREAD_TIMING.paceMs);
    eventTimes.push(now());
    if (eventTimes.length > REREAD_TIMING.stormEvents) {
      eventTimes = [];
      storms += 1;
      resync(false);
      return;
    }
    // Deduplication: a view matched by several events is only marked dirty, never queued twice.
    for (const state of [...views]) {
      if (matches(state, event)) {
        trigger(state);
      }
    }
  }

  function onOpened(info: LiveOpenedInfo): void {
    if (info.reloadDue) {
      lastOpenReloadAt = now();
      resyncs += 1;
      reloadAll();
    }
  }

  let refused = false;
  let lastRefusedReloadAt: number | undefined;

  const unsubscribe = options.source.subscribe({
    onEvent,
    onOpened,
    onStatus: (status) => {
      refused = status.state === 'refused';
    },
  });

  const onVisibility = (): void => {
    if (disposed || hidden()) {
      return;
    }
    // LU-10: with no stream at all, re-read on becoming visible, at most once per 15 s.
    if (refused) {
      if (
        lastRefusedReloadAt === undefined ||
        passed(lastRefusedReloadAt) >= REREAD_TIMING.refusedVisibleReloadMs
      ) {
        lastRefusedReloadAt = now();
        reloadAll();
        return;
      }
    }
    for (const state of [...views]) {
      if (state.dirty && !state.inFlight) {
        trigger(state);
      }
    }
  };
  doc?.addEventListener('visibilitychange', onVisibility);

  return {
    register(view) {
      const state: ViewState = {
        view,
        active: true,
        inFlight: false,
        dirty: false,
        lastStart: undefined,
        spare: REREAD_TIMING.burst,
        timer: undefined,
        retried: false,
        reads: 0,
      };
      views.add(state);
      return {
        unregister() {
          state.active = false;
          clearTimer(state);
          views.delete(state);
        },
        reads: () => state.reads,
      };
    },
    getStats: () => ({ resyncs, storms, views: views.size }),
    reloadAll,
    dispose() {
      disposed = true;
      unsubscribe();
      doc?.removeEventListener('visibilitychange', onVisibility);
      for (const state of views) {
        state.active = false;
        clearTimer(state);
      }
      views.clear();
    },
  };
}
