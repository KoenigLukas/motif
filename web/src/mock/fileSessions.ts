import type { LastItemError, LibrarySort, PlaybackSession, Queue, QueueItem, RepeatMode } from '../api';
import type { PlayableFile } from './libraries';
import type { MockPlayback, PlaybackRefusal } from './playback';
import type { MockStore } from './store';
import type { MockAccount } from './world';

/** The safe per-item error codes of `file.lastItemError` (IR-AUDIO-003). */
export type ItemErrorCode = LastItemError['code'];

/** The session-wide file controls a node can refuse (pausePlayback, resumePlayback, nextQueueItem, seekPlayback). */
export type MockFileControl = 'pause' | 'resume' | 'next' | 'previous' | 'repeat' | 'seek';

/** The shortest and longest duration a file can have to count as known (FR-AUDIO-022); else it is unknown. */
const MIN_DURATION_MS = 1000;
const MAX_DURATION_MS = 24 * 60 * 60 * 1000;
/** Previous restarts the current item only when it has played longer than this (FR-AUDIO-017). */
const RESTART_AFTER_MS = 3000;

const knownDuration = (ms: number | null | undefined): number | null =>
  typeof ms === 'number' && Number.isInteger(ms) && ms >= MIN_DURATION_MS && ms <= MAX_DURATION_MS ? ms : null;

/** What Next, Previous or a natural end did: a new current item, the normal ending, or a library check that timed out. */
export type MockMoveOutcome = 'moved' | 'ended' | { readonly refusal: PlaybackRefusal };
export type MockMove = 'next' | 'previous' | 'end';

/** One queue edit (schema `QueueEdit.edit`), as the route has validated its shape. */
export type MockQueueEditInput =
  | {
      readonly op: 'append';
      readonly libraryId: string;
      readonly itemId: string;
      /** Folders only; `default` when absent. Ignored with `shuffle`. */
      readonly sort?: LibrarySort;
      /** Folders only: the folder's files are appended in a random order. */
      readonly shuffle?: boolean;
    }
  | { readonly op: 'move'; readonly fromPosition: number; readonly toPosition: number }
  | { readonly op: 'remove'; readonly position: number }
  /** `enabled` true or absent: shuffle on and the pending items shuffled; false: off, original order. */
  | { readonly op: 'shuffle'; readonly enabled?: boolean };

/** One seeded queue entry: a file, or a folder that expands to its supported direct files. */
export interface MockQueueSeedItem {
  readonly libraryId: string;
  /** Names from the library root (item IDs are assigned at load). */
  readonly path: readonly string[];
  /** The file (each file of a folder) fails when the queue reaches it. */
  readonly failure?: ItemErrorCode;
  /** The duration of the file (each file of a folder), `file.mediaDurationMs`; unknown when omitted or out of range. */
  readonly durationMs?: number;
}

/** The queue of a seeded file session (its session is in `playbackSessions` with `source.kind` `file`). */
export interface MockQueueSeed {
  readonly sessionId: string;
  readonly items: readonly MockQueueSeedItem[];
  readonly currentPosition: number;
  /** 1 when omitted. */
  readonly queueRevision?: number;
  /** 0 when omitted. */
  readonly mediaPositionMs?: number | null;
  /** The repeat mode; `off` when omitted. */
  readonly repeatMode?: RepeatMode;
  /** Shuffle on; `false` when omitted. The items' original order is their seeded order. */
  readonly shuffle?: boolean;
  /** An item before the current one that was skipped (its file name comes from the queue). */
  readonly lastItemError?: { readonly position: number; readonly code: ItemErrorCode } | null;
}

interface MockQueueEntry {
  readonly libraryId: string;
  readonly itemId: string;
  readonly fileName: string;
  /** The title and artist tags taken when it was queued (D-228, `queue_items.title`, `artist`). */
  readonly title?: string;
  readonly artist?: string;
  /** The cover the item had when it was queued (FR-AUDIO-021, DR-AUDIO-003). */
  readonly coverItemId?: string;
  /** The folders that held the file when it was queued, outermost first (D-207). */
  readonly folderNames: readonly string[];
  /** Set when the item was skipped because it could not be opened; cleared when it plays later (D-207). */
  error: ItemErrorCode | null;
  /** The rank in the original (unshuffled) order, DR-AUDIO-003; appended items continue after the highest. */
  original: number;
  /** Set by a control: the item cannot be opened when the queue reaches it. */
  failure: ItemErrorCode | null;
  /** The file's duration when known (FR-AUDIO-022). */
  durationMs: number | null;
}

