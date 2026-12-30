import { useEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type PointerEvent } from 'react';
import { useIntl } from 'react-intl';
import { joinClasses } from './classNames';
import styles from './PlaybackProgress.module.css';

/** "1:23" or "1:02:03" for a time in milliseconds (negative and non-finite count as 0). */
export function formatClock(ms: number): string {
  const total = Number.isFinite(ms) && ms > 0 ? Math.floor(ms / 1000) : 0;
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = String(total % 60).padStart(2, '0');
  return hours > 0 ? `${hours}:${String(minutes).padStart(2, '0')}:${seconds}` : `${minutes}:${seconds}`;
}

export interface PlaybackPositionInput {
  /** The position the server reported, in ms. */
  positionMs: number;
  /** When that report came (`receivedAtOf`), in ms: a clock drawn later begins with the time since. Absent: now. */
  receivedAt?: number | undefined;
  /** The file's length in ms; absent when unknown. */
  durationMs?: number | null | undefined;
  /** True while the file plays: the position then advances locally once a second. */
  playing: boolean;
  /** Anything that must re-align the clock (a new report, a new file): changing it restarts from positionMs. */
  key?: string | number | null | undefined;
}

/** The ms since a report came; 0 when that is not known. */
const timeSince = (receivedAt: number | undefined): number =>
  receivedAt === undefined ? 0 : Math.max(0, Date.now() - receivedAt);

/**
 * The shown position of a playing file: the reported one plus the time that passed since, while `playing`,
 * re-aligned whenever `positionMs`, `durationMs` or `key` change, and clamped to the duration. The
 * timer only draws (a background tab throttles it); the time comes from the clock, and a clock set
 * back adds nothing. No timer runs while paused or at the end; a pause keeps the value reached.
 */
export function usePlaybackPosition({ positionMs, receivedAt, durationMs, playing, key }: PlaybackPositionInput): number {
  const signature = `${positionMs}|${durationMs ?? ''}|${key ?? ''}`;
  // Once per report, before it is painted: no place shows the old time for a moment.
  const begin = () => ({ signature, ms: playing ? timeSince(receivedAt) : 0 });
  const [played, setPlayed] = useState(begin);
  if (played.signature !== signature) {
    setPlayed(begin());
  }
  const cap = durationMs != null && durationMs >= 0 ? durationMs : Number.POSITIVE_INFINITY;
  const shown = Math.min(Math.max(0, positionMs) + (played.signature === signature ? played.ms : 0), cap);
  const running = playing && shown < cap;

  useEffect(() => {
    if (!running) return undefined;
    let last = Date.now();
    const advance = () => {
      const now = Date.now();
      const passed = Math.max(0, now - last);
      last = now;
      if (passed > 0) {
        setPlayed((state) => (state.signature === signature ? { signature, ms: state.ms + passed } : state));
      }
    };
    const onVisible = () => {
      if (document.visibilityState === 'visible') advance();
    };
    const id = setInterval(advance, 1000);
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      clearInterval(id);
      document.removeEventListener('visibilitychange', onVisible);
      // Paused: keep what was played since the last tick.
      advance();
    };
  }, [running, signature]);

  return shown;
}

/** Seek steps of the slider (FEAT-119, D-231): the arrows 10 s, Page Up and Page Down 60 s. */
const ARROW_STEP_MS = 10_000;
const PAGE_STEP_MS = 60_000;
/** A run of key presses commits one seek this long after the last press. */
export const SEEK_COMMIT_DELAY_MS = 500;

type TrackKey = string | number | null | undefined;
type SeekHandler = (positionMs: number) => Promise<unknown> | void;

export interface PlaybackProgressProps {
  /** Elapsed time in ms. */
  positionMs: number;
  /** Total time in ms. Absent: only the elapsed text is drawn, no bar. */
  durationMs?: number | null | undefined;
  /** The file's name for the accessible name ("Progress of <file>", or "Position in <file>" as a slider). */
  fileName: string;
  /** `line`: the 2 px line of the playback bar (no text; `aria-hidden` unless it seeks). */
  variant?: 'default' | 'line' | 'stage';
  /** Identity of the file; when it changes (or the position jumps backward) the fill is drawn without a transition. */
  trackKey?: TrackKey;
  /**
   * Makes the bar a seek slider (FR-APP-016, D-231) while the duration is known: called once per key
   * run or drag with the chosen position in ms. The preview stays until the returned promise
   * settles; then the bar shows `positionMs` again, which is what the server returned. Absent:
   * read-only.
   */
  onSeek?: SeekHandler | undefined;
  /** The file the slider seeks in (default `trackKey`): when it changes, an unsent preview is dropped. */
  seekKey?: TrackKey;
  className?: string;
}

