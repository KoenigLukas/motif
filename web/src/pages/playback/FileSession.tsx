import { useTurns } from '../../hooks/useTurns';
import { useHeldAnswer } from '../../hooks/useHeldAnswer';
import { useLatest, useRateLimitCountdown, useSlow, type RateLimit } from '../../hooks/useTimers';
import { mainHeading } from '../../hooks/useFocusHelpers';
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useIntl } from 'react-intl';
import { type ApiResult, callApi, type LastItemError, type PlaybackSession, type Queue, receivedAtOf, type RepeatMode, shownTitle } from '../../api';
import type { Wish, WishAnswer } from '../../session/playbackWishes';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  ErrorAlert,
  Message,
  PlaybackProgress,
  SkeletonList,
  TransportControls,
  usePlaybackPosition,
} from '../../components';
import { apiErrorTexts, catalogueMessage, type NormalizedApiError } from '../../errors';
import { useLiveRead } from '../../hooks/useLiveRead';
import {
  filePositionLine,
  fileSessionText,
  sourceLibraryLine,
  notApplicableText,
  notConfirmedText,
  nowPlayingText,
  pausedLineText,
  skippedSummary,
  skippedText,
  sourceFailedText,
  successText,
  type FileAction,
} from './fileSessionText';
import { mayHaveRestarted, useNewestSession, useReceivedSession, type ReceivedSession } from './FileSessionStale';
import { PlayerWords } from './player/PlayerWords';
import { RepeatKey } from './player/PlayerKeys';
import { ReconnectLine } from './player/ReconnectLine';
import { KeysWithStop } from './player/StopPlace';
import styles from './FileSession.module.css';
import type { FileQueueSlotContext, QueuePlayOutcome, QueuePlayTarget, QueueReread, SessionSlotContext } from './PlaybackSessionSlots';
import { rateLimitedText } from './volumeText';
import { useLateNotice } from '../shared/useLateNotice';
import { queueAt } from './queueAt';

/** QU-4, M9: after this long a pending control says "This is taking longer than expected." */
export const SLOW_AFTER_MS = 10_000;
/** README C6: while nothing is known of the playback the session is read this often. */
const ASK_AGAIN_MS = 5000;
/** The notice of a skipped song goes by itself: its row in the queue keeps saying it. */
export const SKIPPED_SHOWN_MS = 10_000;

const PATHS = {
  pause: '/playback/sessions/{sessionId}/pause',
  resume: '/playback/sessions/{sessionId}/resume',
  next: '/playback/sessions/{sessionId}/next',
  previous: '/playback/sessions/{sessionId}/previous',
} as const;

/** The controls of the file view: the transport's, the seek of the progress slider (D-231) and a song pressed in the queue (D-238). */
type ControlAction = FileAction | 'seek' | 'playItem';

/** What a press shows at once, before the answer (ADR 0145). */
type WishAction = 'pause' | 'resume' | 'repeat';
/** What a press only shows with the answer; the pressed key spins meanwhile. */
type WaitingAction = Exclude<ControlAction, WishAction>;

const wishAction = (wish: Wish): WishAction =>
  wish.field === 'repeatMode' ? 'repeat' : wish.value === 'paused' ? 'pause' : 'resume';

interface Notice {
  readonly variant: 'danger' | 'warning';
  readonly title: string;
  readonly body?: string;
  readonly retry?: boolean;
}

interface Pair {
  readonly session: PlaybackSession;
  readonly queue: Queue | null;
}

/** The paired re-read: shown, the session gone (the view ends), or the session read failed. */
type PairRead =
  | { readonly kind: 'pair'; readonly pair: Pair }
  | { readonly kind: 'gone' }
  | { readonly kind: 'failed'; readonly error: NormalizedApiError };

const errorKey = (error: LastItemError) => `${error.position}:${error.code}:${error.fileName}`;

/** QU-5: Next ends the playback here (the last file with repeat off). */
const finishes = (session: PlaybackSession) =>
  session.file !== undefined &&
  session.file.repeatMode === 'off' &&
  session.file.currentPosition >= session.file.itemCount - 1;

/**
 * QU-5: whether the current file is the last one, from the newer of the two reads (the incarnation,
 * then the queue revision, since an edit may leave the incarnation). The session wins a tie.
 */
function isLast(session: PlaybackSession, queue: Queue | null): boolean {
  const file = session.file;
  if (!file) {
    return false;
  }
  const queueIsNewer =
    queue !== null &&
    (queue.incarnation > session.incarnation ||
      (queue.incarnation === session.incarnation && queue.queueRevision > file.queueRevision));
  return queueIsNewer
    ? queue.currentPosition >= queue.items.length - 1
    : file.currentPosition >= file.itemCount - 1;
}

/**
 * IR-AUDIO-003: the queue revision Next is bound to, from the newer of the two reads (the same rule
 * as `isLast`): another user's edit since then is refused instead of ending the playback.
 */
function nextRevision(session: PlaybackSession, queue: Queue | null): number | undefined {
  const file = session.file;
  if (!file) {
    return undefined;
  }
  return queue !== null && queue.incarnation === session.incarnation && queue.queueRevision > file.queueRevision
    ? queue.queueRevision
    : file.queueRevision;
}

