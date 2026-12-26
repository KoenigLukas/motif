import { useCallback } from 'react';
import type { PendingSpeakerList } from '../api';
import { PUBLIC_ACCOUNT_ROUTES, buildSignInRedirectPath } from './sessionPaths';
import type { LocalSessionEndReason } from './sessionTypes';
import type { ShellListRead } from './useShellListRead';
import {
  clearAllSessionData,
  clearPendingCount,
  endEpoch,
  type SessionCore,
} from './useSessionStore';

/**
 * The ends of a session: the server no longer accepts it (handleSessionEnded), this browser
 * ended it on purpose (endLocalSession), and a 403 that re-reads the caller's rights
 * (handleForbidden).
 */
export function useSessionEnd(
  core: SessionCore,
  fetchPending: ShellListRead<PendingSpeakerList>,
) {
  const { hadSessionRef, bootPhaseRef, isRefreshingRightsRef, meRef, unconfirmedSignOutRef } = core;

  const handleSessionEnded = useCallback(
    // The reason (401 unauthenticated or failed renewal) does not choose the screen; whether
    // this tab had a session that has now ended does.
    () => {
      // ia.md section 7: every session end closes the stream, so it does not keep reconnecting.
      core.liveRef.current?.close('session_end');
      if (core.signingOutRef.current) {
        return;
      }
      if (bootPhaseRef.current === 'unauthenticated') {
        return;
      }

      const hadSession = hadSessionRef.current;
      hadSessionRef.current = false;
      // The client's onSessionEnded and the caller that got the 401 both report the same
      // end; mark it at once so the second report returns above instead of replacing the
      // notice this one chose.
      bootPhaseRef.current = 'unauthenticated';

      endEpoch(core);
      clearAllSessionData(core);
      core.setBootPhase('unauthenticated');
      core.setSuppressNextOnUnauth(false);

      const { pathname, search } = core.locationRef.current;
      if (!hadSession) {
        // sign-in.md E9 (and a failed renewal at boot): the normal "not signed in" answer.
        // The plain sign-in form, no notice; a deep link keeps its route as ?next=.
        core.setSignInNotice(null);
        if (PUBLIC_ACCOUNT_ROUTES.has(pathname)) {
          return;
        }
        void core.navigateRef.current(buildSignInRedirectPath(pathname, search), { replace: true });
        return;
      }

      // ia.md section 7: a session this tab held has ended (failed renewal, 401 during use,
      // endLocalSession('session_ended'), signed_out event).
      core.setSignInNotice({ kind: 'session_ended' });
      const target = buildSignInRedirectPath(pathname, search);
      if (`${pathname}${search}` !== target) {
        void core.navigateRef.current(target, { replace: true });
      }
    },
    [core, hadSessionRef, bootPhaseRef],
  );

  const handleForbidden = useCallback(
    (operationPath: string) => {
      const client = core.apiRef.current;
      if (!client || operationPath === '/me' || bootPhaseRef.current !== 'authenticated') {
        return;
      }
      if (isRefreshingRightsRef.current) {
        return;
      }
      isRefreshingRightsRef.current = true;
      const epoch = core.bootEpochRef.current;

      void (async () => {
        try {
          const res = await client.getMe();
          if (core.bootEpochRef.current !== epoch) {
            return;
          }
          if (res.ok) {
            meRef.current = res.data;
            core.setMe(res.data);
            if (!res.data.isAdmin) {
              clearPendingCount(core);
            } else {
              void fetchPending(epoch);
            }
          }
        } finally {
          isRefreshingRightsRef.current = false;
        }
      })();
    },
    [core, fetchPending, bootPhaseRef, isRefreshingRightsRef, meRef],
  );

  const endLocalSession = useCallback(
    (reason: LocalSessionEndReason) => {
      if (reason === 'session_ended') {
        core.handleSessionEndedRef.current('unauthenticated');
        return;
      }
      if (core.signingOutRef.current) {
        return;
      }
      // Ended on purpose by this browser (account deletion, own session ended). The callers are
      // not told apart here; every close reason but readiness_gate drops Last-Event-ID alike.
      core.liveRef.current?.close('account_deleted');
      unconfirmedSignOutRef.current = false;
      hadSessionRef.current = false;
      endEpoch(core);
      clearAllSessionData(core);
      core.setSuppressNextOnUnauth(true);
      core.setSignInNotice(null);
      core.setBootPhase('unauthenticated');
      void core.navigateRef.current('/signin', { replace: true });
    },
    [core, unconfirmedSignOutRef, hadSessionRef],
  );

  return { handleSessionEnded, handleForbidden, endLocalSession };
}
