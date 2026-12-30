import { useCallback } from 'react';
import { hasEarlyAnswer, takeEarlyItems, type PendingSpeakerList, type PlaybackSessionList } from '../api';
import { NO_GETME_ROUTES } from './sessionPaths';
import type { ShellListRead } from './useShellListRead';
import {
  clearAllSessionData,
  clearPendingCount,
  clearPollTimer,
  endEpoch,
  setUser,
  type SessionCore,
} from './useSessionStore';

const DEFAULT_READINESS_BACKOFF_MS: readonly number[] = [2000, 4000, 6000, 8000];

/** The first page waits so long for lists that are already on their way. */
const EARLY_LISTS_MS = 150;

/**
 * Keeps the lists of the first page that were asked for early (ADR 0171), as if the page had been open before: it
 * shows them at once and reads them anew. An answer from before the stream opened may have missed a change.
 */
async function holdEarlyLists(core: SessionCore, isInTime: () => boolean): Promise<void> {
  const held = core.heldRef.current;
  const lists = [['/rooms', 'rooms'], ['/speaker-groups', 'speakerGroups'], ['/speakers', 'speakers'], ['/libraries', 'libraries']] as const;
  await Promise.all(
    lists.map(async ([path, name]) => {
      const items = await takeEarlyItems<object>(path);
      if (items && isInTime()) held.list(name).put(items);
    }),
  );
}

/**
 * Once the server is ready: getMe (skipped on the account entry routes), then the shell's
 * lists. A 503 takes the readiness gate, a 401 the session-end path, anything else boot_error.
 */
function useLoadSessionAfterReady(
  core: SessionCore,
  fetchSessions: ShellListRead<PlaybackSessionList>,
  fetchPending: ShellListRead<PendingSpeakerList>,
) {
  const { meAbortRef, hadSessionRef, bootPhaseRef } = core;
  return useCallback(async () => {
    const client = core.apiRef.current;
    if (!client) {
      return;
    }

    const epoch = core.bootEpochRef.current;
    const currentLoc = core.locationRef.current;

    if (core.unconfirmedSignOutRef.current) {
      core.setBootPhase('unauthenticated');
      return;
    }

    // Account entry routes skip getMe so visitors never see an unexpected session-ended redirect.
    if (NO_GETME_ROUTES.has(currentLoc.pathname)) {
      clearAllSessionData(core);
      core.setSignInNotice(null);
      core.setBootPhase('unauthenticated');
      return;
    }

    meAbortRef.current?.abort();
    const controller = new AbortController();
    meAbortRef.current = controller;

    const meRes = await client.getMe({ signal: controller.signal });
    if (controller.signal.aborted || core.bootEpochRef.current !== epoch) {
      return;
    }

    if (meRes.ok) {
      clearPollTimer(core);
      hadSessionRef.current = true;
      // Lists that are nearly here: the page is then drawn once, with its content.
      const isEarly = hasEarlyAnswer('/playback/sessions');
      if (isEarly) {
        let isWaiting = true;
        await Promise.race([
          Promise.all([fetchSessions(epoch), holdEarlyLists(core, () => isWaiting)]),
          new Promise((resolve) => window.setTimeout(resolve, EARLY_LISTS_MS)),
        ]);
        isWaiting = false;
        if (core.bootEpochRef.current !== epoch) return;
      }
      core.setBootError(null);
      core.setSignInNotice(null);
      core.setSuppressNextOnUnauth(false);
      setUser(core, meRes.data);
      // Set at once: the shell's live views read before the provider's effects run.
      bootPhaseRef.current = 'authenticated';
      core.setBootPhase('authenticated');
      // LU-1: the stream opens once the shell knows who is signed in (boot, or the gate cleared).
      core.liveRef.current?.start();

      const tasks: Promise<unknown>[] = [fetchSessions(epoch, isEarly)];
      if (meRes.data.isAdmin) {
        tasks.push(fetchPending(epoch));
      } else {
        clearPendingCount(core);
      }
      await Promise.all(tasks);
      return;
    }

    if (meRes.error.code === 'database_unavailable') {
      core.enterNotReadyRef.current(meRes.error.details.retryAfterSeconds);
      return;
    }

    if (meRes.error.status === 401) {
      core.handleSessionEndedRef.current(
        meRes.error.code === 'unauthenticated' ? 'unauthenticated' : 'refresh_failed',
      );
      return;
    }

    clearAllSessionData(core);
    core.setBootError(meRes.error);
    core.setBootPhase('boot_error');
  }, [core, fetchPending, fetchSessions, meAbortRef, hadSessionRef, bootPhaseRef]);
}

