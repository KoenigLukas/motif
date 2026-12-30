import { useLatest } from '../../hooks/useTimers';
import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react';

/** CV-2: a keyboard step is sent this long after the last step. */
export const KEY_SETTLE_MS = 300;

export interface VolumeDraft {
  /** What the slider shows: the held or pending value, else the confirmed one. */
  readonly value: number;
  readonly onChange: (value: number) => void;
  readonly onChangeEnd: (value: number) => void;
  /**
   * Forgets a value that was only dragged to: its slider is gone or disabled, so no release will send
   * it. A value on its way (a keyboard step, a request, the one waiting after it) stays.
   */
  readonly abandon: () => void;
  /** Spread on the element around the slider: tells a pointer release from a key step. */
  readonly inputProps: {
    readonly onPointerDownCapture: (event: PointerEvent) => void;
    readonly onKeyDownCapture: (event: KeyboardEvent) => void;
  };
}

/**
 * The send policy of a session volume slider (change-volume CV-2, P3, P5, E10): the value is sent on
 * release, or 300 ms after the last keyboard step, never on every movement. While the user holds the
 * handle or a request is in flight the slider keeps the user's value, so a live re-read cannot move
 * it; afterwards it shows the confirmed value again. One request at a time: a value chosen while one
 * is in flight is sent after the answer. When a send returns a number of seconds (E11, `rate_limited`),
 * later values are held until that wait ends and then the newest one is sent. The handle stays usable
 * while saving, and nothing says that a value is on its way (D-263).
 *
 * `isDisabled`: the speaker cannot take a level now. A value that was only dragged to goes, because it was
 * never sent. React Aria still calls the handlers of the press when the user lets go; they do nothing then.
 */
export function useVolumeDraft(
  confirmed: number,
  send: (value: number) => Promise<void | number>,
  isDisabled = false,
): VolumeDraft {
  const [draft, setDraft] = useState<number | null>(null);
  const lastInput = useRef<'pointer' | 'keyboard'>('pointer');
  const timer = useRef<number | undefined>(undefined);
  const inFlight = useRef(false);
  const queued = useRef<{ readonly value: number; readonly move: number } | null>(null);
  /** Goes up with every move of the slider: an answer takes back only the value it was sent with. */
  const moves = useRef(0);
  /** The value let go of last: sent, or about to be. */
  const released = useRef({ value: confirmed, move: 0 });
  const held = useRef(false);
  const holdTimer = useRef<number | undefined>(undefined);
  const confirmedRef = useRef(confirmed);
  const sendRef = useRef(send);
  const disabledRef = useLatest(isDisabled);

  useEffect(() => {
    confirmedRef.current = confirmed;
    sendRef.current = send;
  });

  useEffect(
    () => () => {
      window.clearTimeout(timer.current);
      window.clearTimeout(holdTimer.current);
    },
    [],
  );

  function stopKeyTimer(): void {
    window.clearTimeout(timer.current);
    timer.current = undefined;
  }

  const abandon = useCallback(() => {
    if (moves.current === released.current.move && (timer.current !== undefined || inFlight.current || queued.current !== null)) {
      return;
    }
    moves.current = released.current.move;
    setDraft(inFlight.current || queued.current !== null ? released.current.value : null);
  }, []);

  useEffect(() => {
    if (isDisabled) abandon();
  }, [abandon, isDisabled]);

  /** What was chosen up to `move` is settled: the confirmed value shows, unless the user has moved on since. */
  function settle(move: number): void {
    const next = queued.current;
    queued.current = null;
    if (next !== null) {
      void run(next.value, next.move);
    } else if (move === moves.current) {
      setDraft(null);
    }
  }

  async function run(value: number, move: number): Promise<void> {
    if (inFlight.current || held.current) {
      queued.current = { value, move };
      return;
    }
    if (value === confirmedRef.current) {
      settle(move);
      return;
    }
    inFlight.current = true;
    let holdSeconds = 0;
    try {
      holdSeconds = (await sendRef.current(value)) ?? 0;
    } finally {
      inFlight.current = false;
      if (holdSeconds > 0) {
        held.current = true;
        holdTimer.current = window.setTimeout(() => {
          held.current = false;
          const next = queued.current;
          queued.current = null;
          if (next !== null) void run(next.value, next.move);
        }, holdSeconds * 1000);
        if (queued.current === null && move === moves.current) {
          setDraft(null);
        }
      } else {
        settle(move);
      }
    }
  }

  return {
    value: draft ?? confirmed,
    abandon,
    onChange: (value) => {
      if (disabledRef.current) return;
      stopKeyTimer();
      moves.current += 1;
      setDraft(value);
    },
    onChangeEnd: (value) => {
      if (disabledRef.current) return;
      stopKeyTimer();
      moves.current += 1;
      const move = moves.current;
      released.current = { value, move };
      setDraft(value);
      if (lastInput.current === 'keyboard') {
        timer.current = window.setTimeout(() => {
          timer.current = undefined;
          void run(value, move);
        }, KEY_SETTLE_MS);
      } else {
        void run(value, move);
      }
    },
    inputProps: {
      onPointerDownCapture: () => {
        lastInput.current = 'pointer';
      },
      onKeyDownCapture: () => {
        lastInput.current = 'keyboard';
      },
    },
  };
}
