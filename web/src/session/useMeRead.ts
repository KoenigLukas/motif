import { useCallback, useMemo } from 'react';
import type { ApiResult, Me, PendingSpeakerList, PlaybackSessionList } from '../api';
import type { ShellLiveReads } from './sessionTypes';
import type { ShellListRead } from './useShellListRead';
import { clearPendingCount, type SessionCore } from './useSessionStore';

/**
 * The getMe re-read of a signed-in shell (refreshMe) and the shell's silent re-reads for the
 * live-updates scheduler (shellReads).
 */
export function useMeRead(
  core: SessionCore,
  fetchSessions: ShellListRead<PlaybackSessionList>,
  fetchPending: ShellListRead<PendingSpeakerList>,
) {
  const { meReadAbortRef, meRef } = core;

  /**
   * Re-reads getMe. `live` is the scheduler's silent read: the badge has its own live view, so
   * listPendingSpeakers is only read here when the caller has just become an administrator.
   */
  const readMe = useCallback(
    async (live: boolean): Promise<ApiResult<Me> | null> => {
      const client = core.apiRef.current;
      if (!client || core.bootPhaseRef.current !== 'authenticated') {
        return null;
      }
      const epoch = core.bootEpochRef.current;
      const wasAdmin = meRef.current?.isAdmin === true;
      meReadAbortRef.current?.abort();
      const controller = new AbortController();
      meReadAbortRef.current = controller;
      const res = await client.getMe({ signal: controller.signal });
      if (controller.signal.aborted || core.bootEpochRef.current !== epoch) {
        return null;
      }
      if (res.ok) {
        meRef.current = res.data;
        core.setMe(res.data);
        if (res.data.isAdmin) {
          if (!live || !wasAdmin) {
            void fetchPending(epoch);
          }
        } else {
          clearPendingCount(core);
        }
        return res;
      }
      if (res.error.code === 'database_unavailable') {
        core.enterNotReadyRef.current(res.error.details.retryAfterSeconds);
        return res;
      }
      if (res.error.status === 401) {
        core.handleSessionEndedRef.current(
          res.error.code === 'unauthenticated' ? 'unauthenticated' : 'refresh_failed',
        );
      }
      // Any other failure keeps the profile this tab already shows.
      return res;
    },
    [core, fetchPending, meReadAbortRef, meRef],
  );

  const refreshMe = useCallback(async () => {
    await readMe(false);
  }, [readMe]);

  const shellReads = useMemo<ShellLiveReads>(
    () => ({
      me: async () => (await readMe(true)) ?? true,
      sessions: async () => {
        if (core.bootPhaseRef.current !== 'authenticated') {
          return true;
        }
        return (await fetchSessions(core.bootEpochRef.current, true)) ?? true;
      },
      pendingSpeakers: async () => {
        if (core.bootPhaseRef.current !== 'authenticated' || core.meRef.current?.isAdmin !== true) {
          return true;
        }
        return (await fetchPending(core.bootEpochRef.current, true)) ?? true;
      },
      showSessionsFailure: () => {
        const error = core.sessionsList.lastSilentErrorRef.current;
        if (error !== null && core.bootPhaseRef.current === 'authenticated') {
          core.setSessionsError(error);
        }
      },
      showPendingSpeakersFailure: () => {
        const error = core.pendingList.lastSilentErrorRef.current;
        if (error !== null && core.bootPhaseRef.current === 'authenticated') {
          core.setPendingSpeakersError(error);
        }
      },
    }),
    [core, fetchPending, fetchSessions, readMe],
  );

  return { refreshMe, shellReads };
}