interface MockQueueState {
  items: MockQueueEntry[];
  currentPosition: number;
  revision: number;
  /** The position at `anchorAt`; it advances from there only while connected, up to a known duration. */
  mediaPositionMs: number | null;
  anchorAt: number;
  repeat: RepeatMode;
  shuffle: boolean;
  lastItemError: LastItemError | null;
}

export type MockQueueEditOutcome = { readonly refusal: PlaybackRefusal } | { readonly queue: Queue };

/** What a file control did: `unchanged` when the state already was the asked-for one (G5). */
export type MockControlOutcome = 'applied' | 'unchanged';

const queueEntryOf = (file: PlayableFile): MockQueueEntry => ({
  libraryId: file.libraryId,
  itemId: file.itemId,
  fileName: file.fileName,
  ...(file.title === undefined ? {} : { title: file.title }),
  ...(file.artist === undefined ? {} : { artist: file.artist }),
  ...(file.coverItemId === undefined ? {} : { coverItemId: file.coverItemId }),
  folderNames: [...file.folderNames],
  error: null,
  original: 0,
  failure: null,
  durationMs: null,
});

/** A small seedable generator (mulberry32): the same seed gives the same shuffles. */
function seededRandom(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const fieldProblem = (field: string, problem: string): PlaybackRefusal => ({
  code: 'validation_failed',
  message: "That change can't be made to the queue as it is now.",
  details: { fields: [{ field, problem }] },
});

/** The item a queue entry names, as the client sees it; two entries of one file are the same item. */
const itemKey = (entry: MockQueueEntry): string => `${entry.libraryId}/${entry.itemId}`;

/**
 * The file sessions of the mock and their queues (C6.2, CD6 queue flow): the one source of "which
 * file plays, what comes next, what was skipped" for startPlayback with a file source,
 * pausePlayback, resumePlayback, nextQueueItem, getQueue and editQueue. The queue lives as long as
 * its session (DR-AUDIO-003: no history); `MockPlayback.remove` drops it.
 *
 * Contract gaps (web/design/flows/queue.md G1-G10), resolved as the design recommends:
 * - G2: `items` is the whole queue with absolute 0-based positions; played and skipped items stay
 *   for the life of the session, so a pending position is always at least 1.
 * - G3: `move.toPosition` is the item's final position; both positions must be pending (after the
 *   current one) and inside the queue, else `400 validation_failed`, as for `remove`.
 * - G4: only the last item error is reported (`file.lastItemError`); a skipped item stays in `items`.
 * - G5: pause when paused and resume when playing answer `200` with the current state (idempotent);
 *   any control while `starting`, `stopping` or `ending`, or after a source error, is
 *   `409 session_not_active`; Next while paused moves on and stays paused.
 * - G6: Next at the last item and a queue that runs out end the session as a stop does (stopping,
 *   then deleted; a refusing member keeps it stopping); no stop result is returned.
 * - G7: `mediaPositionMs` is 0 at a new item and kept while paused (`setPausePosition` sets it).
 * - G8: `queueRevision` changes with an edit (append, move, remove, shuffle) and when a wrap of the
 *   queue stores a new order (FEAT-028), not when the current item advances otherwise; the
 *   incarnation rises only with the latter (server `BumpQueueRevision`).
 * - G10: the `queue` event's `resourceId` is the session ID.
 *
 * Every change but an edit raises the incarnation (D-067), and every change emits `playbackSession` changed; a change of the
 * queue (an edit, a new current item) also emits `queue` changed, both to the origin's audience.
 * The library store asks `usesLibrary` before a path change, unpublish, disable or delete
 * (`library_in_use`, FR-AUDIO-012).
 */
export class MockFileSessions {
  private readonly queues = new Map<string, MockQueueState>();
  private random: () => number = Math.random;
  private now: () => number = Date.now;

  constructor(
    private readonly store: MockStore,
    private readonly playback: MockPlayback,
    seeds: readonly MockQueueSeed[],
  ) {
    store.libraries.addUseCheck((libraryId) => this.usesLibrary(libraryId));
    for (const seed of seeds) {
      this.seed(seed);
    }
  }

  /* ------------------------------- reads ------------------------------- */

  isFileSession(session: PlaybackSession): boolean {
    return session.source.kind === 'file' && this.queues.has(session.id);
  }

  /** The sessions whose queue (current or pending item) references the library (FR-AUDIO-012, D-207). */
  usesLibrary(libraryId: string): string[] {
    const ids: string[] = [];
    for (const [sessionId, queue] of this.queues) {
      if (this.playback.find(sessionId) === undefined) {
        continue;
      }
      if (queue.items.some((item, position) => position >= queue.currentPosition && item.libraryId === libraryId)) {
        ids.push(sessionId);
      }
    }
    return ids;
  }

  /** getQueue: the whole queue (G2). */
  queueOf(session: PlaybackSession): Queue {
    const queue = this.requireQueue(session.id);
    return {
      sessionId: session.id,
      incarnation: session.incarnation,
      queueRevision: queue.revision,
      currentPosition: queue.currentPosition,
      shuffle: queue.shuffle,
      items: queue.items.map((item, position) => ({
        position,
        libraryId: item.libraryId,
        itemId: item.itemId,
        fileName: item.fileName,
        ...(item.title === undefined ? {} : { title: item.title }),
        ...(item.artist === undefined ? {} : { artist: item.artist }),
        ...(item.coverItemId === undefined ? {} : { coverItemId: item.coverItemId }),
        ...this.libraryPart(item),
        ...(item.error === null ? {} : { error: item.error }),
      })),
    };
  }

  /**
   * A queue as the caller may read it: `coverItemId`, `libraryName` and `folderNames` only for
   * items of libraries the caller has effective Use on (FR-AUDIO-021, D-207).
   */
  queueFor(account: MockAccount, queue: Queue): Queue {
    const usable = new Map<string, boolean>();
    const canUse = (libraryId: string): boolean => {
      if (!usable.has(libraryId)) {
        usable.set(libraryId, 'library' in this.store.libraries.requireLibraryUse(account, libraryId));
      }
      return usable.get(libraryId)!;
    };
    return {
      ...queue,
      items: queue.items.map((item) => {
        if (canUse(item.libraryId)) {
          return item;
        }
        const { position, libraryId, itemId, fileName, title, artist, error } = item;
        return {
          position,
          libraryId,
          itemId,
          fileName,
          ...(title === undefined ? {} : { title }),
          ...(artist === undefined ? {} : { artist }),
          ...(error === undefined ? {} : { error }),
        };
      }),
    };
  }

  /** `file.libraryName` and `file.folderNames` of the current file, for a caller with effective Use on its library (D-270). */
  currentPlace(account: MockAccount, session: PlaybackSession): Pick<QueueItem, 'libraryName' | 'folderNames'> {
    // An answer to the last Next still describes a playback whose queue is gone.
    const queue = this.queues.get(session.id);
    const current = queue?.items[queue.currentPosition];
    return current !== undefined && 'library' in this.store.libraries.requireLibraryUse(account, current.libraryId)
      ? this.libraryPart(current)
      : {};
  }

  /** The library's current name and the item's folder path, while the library exists. */
  private libraryPart(item: MockQueueEntry): Pick<QueueItem, 'libraryName' | 'folderNames'> {
    const library = this.store.libraries.find(item.libraryId);
    return library === undefined ? {} : { libraryName: library.name, folderNames: [...item.folderNames] };
  }

  /**
   * The files in a random order (a start or an append with `shuffle: true`, FR-AUDIO-014): the
   * seeded generator when `setShuffleSeed` was called, else `Math.random`.
   */
  shuffled<T>(items: readonly T[]): T[] {
    const result = [...items];
    for (let i = result.length - 1; i > 0; i -= 1) {
      const j = Math.floor(this.random() * (i + 1));
      [result[i], result[j]] = [result[j]!, result[i]!];
    }
    return result;
  }

  /** Control: every later shuffle follows this seed (a number), so a test can predict the order; null returns to random. */
  setShuffleSeed(seed: number | null): void {
    this.random = seed === null ? Math.random : seededRandom(seed);
  }

  /* ------------------------------- lifecycle ------------------------------- */

  /** A started file session gets its queue: the files of the chosen item, the first one current. */
  attach(session: PlaybackSession, files: readonly PlayableFile[], shuffle = false): void {
    // Sorted first, then permuted; the original order is the rank in the sorted list. A file item never gets here with shuffle.
    const sorted = files.map((file, index) => ({ ...queueEntryOf(file), original: index }));
    const on = shuffle;
    this.queues.set(session.id, {
      items: on ? this.shuffled(sorted) : sorted,
      currentPosition: 0,
      revision: 1,
      mediaPositionMs: 0,
      anchorAt: this.now(),
      repeat: 'off',
      shuffle: on,
      lastItemError: null,
    });
    this.sync(session);
  }

  /** The session is gone: its queue goes too (no history, DR-AUDIO-003). */
  drop(sessionId: string): void {
    this.queues.delete(sessionId);
  }

  /* ------------------------------- controls (routes) ------------------------------- */

  /** pausePlayback: keeps the item, position, levels and reservations (FR-AUDIO-017); members keep `playing`. */
  pause(session: PlaybackSession): MockControlOutcome {
    if (session.sourceStatus === 'paused') {
      return 'unchanged';
    }
    const queue = this.requireQueue(session.id);
    queue.mediaPositionMs = this.positionOf(session, queue);
    session.sourceStatus = 'paused';
    this.changed(session, false);
    return 'applied';
  }

  /** resumePlayback: continues the current item at the retained position (FR-AUDIO-017). */
  resume(session: PlaybackSession): MockControlOutcome {
    if (session.sourceStatus !== 'paused') {
      return 'unchanged';
    }
    this.requireQueue(session.id).anchorAt = this.now();
    session.sourceStatus = 'connected';
    this.changed(session, false);
    return 'applied';
  }

  /**
   * seekPlayback (D-231): the current item continues from `positionMs`; connected plays on from
   * there, paused stays paused there. The item, queue and repeat mode stay; incarnation +1. Only a
   * file of known duration moves (`409 seek_unavailable`), and only to a position below it
   * (`400 validation_failed`, `/positionMs` `out_of_range`).
   */
  seek(session: PlaybackSession, positionMs: number): MockControlOutcome | { readonly refusal: PlaybackRefusal } {
    const queue = this.requireQueue(session.id);
    const duration = queue.items[queue.currentPosition]?.durationMs ?? null;
    if (duration === null) {
      return {
        refusal: { code: 'seek_unavailable', message: 'This file cannot be moved within, because its length is not known.' },
      };
    }
    if (positionMs >= duration) {
      return {
        refusal: {
          code: 'validation_failed',
          message: 'Validation failed.',
          details: { fields: [{ field: '/positionMs', problem: 'out_of_range' }] },
        },
      };
    }
    queue.mediaPositionMs = positionMs;
    queue.anchorAt = this.now();
    this.changed(session, false);
    return 'applied';
  }

  /**
   * nextQueueItem, previousQueueItem and the natural end of the current file: the first candidate
   * that opens becomes current at position 0 (candidate order: FR-AUDIO-017, ADR 0066, each item at
   * most once); one that fails is skipped with a safe item error (FR-AUDIO-014 "Later item
   * fails"). `connected` plays from now, `paused` stays paused at 0. Incarnation +1, queue
   * revision unchanged. With no candidate left the session ends as a stop does (FR-AUDIO-017
   * "Next at end"): `stopping`, then deleted, or kept `stopping` when a reachable member refuses its
   * cleanup. A candidate in an unavailable library is skipped as unreadable.
   */
  go(session: PlaybackSession, move: MockMove): MockMoveOutcome {
    const queue = this.requireQueue(session.id);
    let lastFailure: LastItemError | null = null;
    const { before, wraps } = this.candidates(session, queue, move);
    // The queue continues from its first item (a wrap): the new order is drawn once, when the lap is
    // reached, and stored only if a lap item opens and the order differs (FEAT-028).
    const tried = new Set(before);
    const lapState: { order: number[] | null } = { order: null };
    const attempts = (): number[] => {
      const result = [...before];
      if (wraps) {
        lapState.order = this.lapOrder(queue);
        result.push(...lapState.order.filter((position) => !tried.has(position)));
      }
      return result;
    };
    // The lap order is drawn lazily: only when every item before the wrap failed to open.
    const beforeOnly = (position: number): boolean => tried.has(position);
    const sequence = function* (): Generator<number> {
      yield* before;
      if (wraps) {
        yield* attempts().slice(before.length);
      }
    };
    for (const position of sequence()) {
      const item = queue.items[position]!;
      const failure = this.openFailure(item);
      if (failure !== null) {
        lastFailure = { position, fileName: item.fileName, ...(item.title === undefined ? {} : { title: item.title }), code: failure };
        item.error = failure;
        continue;
      }
      item.error = null;
      const order = beforeOnly(position) ? null : lapState.order;
      const stored = order !== null && order.some((old, index) => itemKey(queue.items[old]!) !== itemKey(queue.items[index]!));
      let target = position;
      if (order !== null && stored) {
        const items = queue.items;
        queue.items = order.map((old) => items[old]!);
        const remap = (old: number) => order.indexOf(old);
        target = remap(position);
        if (queue.lastItemError !== null) {
          queue.lastItemError = { ...queue.lastItemError, position: remap(queue.lastItemError.position) };
        }
        if (lastFailure !== null) {
          lastFailure = { ...lastFailure, position: remap(lastFailure.position) };
        }
        queue.revision += 1;
      }
      if (lastFailure !== null) {
        queue.lastItemError = lastFailure;
      }
      const same = !stored && target === queue.currentPosition;
      queue.currentPosition = target;
      queue.mediaPositionMs = 0;
      queue.anchorAt = this.now();
      this.changed(session, !same);
      return 'moved';
    }
    if (lastFailure !== null) {
      queue.lastItemError = lastFailure;
    }
    // Nothing opens: the normal ending. A skip on the way shows in the stopping state.
    this.sync(session);
    this.playback.stop(session, 'queue_finished');
    return 'ended';
  }

  /**
   * playQueueItem (D-238): the item at `position` plays from 0, the current one included; a paused
   * session starts playing. The queue, its revision, shuffle and repeat stay; incarnation +1. A
   * position outside the queue is `out_of_range`; a file that cannot be opened is
   * `item_unsupported` and changes nothing.
   */
  playItem(session: PlaybackSession, position: number): MockControlOutcome | { readonly refusal: PlaybackRefusal } {
    const queue = this.requireQueue(session.id);
    const item = queue.items[position];
    if (item === undefined) {
      return {
        refusal: {
          code: 'validation_failed',
          message: 'Validation failed.',
          details: { fields: [{ field: '/position', problem: 'out_of_range' }] },
        },
      };
    }
    if (this.openFailure(item) !== null) {
      return { refusal: { code: 'item_unsupported', message: 'That file cannot be played.' } };
    }
    const moved = position !== queue.currentPosition;
    item.error = null;
    queue.currentPosition = position;
    queue.mediaPositionMs = 0;
    queue.anchorAt = this.now();
    session.sourceStatus = 'connected';
    this.changed(session, moved);
    return 'applied';
  }

  /** nextQueueItem as a plain advance, for the test controls. */
  advance(session: PlaybackSession): 'advanced' | 'ended' {
    const outcome = this.go(session, 'next');
    if (typeof outcome === 'object') {
      throw new RangeError(`Advance refused: ${outcome.refusal.code}`);
    }
    return outcome === 'moved' ? 'advanced' : 'ended';
  }

  /** setRepeatMode: the mode never moves items; the same mode changes nothing (no incarnation, no event). */
  setRepeat(session: PlaybackSession, mode: RepeatMode): MockControlOutcome {
    const queue = this.requireQueue(session.id);
    if (queue.repeat === mode) {
      return 'unchanged';
    }
    queue.repeat = mode;
    this.changed(session, false);
    return 'applied';
  }

  /** The answer's position is read at answer time (`viewFor`); no event. */
  refreshPosition(session: PlaybackSession): void {
    const queue = this.queues.get(session.id);
    if (queue !== undefined && session.file !== undefined) {
      session.file.mediaPositionMs = this.positionOf(session, queue);
    }
  }

  /**
   * The positions to try before the queue wraps, each once (the candidate order of FEAT-025), and
   * whether it wraps after them (repeat on): the lap then takes every item not tried yet.
   */
  private candidates(session: PlaybackSession, queue: MockQueueState, move: MockMove): { before: number[]; wraps: boolean } {
    const cur = queue.currentPosition;
    const n = queue.items.length;
    const up = (from: number, to: number) => Array.from({ length: Math.max(0, to - from + 1) }, (_, i) => from + i);
    const forward = up(cur + 1, n - 1);
    let order: number[];
    if (move === 'end') {
      order = queue.repeat === 'one' ? [cur, ...forward] : forward;
    } else if (move === 'next') {
      order = forward;
    } else if ((this.positionOf(session, queue) ?? 0) > RESTART_AFTER_MS || cur === 0) {
      order = [cur, ...forward];
    } else {
      order = [...up(0, cur - 1).reverse(), cur, ...forward];
    }
    return { before: [...new Set(order)], wraps: queue.repeat !== 'off' };
  }

  /**
   * The order of the next lap, as the old positions: shuffle on, a random one whose first item is
   * not the one last played when two items differ; off, the original order.
   */
  private lapOrder(queue: MockQueueState): number[] {
    const all = queue.items.map((_, index) => index);
    if (!queue.shuffle) {
      return all.sort((a, b) => queue.items[a]!.original - queue.items[b]!.original || a - b);
    }
    const key = itemKey;
    const last = key(queue.items[queue.currentPosition]!);
    const differ = queue.items.some((entry) => key(entry) !== last);
    let order = this.shuffled(all);
    for (let attempt = 0; differ && attempt < 8 && key(queue.items[order[0]!]!) === last; attempt += 1) {
      order = this.shuffled(all);
    }
    if (differ && key(queue.items[order[0]!]!) === last) {
      const other = order.findIndex((old) => key(queue.items[old]!) !== last);
      [order[0], order[other]] = [order[other]!, order[0]!];
    }
    return order;
  }

  /** The media position now: advances from the clock only while connected; never above a known duration. */
  private positionOf(session: PlaybackSession, queue: MockQueueState): number | null {
    const base = queue.mediaPositionMs;
    if (base === null) {
      return null;
    }
    const duration = queue.items[queue.currentPosition]?.durationMs ?? null;
    const elapsed = session.sourceStatus === 'connected' ? Math.max(0, this.now() - queue.anchorAt) : 0;
    return Math.min(duration ?? Number.POSITIVE_INFINITY, base + elapsed);
  }

  /**
   * editQueue after the session, right and binding checks: one edit, a new revision (G8). Positions
   * that are not pending are `validation_failed` (G3); an append needs a published, enabled and
   * available library (`library_unavailable`), an existing item (`not_found`) and a supported file
   * or a folder with one (`item_unsupported`, FR-AUDIO-013, FR-AUDIO-014).
   */
  edit(session: PlaybackSession, input: MockQueueEditInput): MockQueueEditOutcome {
    const queue = this.requireQueue(session.id);
    const last = queue.items.length - 1;
    const pending = (position: number) => position > queue.currentPosition && position <= last;
    let appended: Pick<Queue, 'added' | 'skipped' | 'limited'> = {};
    switch (input.op) {
      case 'append': {
        const library = this.store.libraries.find(input.libraryId);
        // Rights are checked by the route (effective Use, FR-PERM-004); here only the library state.
        if (library === undefined || !library.enabled) {
          return { refusal: { code: 'not_found', message: 'That library or file no longer exists.' } };
        }
        if (library.availability !== 'available') {
          return { refusal: { code: 'library_unavailable', message: 'The library is not available right now.' } };
        }
        const resolved = this.store.libraries.resolveItem(input.libraryId, input.itemId, { sort: input.sort });
        if (resolved === undefined) {
          return { refusal: { code: 'not_found', message: 'That library or file no longer exists.' } };
        }
        if (resolved.files.length === 0) {
          return {
            refusal: { code: 'item_unsupported', message: 'That item is not a supported audio file or folder.' },
          };
        }
        const files = input.shuffle === true && resolved.kind === 'folder' ? this.shuffled(resolved.files) : resolved.files;
        // Originals continue after the highest one, in the appended order; the shuffle state stays.
        const base = queue.items.reduce((highest, entry) => Math.max(highest, entry.original), -1) + 1;
        queue.items.push(...files.map((file, index) => ({ ...queueEntryOf(file), original: base + index })));
        // Only the answer to an append counts what it added and left out (D-207).
        appended = { added: files.length, skipped: resolved.skippedCount, ...(resolved.limited ? { limited: true } : {}) };
        break;
      }
      case 'shuffle': {
        const pendingFrom = queue.currentPosition + 1;
        if (input.enabled === false) {
          if (!queue.shuffle) {
            // Already off: nothing changes, the revision included.
            return { queue: this.queueOf(session) };
          }
          const restored = queue.items.slice(pendingFrom).sort((a, b) => a.original - b.original);
          queue.items.splice(pendingFrom, restored.length, ...restored);
          queue.shuffle = false;
          break;
        }
        queue.shuffle = true;
        // The pending items take a random order that differs from the old one when there are two or
        // more distinct ones; with fewer the edit succeeds and still advances the revision (FR-AUDIO-014).
        const start = queue.currentPosition + 1;
        const before = queue.items.slice(start);
        let after = this.shuffled(before);
        // An item is the pair of library and item ID: the same item ID in two libraries is two items.
        const key = itemKey;
        const same = (a: readonly MockQueueEntry[], b: readonly MockQueueEntry[]) =>
          a.every((entry, index) => key(entry) === key(b[index]!));
        if (before.length >= 2 && same(before, after) && before.some((entry) => key(entry) !== key(before[0]!))) {
          after = [...before.slice(1), before[0]!];
        }
        queue.items.splice(start, before.length, ...after);
        break;
      }
      case 'move': {
        if (!pending(input.fromPosition)) {
          return { refusal: fieldProblem('/edit/fromPosition', 'not_pending') };
        }
        if (!pending(input.toPosition)) {
          return { refusal: fieldProblem('/edit/toPosition', 'not_pending') };
        }
        if (input.fromPosition === input.toPosition) {
          // Nothing moves: no new revision, no event.
          return { queue: this.queueOf(session) };
        }
        const [moved] = queue.items.splice(input.fromPosition, 1);
        queue.items.splice(input.toPosition, 0, moved!);
        if (!queue.shuffle) {
          // Off: the pending originals are handed out again in the new order.
          const pendingItems = queue.items.slice(queue.currentPosition + 1);
          const originals = pendingItems.map((entry) => entry.original).sort((a, b) => a - b);
          pendingItems.forEach((entry, index) => {
            entry.original = originals[index]!;
          });
        }
        break;
      }
      case 'remove': {
        if (!pending(input.position)) {
          return { refusal: fieldProblem('/edit/position', 'not_pending') };
        }
        queue.items.splice(input.position, 1);
        break;
      }
    }
    queue.revision += 1;
    this.emitChange(session, true);
    return { queue: { ...this.queueOf(session), ...appended } };
  }

  /* ------------------------------- test controls ------------------------------- */

  /** Control: a later item cannot be opened when the queue reaches it (silent until then). */
  failItem(sessionId: string, position: number, code: ItemErrorCode = 'unreadable'): void {
    const { queue } = this.requireFileSession(sessionId);
    if (position <= queue.currentPosition || position >= queue.items.length) {
      throw new RangeError(`Position ${position} is not a pending item of session ${sessionId}`);
    }
    queue.items[position]!.failure = code;
  }

  /** Control: the retained media position (shown while paused); `playbackSession` changed, no new incarnation. */
  setPausePosition(sessionId: string, mediaPositionMs: number | null): void {
    const { session, queue } = this.requireFileSession(sessionId);
    if (mediaPositionMs !== null && (!Number.isInteger(mediaPositionMs) || mediaPositionMs < 0)) {
      throw new RangeError('A media position is a whole number of milliseconds, at least 0');
    }
    queue.mediaPositionMs = mediaPositionMs;
    queue.anchorAt = this.now();
    this.sync(session);
    this.playback.emitChanged(session);
  }

  /** Control: the clock the media position advances from (ms, as `Date.now`); null returns to the real one. No timers run. */
  setMediaClock(now: (() => number) | null): void {
    const rebased = [...this.queues.entries()].map(([id, queue]) => {
      const session = this.playback.find(id);
      return [queue, session === undefined ? queue.mediaPositionMs : this.positionOf(session, queue)] as const;
    });
    this.now = now ?? Date.now;
    for (const [queue, position] of rebased) {
      queue.mediaPositionMs = position;
      queue.anchorAt = this.now();
    }
  }

  /** Control: the duration of the queue item at `position` (`file.mediaDurationMs` while it is current); null or out of range is unknown. */
  setMediaDuration(sessionId: string, position: number, durationMs: number | null): void {
    const { session, queue } = this.requireFileSession(sessionId);
    const entry = queue.items[position];
    if (entry === undefined) {
      throw new RangeError(`Position ${position} is not an item of session ${sessionId}`);
    }
    queue.mediaPositionMs = this.positionOf(session, queue);
    queue.anchorAt = this.now();
    entry.durationMs = knownDuration(durationMs);
    this.sync(session);
    this.playback.emitChanged(session);
  }

  /**
   * Control: the current file plays to its end (connected sessions only): off and all move on, one
   * plays it again, and with nothing left the session ends. A timed-out library check leaves the
   * state (position clamped); call again to retry (`retry`).
   */
  endCurrentFile(sessionId: string): 'moved' | 'ended' | 'retry' {
    const { session } = this.requireFileSession(sessionId);
    if (session.lifecycle !== 'active' || session.sourceStatus !== 'connected') {
      throw new RangeError(`Session ${sessionId} is not playing`);
    }
    const outcome = this.go(session, 'end');
    return typeof outcome === 'object' ? 'retry' : outcome;
  }

  /** Control: another user's edit (bumps the revision only); throws a RangeError when refused. */
  editElsewhere(sessionId: string, input: MockQueueEditInput): void {
    const { session } = this.requireFileSession(sessionId);
    const outcome = this.edit(session, input);
    if ('refusal' in outcome) {
      throw new RangeError(`Queue edit refused: ${outcome.refusal.code}`);
    }
  }

  /** Control: the current file ends, or another user presses Next: the queue advances (or the session ends). */
  advanceElsewhere(sessionId: string): void {
    const { session } = this.requireFileSession(sessionId);
    if (session.lifecycle !== 'active') {
      throw new RangeError(`Session ${sessionId} is not active`);
    }
    this.advance(session);
  }

  /* ------------------------------- internals ------------------------------- */

  /** An item opens unless a control failed it, or its library or file is gone (an external change, FR-AUDIO-014). */
  private openFailure(item: MockQueueEntry): ItemErrorCode | null {
    if (item.failure !== null) {
      return item.failure;
    }
    // An item in an unavailable or disabled library is unreadable on an advance (server "File transport").
    const library = this.store.libraries.find(item.libraryId);
    if (library === undefined || !library.enabled || library.availability === 'unavailable') {
      return 'unreadable';
    }
    return this.store.libraries.itemName(item.libraryId, item.itemId) === undefined ? 'unreadable' : null;
  }

  /** A state change: new incarnation, `playbackSession` changed, and `queue` changed when the queue changed. */
  private changed(session: PlaybackSession, queueChanged: boolean): void {
    session.incarnation += 1;
    this.emitChange(session, queueChanged);
  }

  /** The state and events of a change; an edit alone leaves the incarnation (the revision guards it). */
  private emitChange(session: PlaybackSession, queueChanged: boolean): void {
    this.sync(session);
    // The server's order (playback_queue.go editQueue, playback_transport.go): the queue event
    // first, the session event after it.
    if (queueChanged) {
      this.store.getEventHub().emit(
        { type: 'resource_changed', resourceType: 'queue', resourceId: session.id },
        { audience: this.playback.originAudience(session.origin) },
      );
    }
    this.playback.emitChanged(session);
  }

  /** Writes the queue's state into the session's `file` part. */
  private sync(session: PlaybackSession): void {
    const queue = this.requireQueue(session.id);
    const current = queue.items[queue.currentPosition];
    session.file = {
      queueRevision: queue.revision,
      currentPosition: queue.currentPosition,
      currentFileName: current?.fileName ?? '',
      ...(current?.title === undefined ? {} : { currentTitle: current.title }),
      ...(current?.artist === undefined ? {} : { currentArtist: current.artist }),
      itemCount: Math.max(1, queue.items.length),
      repeatMode: queue.repeat,
      shuffle: queue.shuffle,
      ...(current?.coverItemId === undefined ? {} : { cover: { libraryId: current.libraryId, itemId: current.coverItemId } }),
      mediaPositionMs: this.positionOf(session, queue),
      ...(current?.durationMs == null ? {} : { mediaDurationMs: current.durationMs }),
      lastItemError: queue.lastItemError === null ? null : { ...queue.lastItemError },
    };
  }

  private seed(seed: MockQueueSeed): void {
    const session = this.playback.find(seed.sessionId);
    if (session === undefined) {
      throw new RangeError(`No seeded session ${seed.sessionId} for a queue`);
    }
    const items: MockQueueEntry[] = [];
    for (const part of seed.items) {
      const itemId = this.store.libraries.itemIdAt(part.libraryId, part.path);
      const resolved = itemId === undefined ? undefined : this.store.libraries.resolveItem(part.libraryId, itemId);
      if (resolved === undefined) {
        throw new RangeError(`No item ${part.path.join('/')} in library ${part.libraryId}`);
      }
      items.push(...resolved.files.map((file, k) => ({ ...queueEntryOf(file), original: items.length + k, failure: part.failure ?? null, durationMs: knownDuration(part.durationMs) })));
    }
    const skipped = seed.lastItemError ?? null;
    if (skipped !== null && items[skipped.position] !== undefined) {
      items[skipped.position]!.error = skipped.code;
    }
    this.queues.set(session.id, {
      items,
      currentPosition: seed.currentPosition,
      revision: seed.queueRevision ?? 1,
      mediaPositionMs: seed.mediaPositionMs === undefined ? 0 : seed.mediaPositionMs,
      anchorAt: this.now(),
      repeat: seed.repeatMode ?? 'off',
      shuffle: seed.shuffle ?? false,
      lastItemError:
        skipped === null
          ? null
          : {
              position: skipped.position,
              fileName: items[skipped.position]?.fileName ?? '',
              ...(items[skipped.position]?.title === undefined ? {} : { title: items[skipped.position]!.title }),
              code: skipped.code,
            },
    });
    this.sync(session);
  }

  private requireQueue(sessionId: string): MockQueueState {
    const queue = this.queues.get(sessionId);
    if (queue === undefined) {
      throw new RangeError(`Session ${sessionId} has no queue`);
    }
    return queue;
  }

  private requireFileSession(sessionId: string): { session: PlaybackSession; queue: MockQueueState } {
    const session = this.playback.find(sessionId);
    if (session === undefined) {
      throw new RangeError(`No playback session ${sessionId}`);
    }
    return { session, queue: this.requireQueue(sessionId) };
  }

}