/**
 * The seek gesture (D-231): a preview position, committed once per key run (after
 * `SEEK_COMMIT_DELAY_MS`) or per drag (on release). One seek at a time; a newer one waits for the
 * answer of the one before. The preview goes when the last seek settles, with another file, or when
 * seeking is no longer offered.
 */
function useSeekGesture(durationMs: number, fileKey: TrackKey, onSeek: SeekHandler | undefined) {
  const [draft, setDraft] = useState<{ readonly key: TrackKey; readonly ms: number } | null>(null);
  const [dragging, setDraggingState] = useState(false);
  const draggingRef = useRef(false);
  const timer = useRef<number | null>(null);
  /** Raised by every change of the preview: a settled seek clears only the preview it sent. */
  const changes = useRef(0);
  const chain = useRef<Promise<unknown>>(Promise.resolve());
  const latest = useRef({ onSeek, fileKey });
  const mounted = useRef(true);
  useEffect(() => {
    latest.current = { onSeek, fileKey };
  });
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      if (timer.current !== null) window.clearTimeout(timer.current);
    };
  }, []);
  useEffect(() => {
    if (!dragging) draggingRef.current = false;
  }, [dragging]);

  // Another file, or seeking is no longer offered: the preview and the drag go, nothing more is
  // sent (a scheduled commit checks the file again).
  const stale = draft !== null && (draft.key !== fileKey || onSeek === undefined);
  if (stale) {
    setDraft(null);
    setDraggingState(false);
  }

  const last = Math.max(0, durationMs - 1000);
  const clamp = (ms: number) => Math.round(Math.min(last, Math.max(0, ms)));
  const setDragging = (value: boolean) => {
    draggingRef.current = value;
    setDraggingState(value);
  };
  const cancelTimer = () => {
    if (timer.current !== null) {
      window.clearTimeout(timer.current);
      timer.current = null;
    }
  };
  const preview = (ms: number) => {
    changes.current += 1;
    setDraft({ key: fileKey, ms: clamp(ms) });
  };
  const commit = (ms: number) => {
    cancelTimer();
    const sent = changes.current;
    const position = clamp(ms);
    chain.current = chain.current
      .then(() => (latest.current.fileKey === fileKey ? latest.current.onSeek?.(position) : undefined))
      .catch(() => undefined)
      .then(() => {
        if (mounted.current && changes.current === sent) {
          setDraft(null);
        }
      });
  };
  const cancel = () => {
    cancelTimer();
    changes.current += 1;
    setDraft(null);
    setDragging(false);
  };
  const schedule = (ms: number) => {
    preview(ms);
    cancelTimer();
    timer.current = window.setTimeout(() => {
      timer.current = null;
      commit(ms);
    }, SEEK_COMMIT_DELAY_MS);
  };

  return {
    draftMs: stale || draft === null ? null : draft.ms,
    dragging: dragging && !stale,
    isDragging: () => draggingRef.current,
    keysPending: () => timer.current !== null,
    setDragging,
    preview,
    commit,
    cancel,
    schedule,
    clamp,
    last,
  };
}

/**
 * Progress of the playing file (FR-APP-016): elapsed left and total right in tabular numerals, no
 * live region. A read-only `role="progressbar"`, not focusable; with `onSeek` and a known duration a
 * focusable `role="slider"` instead (D-231): arrows ±10 s, Page Up and Page Down ±60 s, Home and End;
 * a click on the track jumps, a drag previews and seeks on release, Escape cancels. Without a
 * duration, the elapsed text only.
 */
