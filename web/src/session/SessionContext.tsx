import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import { useLocation, useNavigate } from 'react-router';
import { type MotifApiClient, type MotifApiClientOptions, type PlaybackSession } from '../api';
import { LiveUpdatesContext } from '../live';
import { createPlaybackWishes } from './playbackWishes';
import type { SessionContextValue } from './sessionTypes';
import { useLiveClient } from './useLiveClient';
import { useMeRead } from './useMeRead';
import { useReadiness } from './useReadiness';
import { useSessionEnd } from './useSessionEnd';
import { endEpoch, useSessionStore, useSyncCallbackRefs } from './useSessionStore';
import { useShellListRead } from './useShellListRead';
import { useSignInOut } from './useSignInOut';

export { buildSignInRedirectPath, sanitizeNextPath } from './sessionPaths';
export type {
  BootPhase,
  LocalSessionEndReason,
  SessionContextValue,
  ShellLiveReads,
  SignInNotice,
} from './sessionTypes';

const SessionContext = createContext<SessionContextValue | null>(null);

export interface SessionProviderProps {
  readonly apiClient?: MotifApiClient;
  readonly apiClientOptions?: Pick<MotifApiClientOptions, 'baseUrl' | 'fetch'>;
  readonly readinessPollMs?: number;
  readonly children: ReactNode;
}

/**
 * The signed-in session of the tab (ia.md sections 4 and 7). Its parts are hooks beside this
 * file sharing one SessionCore; their effects run in the order they are called here.
 */
export function SessionProvider({
  apiClient,
  apiClientOptions,
  readinessPollMs,
  children,
}: SessionProviderProps) {
  const location = useLocation();
  const navigate = useNavigate();

  const { state, core } = useSessionStore({ apiClient, location, navigate, readinessPollMs });
  const {
    bootPhase,
    me,
    sessions: readSessions,
    sessionsError,
    isSessionsLoading,
    pendingCount,
    pendingSpeakersError,
    isPendingLoading,
    bootError,
    signInNotice,
    suppressNextOnUnauth,
    isSigningOut,
    held,
  } = state;
  const [wishes] = useState(createPlaybackWishes);
  const wishVersion = useSyncExternalStore(wishes.subscribe, wishes.version);
  // eslint-disable-next-line react-hooks/exhaustive-deps -- the version stands for the wishes
  const sessions = useMemo(() => readSessions.map(wishes.show), [readSessions, wishes, wishVersion]);
  const { read: fetchSessions, refresh: refreshSessions } = useShellListRead(
    core,
    core.sessionsList,
  );
  const { read: fetchPending, refresh: refreshPendingSpeakers } = useShellListRead(
    core,
    core.pendingList,
  );
  const { runReadinessCheck, scheduleReadinessPoll, enterNotReady, checkReadiness, retryBoot } =
    useReadiness(core, fetchSessions, fetchPending);
  const { handleSessionEnded, handleForbidden, endLocalSession } = useSessionEnd(core, fetchPending);

  // Called between the hooks above and the client's effect below, as the effect order needs.
  useSyncCallbackRefs(core, scheduleReadinessPoll, enterNotReady, handleSessionEnded, handleForbidden);

  const { ownedApi, live, isStoppedByThisTab } = useLiveClient(
    core,
    apiClient,
    apiClientOptions?.baseUrl,
    apiClientOptions?.fetch,
  );
  const { refreshMe, shellReads } = useMeRead(core, fetchSessions, fetchPending);
  const { signIn, signOut } = useSignInOut(core, fetchSessions, fetchPending);

  const { bootEpochRef, loginRef, signingOutRef } = core;
  const login = useCallback(() => (signingOutRef.current ? null : loginRef.current), [loginRef, signingOutRef]);
  useEffect(() => {
    bootEpochRef.current += 1;
    void runReadinessCheck();

    return () => {
      endEpoch(core);
    };
  }, [core, runReadinessCheck, bootEpochRef]);

  const value = useMemo<SessionContextValue>(
    () => ({
      bootPhase,
      me,
      sessions,
      sessionsError,
      isSessionsLoading,
      pendingCount,
      pendingSpeakersError,
      isPendingLoading,
      bootError,
      signInNotice,
      suppressNextOnUnauth,
      isSigningOut,
      api: ownedApi,
      checkReadiness,
      retryBoot,
      refreshSessions,
      refreshPendingSpeakers,
      refreshMe,
      signIn,
      signOut,
      endLocalSession,
      liveConnection: live?.connection ?? null,
      liveScheduler: live?.scheduler ?? null,
      shellReads,
      isStoppedByThisTab,
      login,
      wishes,
      held,
    }),
    [
      live,
      shellReads,
      isStoppedByThisTab,
      login,
      wishes,
      held,
      bootPhase,
      me,
      sessions,
      sessionsError,
      isSessionsLoading,
      pendingCount,
      pendingSpeakersError,
      isPendingLoading,
      bootError,
      signInNotice,
      suppressNextOnUnauth,
      isSigningOut,
      ownedApi,
      checkReadiness,
      retryBoot,
      refreshSessions,
      refreshPendingSpeakers,
      refreshMe,
      signIn,
      signOut,
      endLocalSession,
    ],
  );

  return (
    <SessionContext.Provider value={value}>
      <LiveUpdatesContext.Provider value={live?.scheduler ?? null}>
        {children}
      </LiveUpdatesContext.Provider>
    </SessionContext.Provider>
  );
}

export function useSession(): SessionContextValue {
  const ctx = useContext(SessionContext);
  if (!ctx) {
    throw new Error('useSession must be used within a SessionProvider');
  }
  return ctx;
}

/** A playback a page read on its own, with this tab's wishes on top, as `sessions` has them (ADR 0145). */
export function useWishedPlayback<T extends PlaybackSession | null>(session: T): T | PlaybackSession {
  const { wishes } = useSession();
  return useSyncExternalStore(wishes.subscribe, () => (session === null ? session : wishes.show(session)));
}
