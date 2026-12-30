import {
  useEffect,
  useRef,
  useState,
  type Dispatch,
  type RefObject,
  type SetStateAction,
} from 'react';
import type { Location, NavigateFunction } from 'react-router';
import type {
  ApiResult,
  Me,
  MotifApiClient,
  PendingSpeakerList,
  PlaybackSession,
  PlaybackSessionList,
  SessionEndReason,
} from '../api';
import type { NormalizedApiError } from '../errors';
import type { LiveConnection } from '../live';
import { createHeldAnswers, isSame, type HeldAnswers } from './heldAnswers';
import type { BootPhase, SignInNotice } from './sessionTypes';

type Setter<T> = Dispatch<SetStateAction<T>>;

/**
 * One of the shell's list reads (listPlaybackSessions, listPendingSpeakers): how to read it,
 * where its result goes, and the refs of its in-flight read (useShellListRead).
 */
export interface ShellListSlot<TList> {
  /** The path handed to the forbidden handler when the read answers 403. */
  readonly operationPath: string;
  readonly read: (client: MotifApiClient, signal: AbortSignal) => Promise<ApiResult<TList>>;
  /** Stores a successful result. */
  readonly apply: (data: TList) => void;
  readonly setError: Setter<NormalizedApiError | null>;
  readonly setIsLoading: Setter<boolean>;
  readonly abortRef: RefObject<AbortController | null>;
  /** A read the user sees (loading state, error alert) is in flight; a silent one takes it over. */
  readonly visibleReadRef: RefObject<boolean>;
  /** The last failure of a silent read, shown when its T9 retry fails too (E14). */
  readonly lastSilentErrorRef: RefObject<NormalizedApiError | null>;
}

/**
 * The provider's state setters and refs, one stable object shared by its hooks. The hooks call
 * each other through the callback refs (enterNotReadyRef …), which SessionProvider keeps current.
 */
export interface SessionCore {
  readonly setBootPhase: Setter<BootPhase>;
  readonly setMe: Setter<Me | null>;
  readonly setSessions: Setter<readonly PlaybackSession[]>;
  readonly setSessionsError: Setter<NormalizedApiError | null>;
  readonly setPendingCount: Setter<number>;
  readonly setPendingSpeakersError: Setter<NormalizedApiError | null>;
  readonly setBootError: Setter<NormalizedApiError | null>;
  readonly setSignInNotice: Setter<SignInNotice>;
  readonly setSuppressNextOnUnauth: Setter<boolean>;
  readonly setIsSigningOut: Setter<boolean>;
  readonly sessionsList: ShellListSlot<PlaybackSessionList>;
  readonly pendingList: ShellListSlot<PendingSpeakerList>;
  readonly liveRef: RefObject<LiveConnection | null>;
  readonly meRef: RefObject<Me | null>;
  /** What this user's pages last read; replaced as a whole with the user (`forgetHeld`). */
  readonly heldRef: RefObject<HeldAnswers>;
  readonly setHeld: Setter<HeldAnswers>;
  /** Sessions this tab sent stopPlayback for (N4 (b)); dropped with the session data. */
  readonly stoppedSessionIdsRef: RefObject<Set<string>>;
  /** Counts the ends of sessions, so what belongs to an earlier login can be told apart. */
  readonly loginRef: RefObject<number>;
  readonly bootPhaseRef: RefObject<BootPhase>;
  readonly locationRef: RefObject<Location>;
  readonly navigateRef: RefObject<NavigateFunction>;
  readonly readinessPollMsRef: RefObject<number | undefined>;
  readonly apiRef: RefObject<MotifApiClient | null>;
  readonly bootEpochRef: RefObject<number>;
  readonly signingOutRef: RefObject<boolean>;
  readonly unconfirmedSignOutRef: RefObject<boolean>;
  /**
   * True while this tab holds a signed-in session it got from getMe or login. Only the end of
   * such a session shows "Your session has ended. Sign in again."; a 401 at boot is the
   * normal "not signed in" answer and shows the plain sign-in form (sign-in.md E9).
   */
  readonly hadSessionRef: RefObject<boolean>;
  readonly isRefreshingRightsRef: RefObject<boolean>;
  readonly backoffIndexRef: RefObject<number>;
  readonly pollTimerRef: RefObject<number | null>;
  readonly readinessAbortRef: RefObject<AbortController | null>;
  readonly meAbortRef: RefObject<AbortController | null>;
  /** The getMe re-read of refreshMe and the live view; aborted with the session. */
  readonly meReadAbortRef: RefObject<AbortController | null>;
  readonly enterNotReadyRef: RefObject<(retryAfterSeconds?: number) => void>;
  readonly handleSessionEndedRef: RefObject<(reason: SessionEndReason) => void>;
  readonly handleForbiddenRef: RefObject<(operationPath: string) => void>;
  readonly scheduleReadinessPollRef: RefObject<(delayMs: number) => void>;
}

