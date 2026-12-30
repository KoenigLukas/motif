import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { callApi, noClient, type ApiResult, type PlaybackSession, type Queue } from '../../api';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { useHeldAnswer } from '../../hooks/useHeldAnswer';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useLatest } from '../../hooks/useTimers';
import { useSession } from '../../session/SessionContext';
import { conflictBody, queueText } from '../playback/fileQueueText';
import { queueAt } from '../playback/queueAt';
import { notConfirmedText } from '../playback/fileSessionText';
import { playbackAbilities } from '../playback/player/PlaybackBarAbilities';
import { volumeText } from '../playback/volumeText';
import { useLateNotice } from './useLateNotice';

/** Why a pressed song does not play. */
export interface QueueProblem {
  readonly variant: 'danger' | 'warning';
  readonly title: string;
  readonly body?: string | undefined;
}

export interface SessionQueue {
  /** Whether the playback has a queue at all; music from a phone has none. */
  readonly hasQueue: boolean;
  /** The queue as the server last returned it; null until the first answer. */
  readonly queue: Queue | null;
  /** The position of the song that plays. */
  readonly currentPosition: number;
  /** The queue could not be read and none is shown. */
  readonly error: NormalizedApiError | null;
  readonly retry: () => void;
  /** Plays a song of the queue (D-238); null while the playback takes no such press. */
  readonly play: ((position: number) => void) | null;
  readonly isPending: boolean;
  readonly problem: QueueProblem | null;
  readonly dismissProblem: () => void;
}

function pressProblem(intl: IntlShape, error: NormalizedApiError, session: PlaybackSession): QueueProblem {
  const T = queueText(intl);
  switch (error.code) {
    case 'item_unsupported':
      return { variant: 'danger', title: T.UNPLAYABLE_TEXT, body: T.NOTHING_CHANGED_TEXT };
    case 'stale_queue_revision':
    case 'stale_incarnation':
      return { variant: 'warning', title: T.CHANGED_TEXT, body: conflictBody(intl, 'play') };
    case 'node_refused':
    case 'node_timeout': {
      const ids = error.details.speakerIds ?? [];
      const names = session.members.filter(({ speaker }) => ids.includes(speaker.id)).map(({ speaker }) => speaker.name);
      return { variant: 'danger', title: notConfirmedText(intl, 'next', names) };
    }
    case 'not_found':
      return { variant: 'danger', title: volumeText(intl).ENDED_TEXT };
    default: {
      const texts = apiErrorTexts(intl, error);
      return { variant: 'danger', title: texts.message, body: texts.recovery ?? undefined };
    }
  }
}

/**
 * The queue of a playback to read along and to play from, without editing: read again when the playback
 * shows another song or revision and on `queue` events. A pressed song is bound to the queue shown;
 * the mark moves with the server's answer (FR-APP-006). Give the component that calls it the session ID
 * as its key. An answer that comes after it has gone is told as a toast with the place.
 */