export function PlaybackProgress({
  positionMs,
  durationMs,
  fileName,
  variant = 'default',
  trackKey,
  onSeek,
  seekKey,
  className,
}: PlaybackProgressProps) {
  const intl = useIntl();
  const hasDuration = durationMs != null && durationMs > 0;
  const gesture = useSeekGesture(hasDuration ? durationMs : 0, seekKey ?? trackKey, hasDuration ? onSeek : undefined);
  const trackRef = useRef<HTMLDivElement>(null);
  const [seen, setSeen] = useState({ key: trackKey, pos: positionMs, jump: false });
  let jump = seen.jump;
  if (seen.key !== trackKey || positionMs < seen.pos) {
    jump = true;
    setSeen({ key: trackKey, pos: positionMs, jump: true });
  } else if (seen.pos !== positionMs) {
    jump = false;
    setSeen({ key: trackKey, pos: positionMs, jump: false });
  }
  const shownMs = gesture.draftMs ?? positionMs;
  const elapsed = formatClock(hasDuration ? Math.min(shownMs, durationMs) : shownMs);

  if (!hasDuration) {
    if (variant === 'line') return null;
    if (variant === 'stage') {
      return <p className={joinClasses(styles.progress, styles.stage, styles.numeral, className)}>{elapsed}</p>;
    }
    return <p className={joinClasses(styles.progress, styles.elapsedOnly, className)}>{elapsed}</p>;
  }

  const seekable = onSeek !== undefined;
  const total = formatClock(durationMs);
  const percent = Math.min(100, Math.max(0, (shownMs / durationMs) * 100));
  const instant = jump || gesture.draftMs !== null;

  /** The position under the pointer, from its place on the track. */
  const positionAt = (clientX: number) => {
    const rect = trackRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0) return gesture.clamp(shownMs);
    return gesture.clamp(((clientX - rect.left) / rect.width) * durationMs);
  };
  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    event.currentTarget.setPointerCapture?.(event.pointerId);
    gesture.setDragging(true);
    gesture.preview(positionAt(event.clientX));
  };
  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    if (gesture.isDragging()) gesture.preview(positionAt(event.clientX));
  };
  const onPointerUp = (event: PointerEvent<HTMLDivElement>) => {
    if (!gesture.isDragging()) return;
    gesture.setDragging(false);
    gesture.commit(positionAt(event.clientX));
  };
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'Escape') {
      if (gesture.isDragging() || gesture.keysPending()) {
        event.preventDefault();
        event.stopPropagation();
        gesture.cancel();
      }
      return;
    }
    const targets: Readonly<Record<string, number>> = {
      ArrowRight: shownMs + ARROW_STEP_MS,
      ArrowUp: shownMs + ARROW_STEP_MS,
      ArrowLeft: shownMs - ARROW_STEP_MS,
      ArrowDown: shownMs - ARROW_STEP_MS,
      PageUp: shownMs + PAGE_STEP_MS,
      PageDown: shownMs - PAGE_STEP_MS,
      Home: 0,
      End: gesture.last,
    };
    const target = targets[event.key];
    if (target === undefined || gesture.isDragging()) return;
    event.preventDefault();
    gesture.schedule(target);
  };

  // The way from the end of the track back to the position: the fill and the knob's rail move by it.
  const place = { '--progress-shift': `${percent - 100}%` } as CSSProperties;
  const track = (
    <div ref={trackRef} className={styles.track} style={place}>
      <div className={styles.clip}>
        <div className={joinClasses(styles.fill, instant && styles.instant)} />
      </div>
      {seekable ? (
        <span className={joinClasses(styles.rail, instant && styles.instant)} aria-hidden="true">
          <span className={styles.thumb} />
        </span>
      ) : null}
    </div>
  );
  // One structure with and without the seek: a control in flight takes `onSeek` away for a moment. Without the outer
  // element React made the clip into the fill, which then moved in from the end of the track (BUG-133).
  const pointer = seekable ? { onPointerDown, onPointerMove, onPointerUp, onPointerCancel: gesture.cancel } : {};
  const bar = (
    <div className={seekable ? styles.hit : undefined} data-dragging={(seekable && gesture.dragging) || undefined} {...pointer}>
      {track}
    </div>
  );

  const values = {
    'aria-valuemin': 0,
    'aria-valuemax': Math.round(durationMs / 1000),
    'aria-valuenow': Math.round(Math.min(shownMs, durationMs) / 1000),
    'aria-valuetext': intl.formatMessage({ id: 'components.progress.value' }, { elapsed, total }),
  };
  const semantics = seekable
    ? {
        role: 'slider',
        tabIndex: 0,
        'aria-label': intl.formatMessage({ id: 'components.progress.seekLabel' }, { file: fileName }),
        'aria-orientation': 'horizontal' as const,
        onKeyDown,
        ...values,
      }
    : {
        role: 'progressbar',
        'aria-label': intl.formatMessage({ id: 'components.progress.label' }, { file: fileName }),
        ...values,
      };

  if (variant === 'line') {
    return seekable ? (
      <div className={joinClasses(styles.progress, styles.line, styles.seekable, className)} {...semantics}>
        {bar}
      </div>
    ) : (
      <div className={joinClasses(styles.progress, styles.line, className)} aria-hidden="true">
        {bar}
      </div>
    );
  }

  return (
    <div
      className={joinClasses(styles.progress, variant === 'stage' && styles.stage, seekable && styles.seekable, className)}
      {...semantics}
    >
      {variant === 'stage' ? (
        <>
          <span className={styles.numeral} aria-hidden="true">
            {elapsed}
          </span>
          {bar}
          <div className={styles.times} aria-hidden="true">
            <span />
            <span>{total}</span>
          </div>
        </>
      ) : (
        <>
          {bar}
          <div className={styles.times} aria-hidden="true">
            <span>{elapsed}</span>
            <span>{total}</span>
          </div>
        </>
      )}
    </div>
  );
}