export interface SessionStoreOptions {
  readonly apiClient: MotifApiClient | undefined;
  readonly location: Location;
  readonly navigate: NavigateFunction;
  readonly readinessPollMs: number | undefined;
}

function useShellListState<TItem>(initial: TItem) {
  const [value, setValue] = useState<TItem>(initial);
  const [error, setError] = useState<NormalizedApiError | null>(null);
  const [isLoading, setIsLoading] = useState(false);
  const abortRef = useRef<AbortController | null>(null);
  const visibleReadRef = useRef(false);
  const lastSilentErrorRef = useRef<NormalizedApiError | null>(null);
  // useState, not useMemo: React may drop a memo's cache, and a new identity
  // would restart the effects that depend on the core.
  const [refs] = useState(() => ({
    setValue,
    setError,
    setIsLoading,
    abortRef,
    visibleReadRef,
    lastSilentErrorRef,
  }));
  return { value, error, isLoading, refs };
}

/** The provider's state and its stable core of setters and refs (SessionCore). */
export function useSessionStore({ apiClient, location, navigate, readinessPollMs }: SessionStoreOptions) {
  const [bootPhase, setBootPhase] = useState<BootPhase>('booting');
  const [me, setMe] = useState<Me | null>(null);
  const sessions = useShellListState<readonly PlaybackSession[]>([]);
  const pending = useShellListState(0);
  const [bootError, setBootError] = useState<NormalizedApiError | null>(null);
  const [signInNotice, setSignInNotice] = useState<SignInNotice>(null);
  const [suppressNextOnUnauth, setSuppressNextOnUnauth] = useState(false);
  const [isSigningOut, setIsSigningOut] = useState(false);

  const liveRef = useRef<LiveConnection | null>(null);
  const meRef = useRef<Me | null>(null);
  const [held, setHeld] = useState(createHeldAnswers);
  const heldRef = useRef(held);
  const stoppedSessionIdsRef = useRef(new Set<string>());
  const loginRef = useRef(0);
  const bootPhaseRef = useRef<BootPhase>(bootPhase);
  const locationRef = useRef(location);
  const navigateRef = useRef(navigate);
  const readinessPollMsRef = useRef(readinessPollMs);
  const apiRef = useRef<MotifApiClient | null>(apiClient ?? null);
  const bootEpochRef = useRef(0);
  const signingOutRef = useRef(false);
  const unconfirmedSignOutRef = useRef(false);
  const hadSessionRef = useRef(false);
  const isRefreshingRightsRef = useRef(false);
  const backoffIndexRef = useRef(0);
  const pollTimerRef = useRef<number | null>(null);
  const readinessAbortRef = useRef<AbortController | null>(null);
  const meAbortRef = useRef<AbortController | null>(null);
  const meReadAbortRef = useRef<AbortController | null>(null);
  const enterNotReadyRef = useRef<(retryAfterSeconds?: number) => void>(() => undefined);
  const handleSessionEndedRef = useRef<(reason: SessionEndReason) => void>(() => undefined);
  const handleForbiddenRef = useRef<(operationPath: string) => void>(() => undefined);
  const scheduleReadinessPollRef = useRef<(delayMs: number) => void>(() => undefined);

  useEffect(() => {
    bootPhaseRef.current = bootPhase;
    locationRef.current = location;
    navigateRef.current = navigate;
    readinessPollMsRef.current = readinessPollMs;
  }, [bootPhase, location, navigate, readinessPollMs]);

  useEffect(() => {
    meRef.current = me;
  }, [me]);

  const sessionsRefs = sessions.refs;
  const pendingRefs = pending.refs;
  // Built once (see useShellListState): the effects depend on its identity.
  const [core] = useState<SessionCore>(() => ({
    setBootPhase,
    setMe,
    setSessions: sessionsRefs.setValue,
    setSessionsError: sessionsRefs.setError,
    setPendingCount: pendingRefs.setValue,
    setPendingSpeakersError: pendingRefs.setError,
    setBootError,
    setSignInNotice,
    setSuppressNextOnUnauth,
    setIsSigningOut,
    sessionsList: {
      ...sessionsRefs,
      operationPath: '/playback/sessions',
      read: (client, signal) => client.listPlaybackSessions({ signal }),
      // The same answer again draws nothing again.
      apply: ({ items }) => sessionsRefs.setValue((before) => (isSame(before, items) ? before : items)),
    },
    pendingList: {
      ...pendingRefs,
      operationPath: '/pending-speakers',
      read: (client, signal) => client.listPendingSpeakers({ signal }),
      apply: (data) => pendingRefs.setValue(data.items.length),
    },
    liveRef,
    meRef,
    heldRef,
    setHeld,
    stoppedSessionIdsRef,
    loginRef,
    bootPhaseRef,
    locationRef,
    navigateRef,
    readinessPollMsRef,
    apiRef,
    bootEpochRef,
    signingOutRef,
    unconfirmedSignOutRef,
    hadSessionRef,
    isRefreshingRightsRef,
    backoffIndexRef,
    pollTimerRef,
    readinessAbortRef,
    meAbortRef,
    meReadAbortRef,
    enterNotReadyRef,
    handleSessionEndedRef,
    handleForbiddenRef,
    scheduleReadinessPollRef,
  }));

  const state = {
    bootPhase,
    me,
    sessions: sessions.value,
    sessionsError: sessions.error,
    isSessionsLoading: sessions.isLoading,
    pendingCount: pending.value,
    pendingSpeakersError: pending.error,
    isPendingLoading: pending.isLoading,
    bootError,
    signInNotice,
    suppressNextOnUnauth,
    isSigningOut,
    held,
  };
  return { state, core };
}

