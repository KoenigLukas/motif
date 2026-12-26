import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { NormalizedApiError } from '../../errors';
import { useIntl } from 'react-intl';
import { accountText, remainingText, retryWaitSeconds, waitMessage } from './accountRules';

export interface RetryCountdown {
  /** Whole seconds left, 0 when no pause is running. */
  readonly secondsLeft: number;
  /** Counts the pauses that ran out on their own (not through clear()). */
  readonly endCount: number;
  /** Starts (or restarts) a pause of the given length in seconds. */
  readonly start: (seconds: number) => void;
  /** Ends the pause at once, without counting it as run out. */
  readonly clear: () => void;
}

/**
 * Countdown for `429 throttled` and `429 rate_limited` on the account forms
 * (sign-in.md E3/E4, signup-and-recovery.md E8). The deadline is kept as an absolute time,
 * so a tab that sleeps does not stretch the wait.
 */
export function useRetryCountdown(): RetryCountdown {
  const [deadline, setDeadline] = useState<number | null>(null);
  const [secondsLeft, setSecondsLeft] = useState(0);
  const [endCount, setEndCount] = useState(0);

  const start = useCallback((seconds: number) => {
    const whole = Math.max(0, Math.ceil(seconds));
    setSecondsLeft(whole);
    setDeadline(whole > 0 ? Date.now() + whole * 1000 : null);
  }, []);

  const clear = useCallback(() => {
    setDeadline(null);
    setSecondsLeft(0);
  }, []);

  useEffect(() => {
    if (deadline === null) {
      return undefined;
    }
    const timer = window.setInterval(() => {
      const left = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
      setSecondsLeft(left);
      if (left === 0) {
        setDeadline(null);
        setEndCount((count) => count + 1);
      }
    }, 250);
    return () => window.clearInterval(timer);
  }, [deadline]);

  return { secondsLeft, endCount, start, clear };
}

export interface RetryPause {
  /** True while the submit must stay disabled (NFR-AUTH-005). */
  readonly isPaused: boolean;
  /** Whole seconds left, 0 without a pause. */
  readonly secondsLeft: number;
  /**
   * The alert text, fixed for the whole pause ("Too many failed attempts. Try again in 30
   * seconds."), so the `role="alert"` region is announced once (A14); null without a pause.
   */
  readonly message: string | null;
  /** The ticking "N seconds left." text, shown outside any live region; null without a pause. */
  readonly remaining: string | null;
  /** Collapsed Details text ("Code: throttled"), or undefined. */
  readonly details: string | undefined;
  /** "You can try again now." once a pause has run out, for one polite announcement; else null. */
  readonly ended: string | null;
  /** Starts the pause when the error is `throttled` or `rate_limited` with a known wait; returns true then. */
  readonly handle: (error: NormalizedApiError) => boolean;
  readonly clear: () => void;
}

export interface RetryPauseOptions {
  /**
   * Runs after the commit in which a pause ran out and the submit is enabled again, so the
   * page can move focus that fell to the body when the alert left (A15).
   */
  readonly onEnd?: () => void;
}

/**
 * The one throttle handler shared by /signin, /recover, the profile's password card and delete dialog, and, defensively, /signup and
 * /recover/link (CD1 Q2 recommendation A). Without a known wait the caller shows the
 * catalogue text and keeps the submit enabled.
 */
export function useRetryPause(options: RetryPauseOptions = {}): RetryPause {
  const intl = useIntl();
  const { secondsLeft, endCount, start, clear: clearCountdown } = useRetryCountdown();
  const [pause, setPause] = useState<{
    readonly code: 'throttled' | 'rate_limited';
    readonly seconds: number;
  } | null>(null);
  const [handledEnds, setHandledEnds] = useState(0);

  const onEndRef = useRef(options.onEnd);
  useLayoutEffect(() => {
    onEndRef.current = options.onEnd;
  });

  useEffect(() => {
    if (endCount > 0) {
      onEndRef.current?.();
    }
  }, [endCount]);

  const handle = useCallback(
    (error: NormalizedApiError) => {
      const wait = retryWaitSeconds(error);
      if (wait === null || (error.code !== 'throttled' && error.code !== 'rate_limited')) {
        return false;
      }
      const seconds = Math.max(1, Math.ceil(wait));
      setPause({ code: error.code, seconds });
      setHandledEnds(endCount);
      start(seconds);
      return true;
    },
    [endCount, start],
  );

  const clear = useCallback(() => {
    setPause(null);
    setHandledEnds(endCount);
    clearCountdown();
  }, [clearCountdown, endCount]);

  const isPaused = secondsLeft > 0;
  const isShown = pause !== null && isPaused;
  return {
    isPaused,
    secondsLeft,
    message: isShown ? waitMessage(intl, pause.code, pause.seconds) : null,
    remaining: isShown ? remainingText(intl, secondsLeft) : null,
    details: isShown ? intl.formatMessage({ id: 'account.notice.pauseDetails' }, { code: pause.code }) : undefined,
    ended: pause !== null && !isPaused && endCount > handledEnds ? accountText(intl).retryAvailable : null,
    handle,
    clear,
  };
}
