import { useLatest, useRateLimitCountdown, useSlow, type RateLimit } from '../../hooks/useTimers';
import { mainHeading } from '../../hooks/useFocusHelpers';
import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useIntl, type IntlShape } from 'react-intl';
import { callApi, type components, type Queue, type QueueItem, shownTitle } from '../../api';
import { keepRows } from '../../session/heldAnswers';
import { useSession } from '../../session/SessionContext';
import { sessionWave } from './playbackPresentation';
import {
  CoverImage,
  Message,
  QueueList,
  type QueueListItem,
} from '../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { ShuffleKey } from './player/PlayerKeys';
import {
  conflictBody,
  countLine,
  movedText,
  newerQueueWaitingText,
  queueItemErrorText,
  queueItemTrail,
  queueText,
  removedText,
} from './fileQueueText';
import { AddFilesAvailabilityContext } from './FileAppendAvailability';
import styles from './FileQueue.module.css';
import type { FileQueueSlotContext } from './PlaybackSessionSlots';
import { rateLimitedText, volumeText } from './volumeText';
import { useLateNotice } from '../shared/useLateNotice';
import { useCurrentRowInView } from '../shared/useSessionQueue';

type Edit = components['schemas']['QueueEdit']['edit'];

/** M9: after this long a pending edit says "This is taking longer than expected." */
export const QUEUE_SLOW_AFTER_MS = 10_000;

/** What the user asked for, kept to word the answer and to check a stale retry (QU-12). */
type Intent =
  | { readonly kind: 'move'; readonly from: number; readonly to: number }
  | { readonly kind: 'remove'; readonly position: number };

interface QueueNotice {
  readonly variant: 'danger' | 'warning';
  readonly title: string;
  readonly body?: string;
  /** E16: a read of the queue, never a repeated write. */
  readonly retry?: boolean;
}

const isSheetClosed = (context: { readonly current: FileQueueSlotContext }) => context.current.isQueueShown === false;

/** An edit the list already shows, until the server's queue has it. */
interface PendingEdit {
  readonly intent: Intent;
  readonly item: QueueItem;
  /** The queue the user acted on, and that queue with the edit (ADR 0145). */
  readonly before: Queue;
}

/** The edits sent since the list was last the server's. A refused one takes the ones after it back. */
interface EditRun {
  open: number;
  isRefused: boolean;
}

const intentPosition = (intent: Intent) => (intent.kind === 'move' ? intent.from : intent.position);

/**
 * QU-12 exception: a `stale_incarnation` is retried once, silently, only when nothing the user saw
 * has changed: the same revision, the same item at the edited position, still pending.
 */
function unchanged(fresh: Queue, shown: Queue, item: QueueItem, intent: Intent): boolean {
  if (fresh.queueRevision !== shown.queueRevision) {
    return false;
  }
  const pending = (position: number) => position > fresh.currentPosition && position < fresh.items.length;
  const same = fresh.items.find((entry) => entry.position === item.position);
  if (!same || same.itemId !== item.itemId || same.libraryId !== item.libraryId || !pending(item.position)) {
    return false;
  }
  return intent.kind === 'remove' || pending(intent.to);
}

/** The queue as the edit leaves it; positions are places, so they are counted again. */
function withEdit(queue: Queue, intent: Intent): Queue {
  const items = [...queue.items].sort((a, b) => a.position - b.position);
  const [item] = items.splice(intentPosition(intent), 1);
  if (item && intent.kind === 'move') items.splice(intent.to, 0, item);
  // A row that stays at its place stays the same object: only the others are drawn again.
  return { ...queue, items: items.map((entry, position) => (entry.position === position ? entry : { ...entry, position })) };
}

const rows = new WeakMap<QueueItem, { readonly intl: IntlShape; readonly row: QueueListItem }>();

/** The row of an item, the same object as long as the item is: QueueList then keeps what it drew. */
function songRowOf(intl: IntlShape, entry: QueueItem): QueueListItem {
  const known = rows.get(entry);
  if (known?.intl === intl) return known.row;
  const row: QueueListItem = {
    position: entry.position,
    name: shownTitle(entry.title, entry.fileName),
    ...(entry.artist ? { artist: entry.artist } : {}),
    cover: <CoverImage libraryId={entry.libraryId} itemId={entry.coverItemId} size={40} />,
    trail: queueItemTrail(entry),
    error: entry.error ? queueItemErrorText(intl, entry.error) : undefined,
  };
  rows.set(entry, { intl, row });
  return row;
}