/** Whether the two halves of a paired read were read at different instants. */
function halvesDiffer(session: PlaybackSession, queue: Queue): boolean {
  return (
    session.file !== undefined &&
    (session.incarnation !== queue.incarnation ||
      session.file.queueRevision !== queue.queueRevision ||
      session.file.currentPosition !== queue.currentPosition)
  );
}

/** QU-16: how often the lagging half of a paired read is read again. */
const PAIR_REREADS = 2;

/** N6: draws the transport row; when it goes with the focused button in it, focus goes to the h1. */
function TransportRow({ children }: { readonly children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const row = ref.current;
    // Runs before React takes the row out of the document, so the focus is still known.
    return () => {
      if (!row?.contains(document.activeElement)) {
        return;
      }
      window.setTimeout(() => {
        if (!document.activeElement || document.activeElement === document.body) {
          mainHeading()?.focus();
        }
      }, 0);
    };
  }, []);
  return (
    <div ref={ref} className={styles.transport}>
      {children}
    </div>
  );
}

/**
 * A stale action that still applies (QU-4): retried once with the new incarnation. `finished`: the
 * pressed Next read "Finish playback".
 */
function stillApplies(
  action: ControlAction,
  received: ReceivedSession,
  finished: boolean,
  fresh: Pair,
  positionMs: number,
  target: QueuePlayTarget | undefined,
): boolean {
  const before = received.session;
  const session = fresh.session;
  if (session.lifecycle !== 'active' || !session.file) {
    return false;
  }
  switch (action) {
    case 'pause':
      return session.sourceStatus === 'connected';
    case 'resume':
      return session.sourceStatus === 'paused';
    case 'next':
    case 'previous':
      // Otherwise someone else already moved on; moving again would skip a file nobody chose. A retry
      // of Next never ends the playback unless the button said so.
      return (
        session.file.currentPosition === before.file?.currentPosition &&
        session.file.itemCount === before.file?.itemCount &&
        !mayHaveRestarted(received, session, Date.now()) &&
        (action === 'previous' || finishes(session) === finished) &&
        (session.sourceStatus === 'connected' || session.sourceStatus === 'paused')
      );
    case 'playItem':
      // The position names the same song only in the queue it was read from.
      return (
        (fresh.queue?.queueRevision ?? session.file.queueRevision) === target?.queueRevision &&
        (session.sourceStatus === 'connected' || session.sourceStatus === 'paused')
      );
    case 'seek':
      // The position belongs to the file shown: only the same current item, its length still known.
      return (
        session.file.currentPosition === before.file?.currentPosition &&
        session.file.currentFileName === before.file?.currentFileName &&
        session.file.mediaDurationMs != null &&
        positionMs < session.file.mediaDurationMs &&
        (session.sourceStatus === 'connected' || session.sourceStatus === 'paused')
      );
    case 'repeat':
      // The user chose from the mode shown; another change of it since is theirs to see first.
      return (
        session.file.repeatMode === before.file?.repeatMode &&
        (session.sourceStatus === 'connected' || session.sourceStatus === 'paused')
      );
  }
}

/** Draws the `fileQueue` slot (C6.10); its handlers run in events only, never during render. */
function QueueSlot({
  render,
  context,
  queue,
  setQueue,
  rereadQueue,
  transportPending,
  transportBlocked,
  shuffleHost,
  headTools,
  takeTurn,
  editable,
  playItem,
}: {
  readonly render: (context: FileQueueSlotContext) => ReactNode;
  readonly context: SessionSlotContext;
  readonly queue: Queue;
  readonly setQueue: (queue: Queue) => void;
  readonly rereadQueue: () => Promise<PairRead>;
  readonly transportPending: boolean;
  readonly transportBlocked: boolean;
  readonly shuffleHost: HTMLElement | null;
  readonly headTools: ReactNode;
  readonly takeTurn: FileQueueSlotContext['takeTurn'];
  readonly editable: boolean;
  readonly playItem: FileQueueSlotContext['playItem'];
}) {
  return render({
    ...context,
    queue,
    setQueue,
    rereadQueue: async (): Promise<QueueReread> => {
      const result = await rereadQueue();
      return result.kind === 'pair'
        ? { session: result.pair.session, queue: result.pair.queue, gone: false }
        : { session: null, queue: null, gone: result.kind === 'gone' };
    },
    transportPending,
    transportBlocked,
    shuffleHost,
    headTools,
    takeTurn,
    editable,
    playItem,
  });
}

export interface FileSessionProps {
  readonly context: SessionSlotContext;
  /** The queue section (C6.10), drawn below the controls once the queue is read. */
  readonly fileQueue?: ((context: FileQueueSlotContext) => ReactNode) | undefined;
  /**
   * Where the queue region is drawn, outside the stage pane (plates with normal text). `undefined`:
   * inline after the controls; `null`: the host is not mounted yet, so the region waits.
   */
  readonly queueHost?: HTMLElement | null | undefined;
}