/**
 * The readiness gate (ia.md section 4): getReadiness with backoff polling, entering not_ready
 * on a 503 database_unavailable, and the user's own re-checks.
 */
export function useReadiness(
  core: SessionCore,
  fetchSessions: ShellListRead<PlaybackSessionList>,
  fetchPending: ShellListRead<PendingSpeakerList>,
) {
  const { readinessAbortRef, backoffIndexRef, pollTimerRef } = core;
  const loadSessionAfterReady = useLoadSessionAfterReady(core, fetchSessions, fetchPending);

  const runReadinessCheck = useCallback(async () => {
    const client = core.apiRef.current;
    if (!client) {
      return;
    }

    clearPollTimer(core);
    readinessAbortRef.current?.abort();
    const controller = new AbortController();
    readinessAbortRef.current = controller;

    const epoch = core.bootEpochRef.current;
    const readinessRes = await client.getReadiness({ signal: controller.signal });
    if (controller.signal.aborted || core.bootEpochRef.current !== epoch) {
      return;
    }

    if (readinessRes.ok && readinessRes.data.ready) {
      backoffIndexRef.current = 0;
      await loadSessionAfterReady();
      return;
    }

    const customPoll = core.readinessPollMsRef.current;
    const stepIndex = Math.min(backoffIndexRef.current, DEFAULT_READINESS_BACKOFF_MS.length - 1);
    const nextDelay = customPoll ?? DEFAULT_READINESS_BACKOFF_MS[stepIndex] ?? 2000;
    backoffIndexRef.current = Math.min(
      backoffIndexRef.current + 1,
      DEFAULT_READINESS_BACKOFF_MS.length - 1,
    );

    if (core.bootPhaseRef.current !== 'not_ready') {
      core.liveRef.current?.close('readiness_gate');
      clearAllSessionData(core);
      core.setBootPhase('not_ready');
    }
    core.scheduleReadinessPollRef.current(nextDelay);
  }, [core, loadSessionAfterReady, readinessAbortRef, backoffIndexRef]);

  const scheduleReadinessPoll = useCallback(
    (delayMs: number) => {
      clearPollTimer(core);
      pollTimerRef.current = window.setTimeout(() => {
        pollTimerRef.current = null;
        void runReadinessCheck();
      }, delayMs);
    },
    [core, runReadinessCheck, pollTimerRef],
  );

  const enterNotReady = useCallback(
    (retryAfterSeconds?: number) => {
      // LU-11: the gate closes the stream (keeping Last-Event-ID); it reopens after getMe.
      core.liveRef.current?.close('readiness_gate');
      const customPoll = core.readinessPollMsRef.current;
      const delayMs =
        customPoll ??
        (retryAfterSeconds !== undefined && retryAfterSeconds > 0
          ? retryAfterSeconds * 1000
          : (DEFAULT_READINESS_BACKOFF_MS[0] ?? 2000));
      if (core.bootPhaseRef.current === 'not_ready') {
        // The server said ready, yet the read after it answered 503: that check used up its timer, so
        // without a new one the gate would wait for ever (BUG-091).
        if (pollTimerRef.current === null) {
          scheduleReadinessPoll(delayMs);
        }
        return;
      }
      endEpoch(core);
      clearAllSessionData(core);
      backoffIndexRef.current = 0;
      core.setBootPhase('not_ready');
      scheduleReadinessPoll(delayMs);
    },
    [core, scheduleReadinessPoll, backoffIndexRef, pollTimerRef],
  );

  const checkReadiness = useCallback(async () => {
    backoffIndexRef.current = 0;
    clearPollTimer(core);
    await runReadinessCheck();
  }, [core, runReadinessCheck, backoffIndexRef]);

  const retryBoot = useCallback(async () => {
    clearPollTimer(core);
    core.setBootError(null);
    core.setBootPhase('booting');
    await runReadinessCheck();
  }, [core, runReadinessCheck]);

  return {
    runReadinessCheck,
    scheduleReadinessPoll,
    enterNotReady,
    checkReadiness,
    retryBoot,
  };
}