/** Both queues have the same files in the same order, so a position names the same file in both. */
function sameRows(a: Queue, b: Queue): boolean {
  return (
    a.items.length === b.items.length &&
    a.items.every((entry, index) => {
      const other = b.items[index];
      return entry.itemId === other?.itemId && entry.libraryId === other.libraryId && entry.position === other.position;
    })
  );
}

/** The files of `before` are still at their places; an append may have added more at the end. */
function keepsRows(before: Queue, now: Queue): boolean {
  return sameRows(before, { ...now, items: now.items.slice(0, before.items.length) });
}

/** QU-12: the silent shuffle retry only when the user saw the same queue: same revision, position, shuffle state and pending items. */
function samePending(fresh: Queue, shown: Queue): boolean {
  if (
    fresh.queueRevision !== shown.queueRevision ||
    fresh.currentPosition !== shown.currentPosition ||
    fresh.shuffle !== shown.shuffle
  ) {
    return false;
  }
  const ids = (queue: Queue) =>
    queue.items.filter((entry) => entry.position > queue.currentPosition).map((entry) => `${entry.libraryId}/${entry.itemId}`);
  const a = ids(fresh);
  const b = ids(shown);
  return a.length === b.length && a.every((id, index) => id === b[index]);
}

/**
 * N6: when the focused Shuffle button goes while the row stays (the edits are gone), focus goes to the
 * h1. When the whole row goes, the row's own guard does it (FileSession).
 */
function ShuffleFocusGuard({ host }: { readonly host: HTMLElement }) {
  useLayoutEffect(() => {
    return () => {
      if (!host.contains(document.activeElement)) {
        return;
      }
      window.setTimeout(() => {
        if (!document.activeElement || document.activeElement === document.body) {
          mainHeading()?.focus();
        }
      }, 0);
    };
  }, [host]);
  return null;
}

export interface FileQueueProps {
  readonly context: FileQueueSlotContext;
  /** The header's "Add songs" button (C6.11, QU-11); absent until that task fills it. */
  readonly addFiles?: ReactNode;
}

/**
 * The queue section of a file session (CD6 queue QU-7 to QU-12, QU-18; E3 to E5, E9, E10, E12, E16).
 * A move or remove shows at once and the server's queue replaces it with the answer; a refusal brings
 * the server's queue back with its reason (ADR 0145). One request per session is in flight: edits go out
 * one after the other, in turn with Pause and Resume, and none starts while Next runs. Shuffle (QU-7a) belongs to the queue but is drawn in the transport row (`shuffleHost`).
 * A move or remove that meets a newer queue is not retried (IR-AUDIO-003, DR-AUDIO-003).
 */
