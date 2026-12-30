import { useCallback, useEffect, useState } from 'react';
import { createMotifApiClient, isRenewedSince, noteServerTime, takeEarlyAnswer, type MotifApiClient, type MotifApiClientOptions } from '../api';
import {
  createLiveConnection,
  createRereadScheduler,
  type LiveConnection,
  type RereadScheduler,
} from '../live';
import type { SessionCore } from './useSessionStore';

const STOP_PLAYBACK_PATH = /\/playback\/sessions\/([^/]+)\/stop$/;

/**
 * The tab's API client and its one live-updates stream with the re-read scheduler. The client
 * reports session ends, the readiness gate and 403s to the provider through its callback refs.
 */
export function useLiveClient(
  core: SessionCore,
  apiClient: MotifApiClient | undefined,
  baseUrl: MotifApiClientOptions['baseUrl'],
  customFetch: MotifApiClientOptions['fetch'],
) {
  const { apiRef, liveRef, stoppedSessionIdsRef } = core;
  const [ownedApi, setOwnedApi] = useState<MotifApiClient | null>(() => apiClient ?? null);
  const [live, setLive] = useState<{
    readonly connection: LiveConnection;
    readonly scheduler: RereadScheduler;
  } | null>(null);

  useEffect(() => {
    const stopped = stoppedSessionIdsRef.current;
    const resolvedClient =
      apiClient ??
      createMotifApiClient({
        baseUrl,
        // Notes the stopPlayback calls of this tab that the server accepted (N4 (b)); a failed
        // stop does not count, so a later end elsewhere still raises its toast.
        fetch: async (request) => {
          const match =
            request.method === 'POST'
              ? STOP_PLAYBACK_PATH.exec(new URL(request.url).pathname)
              : null;
          const send = customFetch ?? globalThis.fetch;
          const early = customFetch ? null : ((await takeEarlyAnswer(request)?.catch(() => null)) ?? null);
          // Another tab renewed the session since the page was opened: the early request came with the credential before.
          const isPassed = early?.status === 401 && isRenewedSince(performance.timeOrigin);
          const sentAt = early && !isPassed ? performance.timeOrigin : Date.now();
          const response = early && !isPassed ? early : await send(request);
          noteServerTime(response, sentAt);
          if (match?.[1] !== undefined && response.ok) {
            stopped.add(decodeURIComponent(match[1]));
          }
          return response;
        },
        onSessionEnded: (reason) => {
          // Review D-3: every reason closes the stream first; otherwise the manager keeps reconnecting.
          liveRef.current?.close('session_end');
          core.handleSessionEndedRef.current(reason);
        },
        onDatabaseUnavailable: (retryAfterSeconds) =>
          core.enterNotReadyRef.current(retryAfterSeconds),
        onForbidden: (operationPath) => core.handleForbiddenRef.current(operationPath),
      });

    apiRef.current = resolvedClient;
    setOwnedApi(resolvedClient);

    const connection = createLiveConnection({ api: resolvedClient });
    const scheduler = createRereadScheduler({ source: connection });
    const unsubscribe = connection.subscribe({
      onSessionEnded: (info) => {
        // signed_out (LU-13) is not seen by the API client; 401 answers already were (LU-9).
        if (!info.notifiedByApiClient) {
          core.handleSessionEndedRef.current(
            info.reason === 'refresh_failed' ? 'refresh_failed' : 'unauthenticated',
          );
        }
      },
    });
    liveRef.current = connection;
    setLive({ connection, scheduler });

    return () => {
      unsubscribe();
      scheduler.dispose();
      connection.dispose();
      if (liveRef.current === connection) {
        liveRef.current = null;
      }
    };
  }, [core, apiClient, baseUrl, customFetch, apiRef, liveRef, stoppedSessionIdsRef]);

  const isStoppedByThisTab = useCallback(
    (sessionId: string) => stoppedSessionIdsRef.current.has(sessionId),
    [stoppedSessionIdsRef],
  );

  return { ownedApi, live, isStoppedByThisTab };
}