/**
 * Keeps the callback refs current, through which the hooks call each other. Its effect runs
 * after the ref syncs of useSessionStore and before the client and boot effects.
 */
export function useSyncCallbackRefs(
  core: SessionCore,
  scheduleReadinessPoll: (delayMs: number) => void,
  enterNotReady: (retryAfterSeconds?: number) => void,
  handleSessionEnded: (reason: SessionEndReason) => void,
  handleForbidden: (operationPath: string) => void,
): void {
  const { scheduleReadinessPollRef, enterNotReadyRef, handleSessionEndedRef, handleForbiddenRef } =
    core;
  useEffect(() => {
    scheduleReadinessPollRef.current = scheduleReadinessPoll;
    enterNotReadyRef.current = enterNotReady;
    handleSessionEndedRef.current = handleSessionEnded;
    handleForbiddenRef.current = handleForbidden;
  }, [
    scheduleReadinessPoll,
    enterNotReady,
    handleSessionEnded,
    handleForbidden,
    scheduleReadinessPollRef,
    enterNotReadyRef,
    handleSessionEndedRef,
    handleForbiddenRef,
  ]);
}

export function clearPollTimer(core: SessionCore): void {
  if (core.pollTimerRef.current !== null) {
    window.clearTimeout(core.pollTimerRef.current);
    core.pollTimerRef.current = null;
  }
}

export function abortInFlightRequests(core: SessionCore): void {
  const { sessionsList, pendingList } = core;
  core.readinessAbortRef.current?.abort();
  core.readinessAbortRef.current = null;
  sessionsList.abortRef.current?.abort();
  sessionsList.abortRef.current = null;
  sessionsList.visibleReadRef.current = false;
  pendingList.visibleReadRef.current = false;
  pendingList.abortRef.current?.abort();
  pendingList.abortRef.current = null;
  core.meAbortRef.current?.abort();
  core.meAbortRef.current = null;
  core.meReadAbortRef.current?.abort();
  core.meReadAbortRef.current = null;
}

/** The caller is no administrator: no pending speakers to count. */
export function clearPendingCount(core: SessionCore): void {
  core.setPendingCount(0);
  core.setPendingSpeakersError(null);
}

function forgetHeld(core: SessionCore): void {
  core.heldRef.current = createHeldAnswers();
  core.setHeld(core.heldRef.current);
}

/** Who is signed in, as the server just said. Another tab may have signed in someone else. */
export function setUser(core: SessionCore, me: Me): void {
  const before = core.meRef.current;
  if (before !== null && before.id !== me.id) forgetHeld(core);
  core.meRef.current = me;
  core.setMe((shown) => (isSame(shown, me) ? shown : me));
}

export function clearAllSessionData(core: SessionCore): void {
  core.loginRef.current += 1;
  forgetHeld(core);
  core.meRef.current = null;
  core.stoppedSessionIdsRef.current.clear();
  core.setMe(null);
  core.setSessions([]);
  core.setSessionsError(null);
  core.sessionsList.setIsLoading(false);
  clearPendingCount(core);
  core.pendingList.setIsLoading(false);
  core.setBootError(null);
}

/** Ends the boot epoch: drops the poll timer and every in-flight read. */
export function endEpoch(core: SessionCore): void {
  core.bootEpochRef.current += 1;
  clearPollTimer(core);
  abortInFlightRequests(core);
}