export function FileQueue({ context, addFiles }: FileQueueProps) {
  const intl = useIntl();
  const T = queueText(intl);
  const V = volumeText(intl);
  const { api, refreshMe, wishes } = useSession();
  const latestRef = useLatest(context);
  const { queue, session, editable, transportPending, transportBlocked, shuffleHost } = context;
  const sessionId = session.id;
  const headingId = useId();
  const headerRef = useRef<HTMLDivElement>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  /** The element passed as `addFiles` may draw nothing (no usable library): the empty-list hint follows the button itself. */
  const [addShown, setAddShown] = useState(false);

  /** The queue with the edits on their way; null when the server's queue has them all. */
  const [ahead, setAhead] = useState<Queue | null>(null);
  const aheadRef = useRef<Queue | null>(null);
  const showAhead = useCallback((next: Queue | null) => {
    aheadRef.current = next;
    setAhead(next);
  }, []);
  const editRun = useRef<EditRun | null>(null);
  /** The newest queue the server returned: an answer is known before it is drawn. */
  const newest = useRef(context.queue);
  useEffect(() => {
    newest.current = context.queue;
  }, [context.queue]);
  /** The shuffle state asked for, shown before the answer; the order of the list waits for it. */
  const [wantedShuffle, setWantedShuffle] = useState<boolean | null>(null);
  const wantedShuffleRef = useRef<boolean | null>(null);
  const shuffling = wantedShuffle !== null;
  const shuffleButtonRef = useRef<HTMLButtonElement>(null);
  const [notice, setNotice] = useState<QueueNotice | null>(null);
  /** It came while the sheet of the queue was closed: it stands on the page then. */
  const [isOnPage, setIsOnPage] = useState(false);
  const late = useLateNotice();
  /** In the queue or on the page, or as a toast once the user has switched to another playback. */
  const say = useCallback(
    (next: QueueNotice) => {
      const show = (shown: QueueNotice) => {
        setNotice(shown);
        setIsOnPage(isSheetClosed(latestRef));
      };
      late.report(latestRef.current.session, next, show);
    },
    [late, latestRef],
  );
  // E4, E6: the edits go for the session read that was refused; a newer read lifts it (rights re-read).
  const [readOnlyFor, setReadOnlyFor] = useState<FileQueueSlotContext['session'] | null>(null);
  const readOnly = readOnlyFor !== null && readOnlyFor === wishes.confirmed(session);
  const [rateLimit, setRateLimit] = useState<RateLimit | null>(null);
  const rateLimited = rateLimit !== null;
  const remaining = useRateLimitCountdown(rateLimit, () => setRateLimit(null));
  const slow = useSlow(ahead !== null || shuffling, QUEUE_SLOW_AFTER_MS);
  /** QU-9, QU-10 (N6): where focus goes once the changed queue is drawn. QU-7a: 'shuffle' is the Shuffle button. */
  const focusTarget = useRef<number | 'header' | 'shuffle' | null>(null);
  const focusTimer = useRef<number | null>(null);
  useEffect(
    () => () => {
      if (focusTimer.current !== null) {
        window.clearTimeout(focusTimer.current);
      }
    },
    [],
  );

  // QU-12, N8: while a drag or a row menu is held, the list keeps the queue it started on; newer
  // reads wait until the gesture ends, and an edit chosen on the held queue is checked against them.
  const [gesture, setGesture] = useState<'drag' | 'menu' | null>(null);
  const [heldQueue, setHeldQueue] = useState<Queue | null>(null);
  const heldRef = useRef<Queue | null>(null);
  const onGestureChange = (next: 'drag' | 'menu' | null) => {
    if (next === null) {
      heldRef.current = null;
      setHeldQueue(null);
    } else if (heldRef.current === null) {
      heldRef.current = aheadRef.current ?? latestRef.current.queue;
      setHeldQueue(heldRef.current);
    }
    setGesture(next);
  };
  // The list unmounts when edits go (canEdit false) and ends no gesture itself: drop the held queue.
  const editsOn = editable && !readOnly;
  if (!editsOn && (heldQueue !== null || gesture !== null)) {
    setHeldQueue(null);
    setGesture(null);
  }
  useEffect(() => {
    if (!editsOn) {
      heldRef.current = null;
    }
  }, [editsOn]);

  useEffect(() => {
    const target = focusTarget.current;
    if (target === null || (target === 'shuffle' && shuffling)) {
      return;
    }
    focusTarget.current = null;
    // After the list's own focus handling for the changed rows (it refocuses the row of its focused key).
    // Not cleared by a newer render (a live re-read may follow at once); cleared on unmount.
    focusTimer.current = window.setTimeout(() => {
      focusTimer.current = null;
      if (target === 'shuffle' && shuffleButtonRef.current) {
        shuffleButtonRef.current.focus();
        return;
      }
      const menuButton =
        typeof target === 'number'
          ? listRef.current?.querySelector<HTMLElement>(
              `[role="row"][data-key="${target}"] button[data-queue-actions]`,
            )
          : null;
      if (menuButton) {
        menuButton.focus();
        return;
      }
      // Add songs when C6.11 draws it, else the heading.
      const fallback = headerRef.current?.querySelector<HTMLElement>('button') ?? headingRef.current;
      fallback?.focus();
    }, 0);
  }, [queue, ahead, shuffling]);

  /** E10: re-read the queue and the session silently; the new queue is shown before anything is decided. */
  const rereadAfterConflict = useCallback(async (): Promise<Queue | null> => {
    if (!api) {
      return null;
    }
    const ctx = latestRef.current;
    const read = await callApi(() =>
      api.client.GET('/playback/sessions/{sessionId}/queue', { params: { path: { sessionId } } }),
    );
    ctx.refresh();
    if (!read.ok) {
      return null;
    }
    ctx.setQueue(read.data);
    return read.data;
  }, [api, sessionId, latestRef]);

  /** E3 to E5, E9, E12, E16: the answer of a refused move or remove. */
  const fail = useCallback(
    async (error: NormalizedApiError) => {
      const ctx = latestRef.current;
      switch (error.code) {
        case 'validation_failed':
          // E12: the position is no longer valid; the real queue is shown, nothing was changed.
          say({ variant: 'danger', title: T.INVALID_EDIT_TEXT, body: T.NOTHING_CHANGED_TEXT });
          await ctx.rereadQueue();
          return;
        case 'rate_limited':
          // E9: edits wait with a countdown; the last confirmed queue stays.
          {
            const setAt = Date.now();
            const seconds = error.details.retryAfterSeconds ?? 1;
            late.report(ctx.session, { variant: 'warning', title: rateLimitedText(intl, seconds) }, () => {
              setRateLimit({ until: setAt + seconds * 1000, setAt });
              setIsOnPage(isSheetClosed(latestRef));
            });
          }
          return;
        case 'session_not_active':
          // E3: the session re-read shows stopping or the ended state.
          say({ variant: 'danger', title: V.ENDED_TEXT });
          ctx.refresh();
          return;
        case 'not_found':
          // E5: ended, or Use on the origin is gone (indistinguishable, FR-PERM-004).
          void refreshMe();
          ctx.markGone();
          return;
        case 'forbidden':
        case 'wrong_source':
          // E4, E6: the edits go, rights and the session are re-read, no success is claimed.
          // The edits stay away for the session read after the refusal; a newer read (a `rights` or
          // `playbackSession` event) brings them back if the server still offers them.
          setReadOnlyFor(wishes.confirmed(ctx.session));
          say({ variant: 'danger', title: error.code === 'forbidden' ? V.FORBIDDEN_TEXT : apiErrorTexts(intl, error).message });
          void refreshMe();
          if (api) {
            const read = await callApi(() =>
              api.client.GET('/playback/sessions/{sessionId}', { params: { path: { sessionId } } }),
            );
            if (read.ok) {
              latestRef.current.setSession(read.data);
              setReadOnlyFor(read.data);
            } else if (read.error.code === 'not_found') {
              latestRef.current.markGone();
            }
          }
          return;
        default:
          // E16: the queue is re-read first, so Try again is a read and the user repeats the edit.
          await ctx.rereadQueue();
          say({
            variant: 'danger',
            title: apiErrorTexts(intl, error).message,
            body: apiErrorTexts(intl, error).recovery ?? undefined,
            retry: true,
          });
      }
    },
    [api, sessionId, latestRef, late, say, refreshMe, wishes, intl, T, V],
  );

  /** Sends one edit. `onRefused` runs before a refusal is told, so the server's queue shows by then. */
  const sendEdit = useCallback(
    async ({ intent, item, before }: PendingEdit, onRefused: () => void): Promise<void> => {
      if (!api) {
        return;
      }
      const base = newest.current;
      const conflict = () => say({ variant: 'warning', title: T.CONFLICT_TEXT, body: conflictBody(intl, intent.kind) });
      if (!keepsRows(before, base)) {
        // Somebody else changed the queue meanwhile: the position may name another file now.
        onRefused();
        conflict();
        return;
      }
      const edit: Edit =
        intent.kind === 'move'
          ? { op: 'move', fromPosition: intent.from, toPosition: intent.to }
          : { op: 'remove', position: intent.position };
      let incarnation = Math.max(latestRef.current.session.incarnation, base.incarnation);
      for (let attempt = 0; attempt < 2; attempt += 1) {
        const result = await callApi(() =>
          api.client.POST('/playback/sessions/{sessionId}/queue', {
            params: { path: { sessionId } },
            body: { incarnation, queueRevision: base.queueRevision, edit },
          }),
        );
        const now = latestRef.current;
        if (result.ok) {
          // The rows the list already shows, where the server says the same of them.
          const data = { ...result.data, items: [...keepRows(aheadRef.current?.items ?? [], result.data.items)] };
          newest.current = data;
          now.setQueue(data);
          const upNext = Math.max(0, data.items.length - 1 - data.currentPosition);
          if (intent.kind === 'move') {
            const step = intent.to - intent.from;
            const direction = step === -1 ? 'up' : step === 1 ? 'down' : null;
            now.announce(movedText(intl, shownTitle(item.title, item.fileName), direction, intent.to - data.currentPosition, upNext));
          } else {
            now.announce(removedText(intl, shownTitle(item.title, item.fileName)));
          }
          return;
        }
        // What the server has shows again before the refusal is told.
        const { error } = result;
        if (error.code !== 'stale_queue_revision' && error.code !== 'stale_incarnation') {
          onRefused();
          await fail(error);
          return;
        }
        // E10: never an automatic retry of a move or remove, except QU-12's silent single one.
        const fresh = await rereadAfterConflict();
        if (attempt === 0 && error.code === 'stale_incarnation' && fresh !== null && unchanged(fresh, base, item, intent)) {
          incarnation = Math.max(fresh.incarnation, latestRef.current.session.incarnation, error.details.currentIncarnation ?? 0);
          continue;
        }
        onRefused();
        conflict();
        return;
      }
    },
    [api, sessionId, latestRef, fail, say, rereadAfterConflict, intl, T],
  );

  /** QU-8 to QU-10: one edit, shown at once and sent after the ones before it. */
  const submit = (intent: Intent) => {
    const ctx = latestRef.current;
    if (!api || wantedShuffleRef.current !== null || ctx.transportPending || !ctx.editable || readOnly || rateLimited) {
      return;
    }
    // The queue the user acted on: the held one during a gesture (QU-12, N8).
    const now = aheadRef.current ?? ctx.queue;
    const before = heldRef.current ?? now;
    const item = before.items.find((entry) => entry.position === intentPosition(intent));
    if (!item) {
      return;
    }
    if (!sameRows(before, now)) {
      // A newer queue arrived during the gesture: nothing is sent; the new queue shows with E10.
      say({ variant: 'warning', title: T.CONFLICT_TEXT, body: conflictBody(intl, intent.kind) });
      return;
    }
    // The hold has done its work: the changed queue is drawn even if the list never reports the
    // gesture's end (C6.14b: a pointer drop could leave it held).
    heldRef.current = null;
    setHeldQueue(null);
    setNotice(null);
    const after = withEdit(before, intent);
    const isPending = (position: number) => position > after.currentPosition && position < after.items.length;
    focusTarget.current =
      intent.kind === 'move'
        ? intent.to
        : isPending(intent.position)
          ? intent.position
          : isPending(intent.position - 1)
            ? intent.position - 1
            : 'header';
    showAhead(after);
    const run = editRun.current ?? { open: 0, isRefused: false };
    editRun.current = run;
    run.open += 1;
    const close = () => {
      if (editRun.current !== run) return;
      editRun.current = null;
      showAhead(null);
    };
    // The turn is taken now: what is pressed next runs after this edit.
    void latestRef.current.takeTurn(async () => {
      if (run.isRefused) {
        return;
      }
      await sendEdit({ intent, item, before }, () => {
        // The later edits were made on an order that never came. Focus stays with the file (N6).
        run.isRefused = true;
        focusTarget.current = intentPosition(intent);
        close();
      });
      run.open -= 1;
      if (run.open === 0) close();
    });
  };

  /** Sends the shuffle state (`enabled` always sent); true once the server's queue has it. */
  const sendShuffle = useCallback(
    async (enabled: boolean, onRefused: () => void): Promise<boolean> => {
      if (!api) {
        return false;
      }
      const shown = newest.current;
      let incarnation = Math.max(latestRef.current.session.incarnation, shown.incarnation);
      for (let attempt = 0; attempt < 2; attempt += 1) {
        const result = await callApi(() =>
          api.client.POST('/playback/sessions/{sessionId}/queue', {
            params: { path: { sessionId } },
            body: { incarnation, queueRevision: shown.queueRevision, edit: { op: 'shuffle', enabled } },
          }),
        );
        if (result.ok) {
          newest.current = result.data;
          latestRef.current.setQueue(result.data);
          latestRef.current.announce(enabled ? T.SHUFFLED_ON_TEXT : T.SHUFFLED_OFF_TEXT);
          return true;
        }
        const { error } = result;
        if (error.code !== 'stale_queue_revision' && error.code !== 'stale_incarnation') {
          onRefused();
          await fail(error);
          return false;
        }
        // E10: a stale revision is never retried; a stale incarnation once, silently, when the queue is the same (QU-12).
        const fresh = await rereadAfterConflict();
        if (attempt === 0 && error.code === 'stale_incarnation' && fresh !== null && samePending(fresh, shown)) {
          incarnation = Math.max(fresh.incarnation, latestRef.current.session.incarnation, error.details.currentIncarnation ?? 0);
          continue;
        }
        onRefused();
        say({ variant: 'warning', title: T.CONFLICT_TEXT, body: conflictBody(intl, 'shuffle') });
        return false;
      }
      return false;
    },
    [api, sessionId, latestRef, fail, say, rereadAfterConflict, intl, T],
  );

  /** QU-7a: the button changes at once; the last press wins. The new order comes with the answer. */
  const setShuffle = async (enabled: boolean) => {
    const ctx = latestRef.current;
    if (!api || ctx.transportPending || !ctx.editable || readOnly || rateLimited) {
      return;
    }
    const isRunning = wantedShuffleRef.current !== null;
    wantedShuffleRef.current = enabled;
    setWantedShuffle(enabled);
    if (isRunning) {
      return;
    }
    heldRef.current = null;
    setHeldQueue(null);
    setNotice(null);
    const close = () => {
      focusTarget.current = 'shuffle';
      wantedShuffleRef.current = null;
      setWantedShuffle(null);
    };
    for (let asked: boolean | null = enabled; asked !== null; ) {
      const sent: boolean = asked;
      // A refusal closes the run before it is told; a press after that starts a new one.
      if (!(await latestRef.current.takeTurn(() => sendShuffle(sent, close)))) return;
      asked = wantedShuffleRef.current === sent ? null : wantedShuffleRef.current;
    }
    close();
  };

  /** QU-18: the pressed song is played; the mark moves with the server's answer (FR-APP-006). */
  const play = async (position: number) => {
    const ctx = latestRef.current;
    if (shuffling || ctx.transportPending || ctx.transportBlocked || !ctx.editable || readOnly || rateLimited) {
      return;
    }
    // The queue the user pressed on, never a newer one: its positions may name other songs.
    const pressed = heldRef.current ?? aheadRef.current ?? ctx.queue;
    setNotice(null);
    const run = editRun.current;
    let hasMoved = false;
    const outcome = await latestRef.current.playItem(() => {
      if (run?.isRefused) {
        // The song was pressed in an order that never came; the refusal of the edit is on screen.
        return null;
      }
      // After an edit of its own: the queue that has it. An older queue is refused by the server.
      const now = newest.current;
      const isSame = keepsRows(pressed, now);
      hasMoved = !isSame && pressed.queueRevision === now.queueRevision;
      const { queueRevision, incarnation } = isSame ? now : pressed;
      return hasMoved ? null : { position, queueRevision, incarnation };
    });
    if (outcome === 'conflict' || hasMoved) {
      say({ variant: 'warning', title: T.CHANGED_TEXT, body: conflictBody(intl, 'play') });
    } else if (outcome === 'unsupported') {
      say({ variant: 'danger', title: T.UNPLAYABLE_TEXT, body: T.NOTHING_CHANGED_TEXT });
    }
  };

  const retryRead = () => {
    void context.rereadQueue().then(() => setNotice(null));
  };

  const file = session.file;
  const canEdit = editable && !readOnly;
  // The song that plays is the server's word, also while an edit is on its way.
  const current = ahead === null ? queue : { ...ahead, currentPosition: queue.currentPosition };
  const shown = canEdit && heldQueue !== null ? heldQueue : current;
  const newerWaiting =
    canEdit && heldQueue !== null && heldQueue.queueRevision !== current.queueRevision && !sameRows(heldQueue, current);
  const total = shown.items.length;
  const upNextCount = Math.max(0, total - 1 - shown.currentPosition);
  const errorPosition = file?.lastItemError?.position;
  const skippedPosition =
    errorPosition !== undefined && errorPosition < shown.currentPosition ? errorPosition : undefined;
  // FEAT-029: the box shows the current row when the song changes and when the queue comes into the page.
  useCurrentRowInView(listRef, context.isQueueShown === false ? null : shown.currentPosition);
  // FR-AUDIO-021: a 40 px cover from the announced `coverItemId`; none, no request (a placeholder tile).
  // D-207: each row names where its file comes from, and a skipped item keeps its own error.
  const items = useMemo(() => shown.items.map((entry) => songRowOf(intl, entry)), [intl, shown.items]);

  // QU-7a: portaled into `shuffleHost`, the key row or on a phone the head of the queue; aria-disabled keeps it focusable.
  // FEAT-028: the state is the queue's `shuffle`; inert only while off with fewer than two files in the queue.
  const shuffleOn = wantedShuffle ?? context.queue.shuffle;
  const tooFew = !shuffleOn && total < 2;
  const shuffleButton = (
    <>
      {/* First: its cleanup must run before the button leaves the document. */}
      {shuffleHost ? <ShuffleFocusGuard host={shuffleHost} /> : null}
      <ShuffleKey
        ref={shuffleButtonRef}
        isOn={shuffleOn}
        hasTooFew={tooFew}
        targetName={context.originName ?? intl.formatMessage({ id: 'playback.file.thisPlayback' })}
        isInert={transportPending || transportBlocked || rateLimited}
        onPress={() => void setShuffle(!shuffleOn)}
      />
    </>
  );

  const notices = (
    <>
      {notice ? (
        <Message
          variant={notice.variant}
          title={notice.title}
          body={notice.body}
          action={notice.retry ? { label: T.TRY_AGAIN_LABEL, onPress: retryRead } : undefined}
          onDismiss={notice.retry ? undefined : () => setNotice(null)}
        />
      ) : null}
      {rateLimited ? <Message variant="warning" title={rateLimitedText(intl, remaining)} /> : null}
    </>
  );

  return (
    <section className={styles.section} aria-labelledby={headingId} data-region="queue">
      {canEdit && shuffleHost ? createPortal(shuffleButton, shuffleHost) : null}
      <div ref={headerRef} className={styles.header}>
        <h2 id={headingId} ref={headingRef} tabIndex={-1} className={styles.sectionTitle}>
          {T.QUEUE_HEADING}
        </h2>
        <div className={styles.actions}>
          {context.headTools}
          {canEdit ? (
            <AddFilesAvailabilityContext.Provider value={setAddShown}>{addFiles}</AddFilesAvailabilityContext.Provider>
          ) : null}
        </div>
      </div>
      <p className={styles.visuallyHidden}>{countLine(intl, total, upNextCount)}</p>
      {isOnPage && context.isQueueShown === false && context.noticeHost ? createPortal(notices, context.noticeHost) : notices}
      {newerWaiting && gesture !== null ? (
        <p className={styles.sectionMuted} role="status">
          {newerQueueWaitingText(intl, gesture)}
        </p>
      ) : null}
      {/* Its own scroll box, so a long queue never pushes the speakers off the page. */}
      <div ref={listRef} className={styles.scroll}>
        <QueueList
          items={items}
          currentPosition={shown.currentPosition}
          sounds={sessionWave(session) === 'moving'}
          skippedPosition={skippedPosition}
          readOnly={!canEdit}
          isBusy={canEdit && (transportPending || rateLimited || shuffling)}
          hasAddFiles={canEdit && addShown}
          onPlay={transportBlocked || rateLimited ? undefined : (position) => void play(position)}
          onGestureChange={onGestureChange}
          onMove={(from, to) => submit({ kind: 'move', from, to })}
          onRemove={(position) => submit({ kind: 'remove', position })}
        />
      </div>
      {slow ? (
        <p className={styles.sectionMuted} role="status">
          {T.SLOW_TEXT}
        </p>
      ) : null}
    </section>
  );
}