export function useSessionQueue(session: PlaybackSession): SessionQueue {
  const intl = useIntl();
  const { api, shellReads, refreshMe, held } = useSession();
  const late = useLateNotice();
  const latest = useLatest(session);
  const sessionId = session.id;
  // The revision tells whether there is a queue and which one; it decides on no cover and no button.
  const revision = session.file?.queueRevision;
  const sessionPosition = session.file?.currentPosition;
  const hasQueue = revision !== undefined;

  const [queue, setQueue] = useState<Queue | null>(() => held.queues.get(sessionId) ?? null);
  const shown = queue && queueAt(queue, session);
  if (shown !== queue) setQueue(shown);
  /** What was held is read again once; from then on another song alone needs no read (`queueAt`). */
  const hasRead = useRef(false);
  const ask = useHeldAnswer(held.queues.of(sessionId));
  const [error, setError] = useState<NormalizedApiError | null>(null);
  const [isPending, setIsPending] = useState(false);
  const [problem, setProblem] = useState<QueueProblem | null>(null);
  const pendingRef = useRef(false);
  const readSeq = useRef(0);

  const read = useCallback(async (): Promise<ApiResult<Queue>> => {
    if (!api) {
      return noClient();
    }
    const seq = ++readSeq.current;
    const turn = ask();
    const result = await callApi(() =>
      api.client.GET('/playback/sessions/{sessionId}/queue', { params: { path: { sessionId } } }),
    );
    if (seq === readSeq.current) {
      if (result.ok) {
        setQueue(turn.accept(result.data));
        setError(null);
        return result;
      }
      if (!turn.keepsAfter(result.error)) setQueue(null);
      if (result.error.code !== 'not_found' && result.error.code !== 'session_not_active') {
        // The end of the playback comes with the shell's own read.
        setError(result.error);
      }
    }
    return result;
  }, [api, sessionId, ask]);

  const isCurrent = shown !== null && shown.queueRevision === revision && shown.currentPosition === sessionPosition;
  const isCurrentRef = useLatest(isCurrent);
  useEffect(() => {
    if (!hasQueue || (hasRead.current && isCurrentRef.current)) return;
    hasRead.current = true;
    void Promise.resolve().then(read);
  }, [hasQueue, revision, sessionPosition, read, isCurrentRef]);
  useLiveRead({
    resourceTypes: ['queue'],
    match: (event) => hasQueue && (event.resourceId === undefined || event.resourceId === sessionId),
    read,
    onNotFound: () => undefined,
  });

  const play = async (position: number): Promise<void> => {
    if (!api || queue === null || pendingRef.current) {
      return;
    }
    pendingRef.current = true;
    setIsPending(true);
    setProblem(null);
    // The queue the user pressed on, never a newer one: its positions may name other songs.
    const { queueRevision } = queue;
    const send = (incarnation: number) =>
      callApi(() =>
        api.client.POST('/playback/sessions/{sessionId}/play-item', {
          params: { path: { sessionId } },
          body: { incarnation, queueRevision, position },
        }),
      );
    let result = await send(Math.max(session.incarnation, queue.incarnation));
    if (!result.ok && result.error.code === 'stale_incarnation') {
      // Something else changed, a pause for example: once more, if the queue is still the one shown.
      const fresh = await read();
      if (fresh.ok && fresh.data.queueRevision === queueRevision) {
        result = await send(Math.max(fresh.data.incarnation, result.error.details.currentIncarnation ?? 0));
      }
    }
    if (!result.ok && (result.error.code === 'forbidden' || result.error.code === 'not_found')) {
      void refreshMe();
    }
    if (!result.ok) {
      late.report(latest.current, pressProblem(intl, result.error, latest.current), setProblem);
    }
    await Promise.all([shellReads.sessions(), late.isHere() ? read() : null]);
    pendingRef.current = false;
    if (late.isHere()) setIsPending(false);
  };

  // Both reads name the current song; the one of the newer state wins.
  const sessionIsNewer = queue === null || (queue.queueRevision === revision && session.incarnation >= queue.incarnation);
  return {
    hasQueue,
    queue: hasQueue ? queue : null,
    currentPosition: (sessionIsNewer ? sessionPosition : undefined) ?? queue?.currentPosition ?? 0,
    error: queue === null ? error : null,
    retry: () => {
      setError(null);
      void read();
    },
    play: playbackAbilities(session).toggle !== null && !isPending ? (position) => void play(position) : null,
    isPending,
    problem,
    dismissProblem: () => setProblem(null),
  };
}

/** The gap between two rows of QueueList. */
const ROW_GAP = 4;

/**
 * Scrolls the queue's own box so that the current row is in view with one played row above it, when the
 * current song changes and on the first draw; the page does not move (FEAT-029). `box` holds a
 * QueueList. The scroll is instant and checked once more, and the user's own scrolling ends the attempts.
 */
export function useCurrentRowInView(box: RefObject<HTMLElement | null>, currentPosition: number | null): void {
  useLayoutEffect(() => {
    const element = box.current;
    if (element === null || currentPosition === null) return undefined;
    let attempts = 0;
    let isChecked = false;
    let timer: number | undefined;
    const stop = () => window.clearTimeout(timer);
    const userInput = ['wheel', 'touchmove', 'pointerdown', 'keydown'] as const;
    userInput.forEach((name) => element.addEventListener(name, stop, { passive: true }));
    const place = () => {
      const grid = element.querySelector<HTMLElement>('[role="grid"]');
      const rows = [...(grid?.querySelectorAll<HTMLElement>('[role="row"][data-key]') ?? [])];
      const row = rows.find((entry) => entry.dataset.key === String(currentPosition));
      // The scroller is the first of the list and its ancestors, up to the box, that scrolls.
      let scroller: HTMLElement | null = grid;
      while (scroller && scroller !== element && scroller.scrollHeight <= scroller.clientHeight) {
        scroller = scroller.parentElement;
      }
      if (!row) {
        // A windowed list draws only the rows in view: go by the distance from the nearest one and look again.
        const distance = (entry: HTMLElement) => currentPosition - Number(entry.dataset.key);
        const nearest = rows.reduce<HTMLElement | undefined>(
          (best, entry) => (best && Math.abs(distance(best)) <= Math.abs(distance(entry)) ? best : entry),
          undefined,
        );
        if (scroller && nearest) {
          const offset = nearest.getBoundingClientRect().top - scroller.getBoundingClientRect().top;
          scroller.scrollTop += offset + (distance(nearest) - 1) * (nearest.offsetHeight + ROW_GAP);
        }
        attempts += 1;
        if (attempts < 20) timer = window.setTimeout(place, 50);
        return;
      }
      if (!scroller) return;
      const view = scroller.getBoundingClientRect();
      const target = row.getBoundingClientRect();
      const above = currentPosition > 0 ? target.height + ROW_GAP : 0;
      if (target.top - above < view.top || target.bottom > view.bottom) {
        scroller.scrollTop += target.top - above - view.top;
      }
      if (!isChecked) {
        // A windowed list measures the rows it has just drawn, which moves the row once more.
        isChecked = true;
        timer = window.setTimeout(place, 50);
      }
    };
    place();
    return () => {
      stop();
      userInput.forEach((name) => element.removeEventListener(name, stop));
    };
  }, [box, currentPosition]);
}
