import type {
  ApiResult,
  Me,
  MotifApiClient,
  PendingSpeakerList,
  PlaybackSession,
  PlaybackSessionList,
} from '../api';
import type { NormalizedApiError } from '../errors';
import type { LiveConnection, RereadScheduler } from '../live';
import type { HeldAnswers } from './heldAnswers';
import type { PlaybackWishes } from './playbackWishes';

export type BootPhase =
  | 'booting'
  | 'not_ready'
  | 'unauthenticated'
  | 'authenticated'
  | 'boot_error';

export type SignInNotice =
  | null
  | { readonly kind: 'session_ended' }
  | { readonly kind: 'unconfirmed_signout'; readonly networkFailure: boolean };

/**
 * Why a page ends the local session (ia.md section 7):
 * - 'signed_out': the session was ended on purpose by this browser (deleteMyAccount,
 *   endMySession on the current session, endUserSessions or deleteUser on oneself). Same
 *   path as a confirmed sign-out: plain /signin, no notice, no ?next=.
 * - 'session_ended': the server no longer accepts the session (a 401 unauthenticated the
 *   page saw itself). Same path as a failed renewal: /signin?next=<current route> with
 *   "Your session has ended. Sign in again."
 */
export type LocalSessionEndReason = 'signed_out' | 'session_ended';

/**
 * The shell's silent re-reads for the live-updates scheduler (CD2 live-updates.md section 6,
 * "Shell" column). They update the held `me`, `sessions` and `pendingCount` without a loading
 * state and keep the old data on failure (N1, E14). A result of `true` means the read was
 * superseded or skipped (not a failure).
 */
export interface ShellLiveReads {
  readonly me: () => Promise<ApiResult<Me> | boolean>;
  readonly sessions: () => Promise<ApiResult<PlaybackSessionList> | boolean>;
  readonly pendingSpeakers: () => Promise<ApiResult<PendingSpeakerList> | boolean>;
  /**
   * E14: the silent read and its T9 retry both failed. Shows the last failure as the held
   * error over the old data (sessionsError / pendingSpeakersError) until a read succeeds.
   */
  readonly showSessionsFailure: () => void;
  readonly showPendingSpeakersFailure: () => void;
}

export interface SessionContextValue {
  readonly bootPhase: BootPhase;
  readonly me: Me | null;
  readonly sessions: readonly PlaybackSession[];
  readonly sessionsError: NormalizedApiError | null;
  readonly isSessionsLoading: boolean;
  readonly pendingCount: number;
  readonly pendingSpeakersError: NormalizedApiError | null;
  readonly isPendingLoading: boolean;
  readonly bootError: NormalizedApiError | null;
  readonly signInNotice: SignInNotice;
  readonly suppressNextOnUnauth: boolean;
  readonly isSigningOut: boolean;
  readonly api: MotifApiClient | null;
  readonly checkReadiness: () => Promise<void>;
  readonly retryBoot: () => Promise<void>;
  readonly refreshSessions: () => Promise<void>;
  readonly refreshPendingSpeakers: () => Promise<void>;
  /**
   * Re-reads getMe and updates `me` (navigation, role label, Administration entry), for
   * example after updateMe or a change of the caller's administrator status. A 401 takes
   * the session-end path and a 503 database_unavailable the readiness gate, as at boot; any
   * other failure, such as a network failure, keeps the current `me`.
   */
  readonly refreshMe: () => Promise<void>;
  readonly signIn: (username: string, password: string) => Promise<ApiResult<Me>>;
  readonly signOut: () => Promise<void>;
  /**
   * Ends the local session without calling the server: clears every cached resource and
   * rights, aborts in-flight requests and replaces the history entry with /signin. Use it
   * after deleteMyAccount, endMySession on the current session, or a 401 unauthenticated.
   */
  readonly endLocalSession: (reason: LocalSessionEndReason) => void;
  /**
   * The tab's one live-updates stream (CON-APP-002): created with the API client, started once
   * getMe or login returned Me, closed on every session end, sign-out and the readiness gate.
   */
  readonly liveConnection: LiveConnection | null;
  /** The re-read scheduler fed by `liveConnection`; also provided as LiveUpdatesContext. */
  readonly liveScheduler: RereadScheduler | null;
  /** The shell's silent re-reads (getMe, listPlaybackSessions, listPendingSpeakers). */
  readonly shellReads: ShellLiveReads;
  /** Whether this tab sent stopPlayback for the session (rule N4 (b): no "has ended" toast). */
  readonly isStoppedByThisTab: (sessionId: string) => boolean;
  /**
   * The number of the login that holds this tab; null while it signs out. An answer that comes after
   * its page has gone compares it before it says anything: another user may read the tab by then.
   */
  readonly login: () => number | null;
  /** What this tab asked of a playback and shows before the answer; `sessions` has it on top (ADR 0145). */
  readonly wishes: PlaybackWishes;
  /** What this user last read of large lists, to show at once while it is read again. */
  readonly held: HeldAnswers;
}