/**
 * FR-APP-016 (Progress): the position as the server last reported it, advanced locally only while the
 * file plays. Its own component, so the tick redraws neither the transport nor the queue.
 */
function SessionProgress({
  session,
  onSeek,
}: {
  readonly session: PlaybackSession;
  readonly onSeek: ((positionMs: number) => Promise<void>) | undefined;
}) {
  const file = session.file;
  const reportedMs = file?.mediaPositionMs ?? null;
  const positionMs = usePlaybackPosition({
    positionMs: reportedMs ?? 0,
    receivedAt: receivedAtOf(session),
    durationMs: file?.mediaDurationMs,
    playing: reportedMs !== null && session.lifecycle === 'active' && session.sourceStatus === 'connected',
    key: `${session.incarnation}|${file?.currentPosition ?? ''}`,
  });
  if (!file || reportedMs === null) {
    return null;
  }
  return (
    <PlaybackProgress
      trackKey={`${session.incarnation}|${file.currentPosition}`}
      positionMs={positionMs}
      durationMs={file.mediaDurationMs}
      fileName={shownTitle(file.currentTitle, file.currentFileName)}
      onSeek={onSeek}
      seekKey={`${file.currentPosition}|${file.currentFileName}`}
      className={styles.progress}
    />
  );
}

/**
 * The file part of the session view (CD6 queue QU-1 to QU-6, QU-13, QU-14; E1 to E9): Now playing,
 * Previous, Pause or Resume, Next or Finish playback, Repeat, the place of Shuffle (FileQueue draws
 * it there), the skipped-file notice, and the place of the queue.
 * The session and the queue are read together. Pause, Resume and Repeat show at once and go back when
 * they are refused (ADR 0145); every other result is the server's answer (FR-APP-006). One request per
 * session is in flight, a press meanwhile takes its turn, and a `stale_incarnation` is retried once only
 * when the action still applies (IR-AUDIO-003).
 */
