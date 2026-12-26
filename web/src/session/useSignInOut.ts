import { useCallback } from 'react';
import {
  callApi,
  type ApiResult,
  type Me,
  type PendingSpeakerList,
  type PlaybackSessionList,
} from '../api';
import { sanitizeNextPath } from './sessionPaths';
import type { ShellListRead } from './useShellListRead';
import {
  clearAllSessionData,
  clearPendingCount,
  endEpoch,
  type SessionCore,
} from './useSessionStore';

/** login and logout (sign-in.md), with the stream opened and closed around them. */
export function useSignInOut(
  core: SessionCore,
  fetchSessions: ShellListRead<PlaybackSessionList>,
  fetchPending: ShellListRead<PendingSpeakerList>,
) {
  const { bootEpochRef, unconfirmedSignOutRef, hadSessionRef, meRef, bootPhaseRef, signingOutRef } =
    core;

  const signIn = useCallback(
    async (username: string, password: string): Promise<ApiResult<Me>> => {
      const client = core.apiRef.current;
      if (!client) {
        throw new Error('motif API client is not initialized yet.');
      }

      const result = await callApi(() =>
        client.client.POST('/auth/login', {
          body: { username, password },
        }),
      );

      if (!result.ok) {
        if (result.error.code === 'database_unavailable') {
          core.enterNotReadyRef.current(result.error.details.retryAfterSeconds);
        }
        return result;
      }

      bootEpochRef.current += 1;
      const epoch = bootEpochRef.current;

      unconfirmedSignOutRef.current = false;
      hadSessionRef.current = true;
      core.setSignInNotice(null);
      core.setSuppressNextOnUnauth(false);
      core.setBootError(null);
      meRef.current = result.data;
      core.setMe(result.data);
      // Set at once: the shell's live views read before the provider's effects run.
      bootPhaseRef.current = 'authenticated';
      core.setBootPhase('authenticated');
      // LU-1: login returned Me; the stream opens.
      core.liveRef.current?.start();

      const searchParams = new URLSearchParams(core.locationRef.current.search);
      const nextTarget = sanitizeNextPath(searchParams.get('next'));
      void core.navigateRef.current(nextTarget, { replace: true });

      void fetchSessions(epoch);
      if (result.data.isAdmin) {
        void fetchPending(epoch);
      } else {
        clearPendingCount(core);
      }

      return result;
    },
    [
      core,
      fetchPending,
      fetchSessions,
      bootEpochRef,
      unconfirmedSignOutRef,
      hadSessionRef,
      meRef,
      bootPhaseRef,
    ],
  );

  const signOut = useCallback(async () => {
    const client = core.apiRef.current;
    if (!client || signingOutRef.current) {
      return;
    }
    signingOutRef.current = true;
    core.setIsSigningOut(true);

    try {
      // LU-19, SI-7: abort the stream first, so the server's own close is not read as a fault.
      core.liveRef.current?.close('sign_out');
      const result = await client.logout();

      const unconfirmed = !result.ok && result.error.code !== 'unauthenticated';
      unconfirmedSignOutRef.current = unconfirmed;
      hadSessionRef.current = false;
      core.setSuppressNextOnUnauth(true);
      core.setSignInNotice(unconfirmed ? {
        kind: 'unconfirmed_signout',
        networkFailure: result.error.kind === 'network',
      } : null);
      void core.navigateRef.current('/signin', { replace: true });

      if (!result.ok && result.error.code === 'database_unavailable') {
        core.enterNotReadyRef.current(result.error.details.retryAfterSeconds);
        return;
      }

      endEpoch(core);
      clearAllSessionData(core);
      core.setBootPhase('unauthenticated');
    } finally {
      signingOutRef.current = false;
      core.setIsSigningOut(false);
    }
  }, [core, signingOutRef, unconfirmedSignOutRef, hadSessionRef]);

  return { signIn, signOut };
}