export function FileSession({ context, fileQueue, queueHost }: FileSessionProps) {
  const intl = useIntl();
  const T = fileSessionText(intl);
  const { api, refreshMe, wishes, held } = useSession();
  const latest = useLatest(context);
  const received = useReceivedSession(wishes.confirmed(context.session));
  const { newest, note } = useNewestSession(wishes.confirmed(context.session));
  const { session, originName, isPhone = false } = context;
  const sessionId = session.id;
  const file = session.file;
  const queueHeadingId = useId();
  /** The first place of the transport row: FileQueue draws Shuffle there (FEAT-025). */
  const [shuffleHost, setShuffleHost] = useState<HTMLElement | null>(null);

  const [readQueueState, setReadQueue] = useState<Queue | null>(() => held.queues.get(sessionId) ?? null);
  const queue = readQueueState && queueAt(readQueueState, wishes.confirmed(session));
  if (queue !== readQueueState) setReadQueue(queue);
  /** Keeps the rows that did not change, so that the list draws none of them again. */
  const askQueue = useHeldAnswer(held.queues.of(sessionId));
  /** What was held is read again once; from then on another song alone needs no read (`queueAt`). */
  const hasReadQueue = useRef(false);
  const [queueError, setQueueError] = useState<NormalizedApiError | null>(null);
  const queueRef = useLatest(queue);
  const queueSeq = useRef(0);

  const [pending, setPending] = useState<WaitingAction | null>(null);
  const pendingRef = useRef(false);
  const [isWishing, setIsWishing] = useState(false);
  const takeTurn = useTurns();
  const [notice, setNotice] = useState<Notice | null>(null);
  const late = useLateNotice();
  /** Here, or as a toast once the user has switched to another playback. */
  const say = useCallback((next: Notice) => late.report(latest.current.session, next, setNotice), [late, latest]);
  // E4, E6: the controls are removed for the session read after the refusal; a newer read (a
  // `rights` or `playbackSession` event) brings them back if the server still offers them.
  const [removedFor, setRemovedFor] = useState<PlaybackSession | null>(null);
  const removed = removedFor !== null && removedFor === wishes.confirmed(session);
  const [blocked, setBlocked] = useState(false);
  const [rateLimit, setRateLimit] = useState<RateLimit | null>(null);
  const remaining = useRateLimitCountdown(rateLimit, () => setRateLimit(null));
  const slow = useSlow(pending !== null || isWishing, SLOW_AFTER_MS);

  // QU-13: the item errors this tab saw, and the one dismissed (hidden for this tab).
  const [seenErrors, setSeenErrors] = useState<readonly LastItemError[]>([]);
  const [lastErrorKey, setLastErrorKey] = useState<string | null>(null);
  const [dismissedKey, setDismissedKey] = useState<string | null>(null);
  const itemError = file?.lastItemError ?? null;
  const currentErrorKey = itemError ? errorKey(itemError) : null;
  if (currentErrorKey !== lastErrorKey) {
    // Adjusting state while rendering: a new error joins the list once.
    setLastErrorKey(currentErrorKey);
    if (itemError && !seenErrors.some((seen) => errorKey(seen) === currentErrorKey)) {
      setSeenErrors([...seenErrors, itemError]);
    }
  }
  useEffect(() => {
    if (currentErrorKey === null) return undefined;
    const timer = window.setTimeout(() => setDismissedKey(currentErrorKey), SKIPPED_SHOWN_MS);
    return () => window.clearTimeout(timer);
  }, [currentErrorKey]);

  const acceptQueue = useCallback(
    (next: Queue) => {
      queueSeq.current += 1;
      setReadQueue(askQueue().accept(next));
      setQueueError(null);
    },
    [askQueue],
  );

  /** getQueue (QU-1, QU-16); a lagging answer is read again once. */
  const readQueue = useCallback(async (): Promise<ApiResult<unknown>> => {
    if (!api) {
      return { ok: true, status: 200, data: null };
    }
    let result: ApiResult<Queue> | null = null;
    for (let attempt = 0; attempt < 2; attempt += 1) {
      const seq = ++queueSeq.current;
      const turn = askQueue();
      result = await callApi(() =>
        api.client.GET('/playback/sessions/{sessionId}/queue', { params: { path: { sessionId } } }),
      );
      if (seq !== queueSeq.current) {
        return result;
      }
      if (!result.ok) {
        const { error } = result;
        if (!turn.keepsAfter(error)) setReadQueue(null);
        if (error.code === 'not_found' || error.code === 'session_not_active') {
          // The session read tells the end (E3, E5).
          latest.current.refresh();
        } else {
          setQueueError(error);
        }
        return result;
      }
      setReadQueue(turn.accept(result.data));
      setQueueError(null);
      const held = latest.current.session.file;
      if (held && result.data.queueRevision < held.queueRevision && attempt === 0) {
        continue;
      }
      if (held && result.data.incarnation > latest.current.session.incarnation) {
        latest.current.refresh();
      }
      return result;
    }
    return result ?? { ok: true, status: 200, data: null };
  }, [api, sessionId, latest, askQueue]);

  // The queue is read on entry and again whenever the session shows another revision, or a file it cannot tell.
  const queueRevision = file?.queueRevision;
  const currentPosition = file?.currentPosition;
  useEffect(() => {
    const shown = queueRef.current;
    if (hasReadQueue.current && shown?.queueRevision === queueRevision && shown?.currentPosition === currentPosition) {
      return;
    }
    hasReadQueue.current = true;
    void Promise.resolve().then(readQueue);
  }, [queueRevision, currentPosition, readQueue, queueRef]);

  /**
   * The session and the queue, read together (QU-4, QU-16). When the two halves show another
   * incarnation, queue revision or current file (read at different instants), the lagging half is
   * read again, at most `PAIR_REREADS` times, before the screen updates.
   */
  const rereadPair = useCallback(async (): Promise<PairRead> => {
    if (!api) {
      return { kind: 'gone' };
    }
    const seq = ++queueSeq.current;
    const turn = askQueue();
    const readSession = () =>
      callApi(() => api.client.GET('/playback/sessions/{sessionId}', { params: { path: { sessionId } } }));
    const readQueueOnly = () =>
      callApi(() => api.client.GET('/playback/sessions/{sessionId}/queue', { params: { path: { sessionId } } }));
    let [read, queueRead] = await Promise.all([readSession(), readQueueOnly()]);
    for (
      let left = PAIR_REREADS;
      left > 0 && read.ok && queueRead.ok && halvesDiffer(read.data, queueRead.data);
      left -= 1
    ) {
      const fresh = queueRead.data;
      const sessionLags =
        read.data.incarnation < fresh.incarnation ||
        (read.data.incarnation === fresh.incarnation && (read.data.file?.queueRevision ?? 0) < fresh.queueRevision);
      if (sessionLags) {
        read = await readSession();
      } else {
        queueRead = await readQueueOnly();
      }
    }
    if (seq === queueSeq.current) {
      if (queueRead.ok) {
        setReadQueue(turn.accept(queueRead.data));
        setQueueError(null);
      } else {
        if (!turn.keepsAfter(queueRead.error)) setReadQueue(null);
        if (queueRead.error.code !== 'not_found' && queueRead.error.code !== 'session_not_active') setQueueError(queueRead.error);
      }
    }
    const ctx = latest.current;
    if (!read.ok) {
      if (read.error.code === 'not_found') {
        ctx.markGone();
        return { kind: 'gone' };
      }
      return { kind: 'failed', error: read.error };
    }
    note(read.data);
    ctx.setSession(read.data);
    if (read.data.lifecycle === 'ending') {
      ctx.markEnded();
      return { kind: 'gone' };
    }
    return { kind: 'pair', pair: { session: read.data, queue: queueRead.ok ? queueRead.data : null } };
  }, [api, sessionId, latest, note, askQueue]);

  // `queue` events for this session (live-updates `queue` row, G10): the paired read, silent.
  useLiveRead({
    resourceTypes: ['queue'],
    match: (event) => event.resourceId === undefined || event.resourceId === sessionId,
    read: async (): Promise<ApiResult<unknown>> => {
      const result = await rereadPair();
      return result.kind === 'failed' ? { ok: false, error: result.error } : { ok: true, status: 200, data: null };
    },
  });

  /** E1 to E9: the answer of a refused control (after a stale retry, E2 is handled by the caller). */
  const fail = useCallback(
    async (action: ControlAction, error: NormalizedApiError) => {
      const ctx = latest.current;
      const nodeFault = error.code === 'node_refused' || error.code === 'node_timeout';
      if (!nodeFault && (error.kind === 'network' || error.status >= 500)) {
        // README C6, C8: nothing is claimed; the state is re-read before a repeat is offered.
        say({
          variant: 'danger',
          title: apiErrorTexts(intl, error).message,
          body: apiErrorTexts(intl, error).recovery ?? undefined,
          retry: true,
        });
        setBlocked(true);
        const fresh = await rereadPair();
        if (fresh.kind === 'pair') {
          setBlocked(false);
        }
        return;
      }
      /** E4, E6: re-read, then keep the controls removed for that read (D-5). */
      const removeControls = async () => {
        const fresh = await rereadPair();
        setRemovedFor(fresh.kind === 'pair' ? fresh.pair.session : wishes.confirmed(latest.current.session));
      };
      switch (error.code) {
        case 'node_refused':
        case 'node_timeout': {
          const ids = error.details.speakerIds ?? [];
          const names = ids
            .map((id) => ctx.session.members.find((member) => member.speaker.id === id)?.speaker.name)
            .filter((name): name is string => name !== undefined);
          say({
            variant: 'danger',
            title:
              action === 'seek'
                ? intl.formatMessage(
                    { id: 'playback.file.notConfirmedSeek' },
                    {
                      who: names.length > 0 ? intl.formatList(names, { type: 'conjunction' }) : intl.formatMessage({ id: 'playback.file.aSpeaker' }),
                      count: Math.max(names.length, 1),
                    },
                  )
                : notConfirmedText(intl, action === 'playItem' ? 'next' : action, names),
          });
          const fresh = await rereadPair();
          if (fresh.kind === 'pair' && ids.length > 0) {
            latest.current.markUnconfirmed(ids, fresh.pair.session.incarnation);
          }
          return;
        }
        case 'rate_limited': {
          const seconds = error.details.retryAfterSeconds ?? 1;
          const setAt = Date.now();
          setRateLimit({ until: setAt + seconds * 1000, setAt });
          if (!late.isHere()) say({ variant: 'warning', title: rateLimitedText(intl, seconds) });
          return;
        }
        case 'not_found':
          // E5: ended, or Use on the origin is gone (indistinguishable, FR-PERM-004).
          void refreshMe();
          ctx.markGone();
          return;
        case 'library_unavailable':
        case 'seek_unavailable':
          // No file could be checked in time (FR-AUDIO-017), or the file's length is no longer known
          // (D-231): nothing changed; the re-read shows the state.
          say({ variant: 'danger', title: apiErrorTexts(intl, error).message });
          await rereadPair();
          return;
        case 'session_not_active':
          // E3: the re-read shows stopping or the ended state; never ended before the server says so.
          say({ variant: 'danger', title: apiErrorTexts(intl, error).message });
          ctx.refresh();
          return;
        case 'forbidden':
          // E4: the right is gone; controls removed, rights and the session re-read, no success.
          setRemovedFor(wishes.confirmed(ctx.session));
          say({ variant: 'danger', title: apiErrorTexts(intl, error).message });
          void refreshMe();
          await removeControls();
          return;
        case 'wrong_source':
          // E6: an interface defect; the file controls go and the session is re-read.
          setRemovedFor(wishes.confirmed(ctx.session));
          say({ variant: 'danger', title: apiErrorTexts(intl, error).message });
          await removeControls();
          return;
        default:
          if (error.status === 409) {
            // E7: a state the contract names no code for; the real state is shown, no retry.
            say({ variant: 'danger', title: T.REFUSED_TEXT });
            await rereadPair();
            return;
          }
          // E8 (invalid_request, README C9) and any other refusal.
          say({ variant: 'danger', title: apiErrorTexts(intl, error).message, body: apiErrorTexts(intl, error).recovery ?? undefined });
      }
    },
    [latest, late, say, rereadPair, refreshMe, wishes, intl, T],
  );

  /** One request with its stale retry; `saidFinish` is what the key of Next said at the press. Tells `onWish` how a wish went; its caller holds the turn. */
  const request = useCallback(
    async (action: ControlAction, mode: RepeatMode = 'off', positionMs = 0, target?: QueuePlayTarget, onWish?: (answer: WishAnswer) => void, saidFinish?: boolean): Promise<QueuePlayOutcome> => {
      if (!api) {
        return;
      }
      const before = newest.current;
      const beforeQueue = queueRef.current;
      const beforeRead: ReceivedSession =
        received.current?.session === before ? received.current : { session: before, at: Date.now() };
      const wasLast = isLast(before, beforeQueue);
      const finished = wasLast && before.file?.repeatMode === 'off';
      if (action === 'next' && saidFinish !== undefined && saidFinish !== finished) {
        // QU-5: what ran before this turn changed what Next does, such as a refused Repeat, whose notice stays.
        setNotice((shown) => shown ?? { variant: 'warning', title: catalogueMessage(intl, 'stale_incarnation') });
        return;
      }
      setNotice(null);
      // Pause and Resume mean the same whatever moved on, and a pressed song is bound to the queue
      // shown. The others are bound to the session whose repeat mode and position are shown, never to a
      // newer queue (QU-5: Next must not end unannounced).
      const boundToSession = action !== 'pause' && action !== 'resume' && action !== 'playItem';
      const queueIncarnation = beforeQueue?.incarnation ?? 0;
      let incarnation = boundToSession
        ? before.incarnation
        : Math.max(before.incarnation, target?.incarnation ?? queueIncarnation);
      let revision = nextRevision(before, beforeQueue);
      for (let attempt = 0; attempt < 2; attempt += 1) {
        // A newer queue already shows that the session moved on: read first, as after a stale answer.
        const knownStale = attempt === 0 && boundToSession && queueIncarnation > before.incarnation;
        const result = knownStale
          ? null
          : await callApi(() =>
              action === 'repeat'
                ? api.client.PUT('/playback/sessions/{sessionId}/repeat', {
                    params: { path: { sessionId } },
                    body: { incarnation, mode },
                  })
                : action === 'playItem'
                  ? api.client.POST('/playback/sessions/{sessionId}/play-item', {
                      params: { path: { sessionId } },
                      body: { incarnation, queueRevision: target!.queueRevision, position: target!.position },
                    })
                : action === 'seek'
                  ? api.client.POST('/playback/sessions/{sessionId}/seek', {
                      params: { path: { sessionId } },
                      body: { incarnation, positionMs },
                    })
                  : api.client.POST(PATHS[action], {
                    params: { path: { sessionId } },
                    body: action === 'next' && revision !== undefined ? { incarnation, queueRevision: revision } : { incarnation },
                  }),
            );
        const ctx = latest.current;
        if (result?.ok) {
          const data = result.data;
          note(data);
          if (action === 'next' && (data.lifecycle === 'stopping' || data.lifecycle === 'ending')) {
            // QU-5: this tab's Next at the last song ends the playback.
            ctx.setSession(data);
            ctx.markFinishing(data.lifecycle === 'ending');
            return;
          }
          ctx.setSession(data);
          onWish?.({ session: data, accepted: true });
          // A seek says nothing: the slider shows the returned position. A pressed song is named even
          // when it has the name of the one before (a file queued twice).
          const text =
            action === 'seek'
              ? null
              : action === 'playItem'
                ? nowPlayingText(intl, data)
                : successText(intl, action, before, data);
          if (text) {
            ctx.announce(text);
          }
          return;
        }
        if (action === 'playItem' && result !== null && result.error.code === 'item_unsupported') {
          return 'unsupported';
        }
        // A position of an older queue may name another song: never retried, the new queue is shown.
        if (action === 'playItem' && result !== null && result.error.code === 'stale_queue_revision') {
          await rereadPair();
          return 'conflict';
        }
        // IR-AUDIO-003: a Next refused as `stale_queue_revision` is handled as a stale incarnation.
        const staleCode = result !== null && (result.error.code === 'stale_incarnation' || (action === 'next' && result.error.code === 'stale_queue_revision'));
        if (result !== null && !staleCode) {
          // What was read shows again before the refusal is told.
          if (onWish) wishes.drop(sessionId);
          await fail(action, result.error);
          return;
        }
        const staleTitle =
          result === null || result.error.code === 'stale_queue_revision'
            ? catalogueMessage(intl, 'stale_incarnation')
            : apiErrorTexts(intl, result.error).message;
        // E2: re-read the session and the queue, then retry once only if the action still applies.
        const reread = await rereadPair();
        if (reread.kind === 'gone') {
          return;
        }
        if (reread.kind === 'failed') {
          // README C6, C8: the re-read had no answer; nothing is claimed and Retry re-reads.
          say({
            variant: 'danger',
            title: apiErrorTexts(intl, reread.error).message,
            body: apiErrorTexts(intl, reread.error).recovery ?? undefined,
            retry: true,
          });
          setBlocked(true);
          return;
        }
        const fresh = reread.pair;
        if (attempt > 0) {
          say({ variant: 'warning', title: staleTitle });
          return;
        }
        if (action === 'playItem') {
          if ((fresh.queue?.queueRevision ?? fresh.session.file?.queueRevision) !== target!.queueRevision) {
            return 'conflict';
          }
          if (!stillApplies(action, beforeRead, finished, fresh, positionMs, target)) {
            say({ variant: 'warning', title: staleTitle });
            return;
          }
        }
        const grew = wasLast && fresh.queue !== null && fresh.queue.items.length > (before.file?.currentPosition ?? 0) + 1;
        if (action !== 'playItem' && (!stillApplies(action, beforeRead, finished, fresh, positionMs, target) || (action === 'next' && grew))) {
          const text =
            (action === 'next' && grew) || action === 'seek' ? null : notApplicableText(intl, action, before, fresh.session);
          if (text) {
            ctx.announce(text);
          } else if ((action === 'next' || action === 'previous' || action === 'seek') && fresh.session.lifecycle === 'active' && !grew) {
            // The same file, but another queue, a restart or another meaning of Next: say why nothing happened.
            say({ variant: 'warning', title: staleTitle });
          }
          onWish?.({ session: fresh.session, accepted: false });
          return;
        }
        // The re-read is newer than the refusal's `details.currentIncarnation`.
        incarnation = boundToSession
          ? fresh.session.incarnation
          : Math.max(fresh.session.incarnation, fresh.queue?.incarnation ?? 0);
        revision = nextRevision(fresh.session, fresh.queue);
      }
    },
    [api, sessionId, latest, received, newest, note, queueRef, rereadPair, fail, say, wishes, intl],
  );

  /** An action whose result only the server knows: the pressed key spins until the answer. */
  const run = useCallback(
    async (action: WaitingAction, positionMs = 0, target?: () => QueuePlayTarget | null): Promise<QueuePlayOutcome> => {
      if (!api || pendingRef.current) {
        return;
      }
      pendingRef.current = true;
      setPending(action);
      setNotice(null);
      const { session: shown } = latest.current;
      const saidFinish = isLast(shown, queueRef.current) && shown.file?.repeatMode === 'off';
      try {
        return await takeTurn(async () => {
          const song = target?.();
          return song === null ? undefined : request(action, 'off', positionMs, song, undefined, saidFinish);
        });
      } finally {
        pendingRef.current = false;
        setPending(null);
      }
    },
    [api, latest, queueRef, takeTurn, request],
  );

  /** Pause, Resume and Repeat (ADR 0145): shown at once, sent in turn; a press meanwhile changes what is sent next. */
  const wish = useCallback(
    (next: Wish) => {
      if (!api || pendingRef.current) {
        return;
      }
      const running = wishes.want(sessionId, next, (asked) =>
        takeTurn(async () => {
          let answer: WishAnswer | null = null;
          const mode = asked.field === 'repeatMode' ? asked.value : 'off';
          await request(wishAction(asked), mode, 0, undefined, (given) => (answer = given));
          return answer;
        }),
      );
      if (running) {
        setIsWishing(true);
        void running.then(() => setIsWishing(false));
      }
    },
    [api, sessionId, wishes, takeTurn, request],
  );

  /** A song pressed in the queue (D-238), through `run`; FileQueue offers it only while the transport takes a press. */
  const playItem = useCallback((target: () => QueuePlayTarget | null) => run('playItem', 0, target), [run]);

  /** The progress slider's seek (D-231): one request per key run or drag, through `run`. */
  const seek = useCallback(async (positionMs: number) => {
    await run('seek', positionMs);
  }, [run]);

  const retryRead = useCallback(() => {
    void rereadPair().then((fresh) => {
      if (fresh.kind === 'pair') {
        setBlocked(false);
        setNotice(null);
      }
    });
  }, [rereadPair]);
  // The keys wait for the server's word: asked again by itself, so they are back with the connection.
  useEffect(() => {
    if (!blocked) return undefined;
    const timer = setInterval(retryRead, ASK_AGAIN_MS);
    return () => clearInterval(timer);
  }, [blocked, retryRead]);

  if (!file) {
    return null;
  }

  const sourceFailed = session.sourceStatus === 'source_error';
  const paused = session.lifecycle === 'active' && session.sourceStatus === 'paused';
  const targetName = originName ?? intl.formatMessage({ id: 'playback.file.thisPlayback' });
  const isLastItem = isLast(session, queue);
  const pausedLine = paused ? pausedLineText(intl, wishes.confirmed(session) === session ? file.mediaPositionMs : null) : null;
  // QU-4: enabled only for `active` with `connected` or `paused`; otherwise disabled with the reason.
  const controllable =
    session.lifecycle === 'active' && (session.sourceStatus === 'connected' || session.sourceStatus === 'paused');
  const unreachable = session.lifecycle === 'active' && session.sourceStatus === 'reconnect_wait';
  const disabledReason = !controllable
    ? unreachable
      ? T.UNREACHABLE_REASON
      : T.STARTING_REASON
    : rateLimit !== null
      ? rateLimitedText(intl, remaining)
      : blocked
        ? T.BLOCKED_REASON
        : undefined;
  // D-231: seeking is offered where Pause is (not while another control runs) for a known duration.
  const seekOffered =
    !removed &&
    disabledReason === undefined &&
    (pending === null || pending === 'seek') &&
    file.mediaDurationMs != null;
  const showSkipped =
    itemError !== null && !sourceFailed && currentErrorKey !== dismissedKey && itemError.position !== file.currentPosition;

  const noticeAlert = notice ? (
    <Message
      variant={notice.variant}
      title={notice.title}
      body={notice.body}
      action={notice.retry ? { label: intl.formatMessage({ id: 'common.action.retry' }), onPress: retryRead } : undefined}
      onDismiss={notice.retry ? undefined : () => setNotice(null)}
    />
  ) : null;

  if (sourceFailed) {
    // QU-13: the active source failed; ending follows. Stop is the only control.
    return (
      <section className={styles.section} aria-labelledby={context.headingId}>
        <PlayerWords session={session} attachStop={isPhone ? context.attachStop : undefined} />
        <Alert variant="danger" title={sourceFailedText(intl, file)} />
        <KeysWithStop context={context}>{context.keyStart}</KeysWithStop>
      </section>
    );
  }

  const queueRegion = (
    <div data-region="file-queue" className={styles.queueRegion}>
      {queue === null ? (
        <section className={styles.section} aria-labelledby={queueHeadingId}>
          <h2 id={queueHeadingId} className={styles.sectionTitle}>
            {intl.formatMessage({ id: 'playback.queue.heading' })}
          </h2>
          {queueError ? (
            <ErrorAlert error={queueError} missing={T.QUEUE_FAILED_TEXT} onRetry={() => void readQueue()} fills />
          ) : (
            <SkeletonList
              statusText={intl.formatMessage({ id: 'playback.file.loadingQueue' })}
              slowMessage={intl.formatMessage({ id: 'playback.queue.slow' })}
              rows={3}
              onRetry={() => void readQueue()}
            />
          )}
        </section>
      ) : (
        <>
          {queueError ? (
            <ErrorAlert error={queueError} missing={T.QUEUE_FAILED_TEXT} onRetry={() => void readQueue()} />
          ) : null}
          {fileQueue ? (
            <QueueSlot
              render={fileQueue}
              context={context}
              queue={queue}
              setQueue={acceptQueue}
              rereadQueue={rereadPair}
              transportPending={pending !== null}
              transportBlocked={disabledReason !== undefined}
              shuffleHost={shuffleHost}
              headTools={
                isPhone && !removed ? (
                  <>
                    <span ref={setShuffleHost} className={styles.shuffleHost} data-region="shuffle" />
                    <RepeatKey
                      mode={file.repeatMode}
                      targetName={targetName}
                      isInert={disabledReason !== undefined || pending !== null}
                      onRepeat={(mode) => wish({ field: 'repeatMode', value: mode })}
                    />
                  </>
                ) : undefined
              }
              takeTurn={takeTurn}
              editable={session.lifecycle === 'active' && !removed}
              playItem={playItem}
            />
          ) : null}
        </>
      )}
    </div>
  );

  const transport = removed ? null : (
    <TransportRow>
      <TransportControls
        mode={paused ? 'paused' : 'playing'}
        targetName={targetName}
        isLastItem={isLastItem}
        pending={pending === 'next' || pending === 'previous' ? pending : null}
        disabledReason={disabledReason}
        isSlow={slow}
        isInert={pending === 'seek' || pending === 'playItem'}
        repeatMode={file.repeatMode}
        shuffleSlot={
          isPhone ? undefined : <span ref={setShuffleHost} className={styles.shuffleHost} data-region="shuffle" />
        }
        onPrevious={() => void run('previous')}
        onRepeat={isPhone ? undefined : (mode) => wish({ field: 'repeatMode', value: mode })}
        onPause={() => wish({ field: 'sourceStatus', value: 'paused' })}
        onResume={() => wish({ field: 'sourceStatus', value: 'connected' })}
        onNext={() => void run('next')}
      />
    </TransportRow>
  );
  return (
    <>
      <section className={styles.section} aria-labelledby={context.headingId} data-region="file-now-playing">
        <PlayerWords session={session} attachStop={isPhone ? context.attachStop : undefined} />
        {queue !== null ? (
          <p className={styles.visuallyHidden}>{filePositionLine(intl, file.currentPosition, queue.items.length)}</p>
        ) : null}
        {/* What happened to the music stands between the artist and the line of the song. */}
        {noticeAlert}
        {unreachable ? <ReconnectLine session={session} /> : null}
        {showSkipped && itemError ? (
          <Alert
            variant="info"
            title={skippedText(intl, itemError)}
            onDismiss={() => setDismissedKey(currentErrorKey)}
          />
        ) : null}
        {seenErrors.length > 1 ? (
          <details className={styles.skippedList}>
            <summary>{skippedSummary(intl, seenErrors.length)}</summary>
            <ul>
              {seenErrors.map((seen) => (
                <li key={errorKey(seen)}>{shownTitle(seen.title, seen.fileName)}</li>
              ))}
            </ul>
          </details>
        ) : null}
        <SessionProgress session={session} onSeek={seekOffered ? seek : undefined} />
        <KeysWithStop context={context}>
          <div className={styles.keyRow} data-region="transport">
            {context.keyStart}
            <div className={styles.middle}>{transport}</div>
            {context.keyEnd}
          </div>
        </KeysWithStop>
        {pausedLine ? <p className={styles.visuallyHidden}>{pausedLine}</p> : null}
      </section>
      {file.libraryName && context.libraryHost
        ? createPortal(sourceLibraryLine(intl, file.libraryName, file.folderNames), context.libraryHost)
        : null}

      {/* The queue region (C6.10) is drawn where the page has room for it. */}
      {queueHost === undefined ? queueRegion : queueHost ? createPortal(queueRegion, queueHost) : null}
    </>
  );
}
