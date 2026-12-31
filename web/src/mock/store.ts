import type { CallerRights, ChangeEvent, Me, PendingSpeaker, PlaybackSession, SourceStatus, Schemas,
} from '../api';
import { newId } from './ids';
import {
  MockEventHub,
  type EmitOptions,
  type EventAudience,
  type RequestLogEntry,
  type StreamObservation,
  type StreamOpenFault,
} from './events';
import {
  MockWorld,
  type MockAccount,
  type MockAuthSession,
  type MockInvitationView,
  type MockUser,
  type MockUserRights,
} from './world';
import type {
  ItemKind,
  MockGrant,
  MockPermissions,
  MockRoom,
  MockSpeakerGroup,
  MockUserGroup,
} from './permissions';
import {
  getScenarioConfig,
  isMockScenarioName,
  type MockAuthState,
  type MockFaultSpec,
  type MockLogoutBehavior,
  type MockRefreshBehavior,
  type MockScenarioName,
} from './scenarios';
import { MockSpotify } from './spotify';
import type { MockCoverPicture, MockPhoneOptions, MockPhoneSong } from './phone';
import { MockPlayback, type MockStartFaultKind, type MockStartFaultOptions, type SessionLifecycle } from './playback';
import { MockLibraries } from './libraries';
import type { MockUploadBehavior } from './libraryFiles';
import type { ItemErrorCode, MockQueueEditInput } from './fileSessions';
import type { MockNodeSeed } from './libraryFixtures';
import { planFromSeed, positionInNewSize, type MockPlace, type MockPosition, type MockRoomPlan } from './roomPlans';
import {
  speakerFromSeed,
  type MockSpeaker,
  type MockSpeakerSeed,
  type MockStopResult,
} from './speakers';

/** The pairing code the node shows for one pending speaker, and whether it has expired. */
interface MockPairing {
  code: string;
  expired: boolean;
  /** Set for codes created at run time; seeded codes expire only by control. */
  expiresAtMs?: number;
}

/** A pending node a test adds (C3.2); every member has a default. */
export interface MockPendingNodeSeed {
  readonly id?: string;
  readonly placeholderName?: string;
  /** `sha256:` plus 64 hex digits (the node's key fingerprint). */
  readonly nodeIdentity?: string;
  readonly address?: string;
  /** The code the node shows; null when node setup has not shown one yet. */
  readonly pairingCode?: string | null;
}

export interface MockStoreState {
  readonly scenario: MockScenarioName;
  readonly ready: boolean;
  readonly authState: MockAuthState;
  readonly currentUser: Me;
  readonly refreshBehavior: MockRefreshBehavior;
  readonly logoutBehavior: MockLogoutBehavior;
  readonly playbackSessions: readonly PlaybackSession[];
  readonly pendingSpeakers: readonly PendingSpeaker[];
  /** Pairing codes of the pending speakers (never in the App API list), by speaker ID. */
  readonly pairingCodes: Readonly<Record<string, string>>;
  /** Adopted speakers (C3), with their node-side state: outputs and stored logs included. */
  readonly speakers: readonly MockSpeaker[];
  readonly serverControlFingerprint: string;
  readonly faults: Readonly<Record<string, MockFaultSpec>>;
  readonly delayMs: number;
  /** All accounts, without passwords or reset codes. */
  readonly users: readonly MockUser[];
  /** Live sign-in sessions of every account (never tokens). */
  readonly authSessions: readonly MockAuthSessionState[];
  /** Invitations in their contract shape, newest first (never tokens). */
  readonly invitations: readonly MockInvitationView[];
  readonly currentSessionId: string | null;
}

export interface MockAuthSessionState {
  readonly id: string;
  readonly userId: string;
  readonly deviceLabel: string | null;
  readonly createdAt: string;
  readonly lastRefreshedAt: string;
  readonly current: boolean;
}

/**
 * Test-only control handle exposed on window.__MOTIF_MOCK__ during mocked runs.
 * Excluded from production builds (CON-APP-003).
 */
export interface MotifMockControlHandle {
  setScenario(scenario: MockScenarioName): void;
  getScenario(): MockScenarioName;
  getState(): MockStoreState;
  setReady(ready: boolean): void;
  setAuthState(authState: MockAuthState): void;
  setLogoutBehavior(behavior: MockLogoutBehavior): void;
  setFault(path: string, fault: MockFaultSpec | null): void;
  setDelayMs(ms: number): void;
  reset(scenario?: MockScenarioName): void;
  /** Mock-only: issues a valid single-use signup link (`<origin>/signup#token=<token>`). */
  mintSignupLink(): string;
  /** Mock-only: issues a recovery link for a standard user (`<origin>/recover/link#token=<token>`), or null. */
  mintRecoveryLink(username: string): string | null;
  /** Mock-only: reads the account's current reset code, or null when the user is unknown. */
  getResetCode(username: string): string | null;

  /* Speaker controls (C3; mock-only, never App API routes). */
  /** Takes a speaker online or offline like the liveness tracker: emits `speaker` `resource_changed`. */
  setSpeakerOnline(speakerId: string, online: boolean): void;
  /** Replaces the outputs the node offers (and optionally the selection) without an event, as a node change would. */
  setSpeakerOutputs(
    speakerId: string,
    outputs: readonly { id: string; label: string }[],
    selectedOutputId?: string | null,
  ): void;

  /* Playback controls (C5.1; mock-only). Each throws a RangeError for an unknown session or member. */
  /** The server ends the session (source wait expired, outputs lost): `playbackSession` deleted, `speaker` changed per member. */
  endPlaybackSession(sessionId: string): void;
  /** The lifecycle or source status changes (Starting, phone connected, reconnect wait, source error); `playbackSession` changed. */
  setSessionState(
    sessionId: string,
    change: { readonly lifecycle?: SessionLifecycle; readonly sourceStatus?: SourceStatus },
  ): void;
  /** startPlayback fails while preparing: `502 node_refused` or `504 node_timeout` naming a speaker; null clears. */
  setStartFault(kind: MockStartFaultKind | null, options?: MockStartFaultOptions): void;
  /** How an online speaker answers a stop: `refused` (Stop failed) or `unconfirmed`; null restores `confirmed`. '*' is every speaker. */
  setStopFailure(speakerId: string, result: 'refused' | 'unconfirmed' | null): void;

  /* Volume and pairing controls (C5.2; mock-only). Each throws a RangeError for an unknown session or one that cannot take the change. */
  /** The session's incarnation rises as another person's change would; `playbackSession` changed. */
  bumpIncarnation(sessionId: string): void;
  /** A phone asks to pair on a Bluetooth session in its source wait; the starter sees `bluetoothPairing` (`awaiting_answer`, 30 s) with this six-digit code (default 123456). Returns the attempt ID. */
  requestBluetoothPairing(sessionId: string, comparisonCode?: string): string;
  /** The connected phone of a Bluetooth session plays this song; `{}` when it names none. `playbackSession` changed, same incarnation (D-237). A new song has no cover yet. Returns its track ID. */
  setBluetoothTrack(sessionId: string, song: MockPhoneSong): string | undefined;
  /** The cover of the song `trackId` (default: the current one) arrives, `png` by default; false when the song is no longer current (FR-AUDIO-023). */
  setBluetoothCover(sessionId: string, cover?: { readonly trackId?: string; readonly picture?: MockCoverPicture }): boolean;
  /** The user pauses or resumes on the phone (`sourceStatus` `paused` or `connected`); disconnecting is `setSessionState` `reconnect_wait`. */
  setBluetoothPlayback(sessionId: string, state: 'playing' | 'paused'): void;
  /** How the phone behaves for the controls: obeying or silent (`504 phone_no_response`), the controls it takes, and the covers of the songs it skips to. */
  setBluetoothPhone(sessionId: string, options: MockPhoneOptions): void;

  /* Library controls (C6.1; mock-only): changes from elsewhere. Each throws a RangeError for an unknown library, folder or item and emits `library`. */
  /** Another administrator deletes the library, even while a queue uses it. */
  deleteLibraryExternally(libraryId: string): void;
  /** Another administrator publishes or unpublishes the library, even while a queue uses it. */
  setLibraryPublishedExternally(libraryId: string, published: boolean): void;
  /** Another administrator enables or disables the library, even while a queue uses it. */
  setLibraryEnabledExternally(libraryId: string, enabled: boolean): void;
  /** While true, a queue "uses" the library: a path or mount change, disabling, unpublishing and deleting answer `409 library_in_use`. */
  setLibraryInUse(libraryId: string, inUse: boolean): void;
  cutLibraryCovers(keep: number): void;
  /** Changes how uploads behave until the next reset: a delay, `507 storage_full` (always or at the Nth upload), the size limit and the concurrency limit. */
  setLibraryUploadBehavior(behavior: MockUploadBehavior): void;
  /** Files or folders appear in a folder (folderId null: the root); returns their new item IDs. */
  addLibraryEntries(libraryId: string, folderId: string | null, entries: readonly MockNodeSeed[]): string[];
  /** A file or folder (with its contents) disappears from its folder. */
  removeLibraryEntry(libraryId: string, itemId: string): void;

  /* File-session and queue controls (C6.2; mock-only). Each throws a RangeError for an unknown session, one without a queue, or a change it cannot take. */
  /** Another user presses Next (or the track changes): the next item that opens becomes current, failing ones are skipped; with none left the session ends (stopping, then deleted). */
  advanceQueue(sessionId: string): void;
  /** A later (pending) item cannot be opened when the queue reaches it: it is skipped with `file.lastItemError` (default `unreadable`). Silent until then. */
  failQueueItem(sessionId: string, position: number, code?: ItemErrorCode): void;
  /** Another user edits the queue (append, move, remove): new revision, `queue` and `playbackSession` changed. */
  editQueueElsewhere(sessionId: string, edit: MockQueueEditInput): void;
  /** The current file plays to its end (connected sessions): Next's order, `one` plays it again, nothing left ends the session; `retry` after a timed-out library check. No timer ever calls this. */
  endCurrentFile(sessionId: string): 'moved' | 'ended' | 'retry';
  /** The duration of the queue item at `position` (`file.mediaDurationMs` while current); null or out of 1 s to 24 h is unknown. */
  setMediaDuration(sessionId: string, position: number, durationMs: number | null): void;
  /** The clock `file.mediaPositionMs` advances from (ms, like `Date.now`; only connected sessions with a known duration advance, never past it); null restores the real clock. */
  setMediaClock(now: (() => number) | null): void;
  /** The retained media position (`file.mediaPositionMs`, "Paused at 1:23"); `playbackSession` changed. */
  setPausePosition(sessionId: string, mediaPositionMs: number | null): void;
  /** Every later shuffle (the `shuffle` edit, `shuffle: true` on a start or an append) follows this seed, so the order can be predicted; null (the default) is random. A scenario reset forgets it. */
  setShuffleSeed(seed: number | null): void;

  /* Room controls (C4.3; mock-only). */
  /** A session starts in the room: its online members play, the offline ones are skipped. Returns the session ID. */
  startRoomPlayback(roomId: string, sourceKind?: 'bluetooth' | 'file'): string;
  /** The room's session ends; a no-op when the room is idle. */
  stopRoomPlayback(roomId: string): void;
  /** While set, the room's session cannot be stopped: deleting the room fails with `500` and changes nothing (E10, NFR-ROOM-001), and stopPlayback reports every online member `refused`; '*' is every room. */
  setRoomStopFailure(roomId: string, fail: boolean): void;

  /* Speaker-group controls (C4.4; mock-only). */
  /** A session starts on the group: its online members play, the offline ones are skipped. Returns the session ID. */
  startSpeakerGroupPlayback(speakerGroupId: string): string;
  /** The group's session ends; a no-op when the group is idle. */
  stopSpeakerGroupPlayback(speakerGroupId: string): void;

  /* Rights control (C4.10c; mock-only). */
  /** Replaces a user's direct grants of one kind as `replaceUserGrants` does and emits `rights` `resource_changed` to the user and administrators. */
  replaceDirectGrants(userId: string, kind: ItemKind, grants: readonly MockGrant[]): void;

  /* User-group and account controls (C4.11; mock-only): changes by another administrator. */
  /** Deletes a user group (not the default one) as `deleteUserGroup` does, with its events (E5, E12). */
  deleteUserGroup(userGroupId: string): void;
  /** Deletes an account as `deleteUser` does, with its `user`, `invitation` and `userGroup` events (E6, E8). */
  deleteAccount(userId: string): void;

  /* Room-plan controls (C4.12; mock-only): changes by another manager. Each throws a RangeError for an unknown room, speaker or plan. */
  /** Creates or resizes a room's plan as `putRoomPlan` does (positions beyond it are cleared) and emits `roomPlan` changed. */
  putRoomPlanExternally(roomId: string, size: { width: number; height: number }): void;
  /** Places (or, with null, clears) a member speaker's position as `setRoomSpeakerPosition` does and emits `roomPlan` changed. */
  setSpeakerPositionExternally(speakerId: string, position: { x: number; y: number } | null): void;

  /* Adoption controls (C3.2; mock-only). */
  /**
   * A new node registers (registerNode): it appears pending, with a pairing code valid for 10
   * minutes unless `pairingCode` is null. Emits `pendingSpeaker` `resource_changed` to administrators.
   */
  addPendingNode(node?: MockPendingNodeSeed): PendingSpeaker & { readonly pairingCode: string | null };
  /** The pairing code the node of a pending speaker shows, or null (no code, expired, or unknown). */
  getPairingCode(speakerId: string): string | null;

  /* Event stream controls (C2; never App API routes, mock-only). */
  /** Emits a `ChangeEvent` to every open stream, or one sign-in session's; validated against the contract. */
  emitEvent(event: ChangeEvent, options?: EmitOptions): void;
  /** Runs a store mutation, then emits the event(s) (never when it throws). */
  mutateAndEmit<T>(
    mutation: () => T,
    events: ChangeEvent | readonly ChangeEvent[] | ((result: T) => ChangeEvent | readonly ChangeEvent[]),
    options?: EmitOptions,
  ): T;
  /** Network error on every open stream. */
  dropStreams(): void;
  /** Sends `signed_out` and closes the streams, ends the session(s); later calls answer 401. */
  signOutStreams(sessionId?: string): void;
  /** Answers the next open(s) with an error (marked fault: header `X-Motif-Mock-Fault`). */
  failNextStreamOpen(fault: StreamOpenFault): void;
  /** Open streams (per session, total) and the Last-Event-ID received by each open. */
  getStreamObservation(): StreamObservation;
  /** Every mock request (operationId, method, path, time) since the last clear. */
  getRequestLog(): RequestLogEntry[];
  clearRequestLog(): void;
}

function defaultOrigin(): string {
  const origin = globalThis.location?.origin;
  return typeof origin === 'string' && origin !== 'null' ? origin : 'http://localhost';
}

/** Normalizes fault keys so '/me' and '/api/v1/me' refer to the same endpoint. */
export function normalizeFaultPath(rawPath: string): string {
  const trimmed = rawPath.trim();
  if (trimmed === '*') {
    return '*';
  }
  const withoutApiPrefix = trimmed.startsWith('/api/v1')
    ? trimmed.slice('/api/v1'.length)
    : trimmed;
  if (withoutApiPrefix === '' || withoutApiPrefix === '/') {
    return '/';
  }
  const withLeadingSlash = withoutApiPrefix.startsWith('/')
    ? withoutApiPrefix
    : `/${withoutApiPrefix}`;
  return withLeadingSlash.length > 1 && withLeadingSlash.endsWith('/')
    ? withLeadingSlash.slice(0, -1)
    : withLeadingSlash;
}

/** Resolves ?mockScenario=<name> from a URL query string, falling back cleanly. */
export function resolveScenarioFromSearch(
  search: string,
  fallback: MockScenarioName = 'user',
): MockScenarioName {
  const param = new URLSearchParams(search).get('mockScenario');
  return isMockScenarioName(param) ? param : fallback;
}

/**
 * Stateful in-memory store driving the MSW App API mock handlers.
 * Keeps no secret credentials and resets cleanly between tests or scenarios.
 */
export class MockStore {
  private scenario!: MockScenarioName;
  private ready!: boolean;
  private authState!: MockAuthState;
  private currentUserId!: string;
  private lastKnownUser!: Me;
  private world!: MockWorld;
  private refreshBehavior!: MockRefreshBehavior;
  private logoutBehavior!: MockLogoutBehavior;
  private sessionStore!: MockPlayback;
  private libraryStore!: MockLibraries;
  private pendingSpeakers!: PendingSpeaker[];
  private speakers!: MockSpeaker[];
  private roomPlans!: Map<string, MockRoomPlan>;
  /** The floors of the house, the lowest first (D-288). */
  floors!: Schemas['Floor'][];
  private pairings!: Map<string, MockPairing>;
  private rejectedIds!: Set<string>;
  private stopResults!: Map<string, MockStopResult>;
  private serverControlFingerprint!: string;
  private faults!: Map<string, MockFaultSpec>;
  private delayMs!: number;
  private spotifyStore!: MockSpotify;
  private readonly events = new MockEventHub();

  constructor(initialScenario: MockScenarioName = 'user') {
    this.reset(initialScenario);
  }

  /** Resets the store to the specified scenario, or re-seeds the active scenario. */
  reset(scenario?: MockScenarioName): void {
    const targetScenario = scenario ?? this.scenario;
    const config = getScenarioConfig(targetScenario);
    this.scenario = targetScenario;
    this.ready = config.ready;
    this.authState = config.authState;
    this.world = new MockWorld(config.world, () => this.speakers);
    this.world.onSessionsEnded = (ids) => this.events.endSessionStreams(ids);
    this.currentUserId = config.currentUser.id;
    this.lastKnownUser = structuredClone(config.currentUser);
    if (this.world.accountById(config.currentUser.id) === undefined) {
      this.world.upsertAccount(config.currentUser);
    }
    this.refreshBehavior = config.refreshBehavior;
    this.logoutBehavior = config.logoutBehavior;
    // Libraries first: the file sessions resolve their seeded queues against them (C6.2).
    this.libraryStore = new MockLibraries(this, config.libraries ?? []);
    // Libraries are the fourth grantable kind: the evaluator reads the live list (FEAT-021.7).
    this.world.permissions.setLibrarySource(() => this.libraryStore.libraries);
    this.sessionStore = new MockPlayback(
      this,
      config.playbackSessions,
      config.fileQueues ?? [],
      config.connectsRememberedPhones,
    );
    this.pendingSpeakers = structuredClone([...config.pendingSpeakers]);
    this.speakers = (config.speakers ?? []).map(speakerFromSeed);
    this.spotifyStore = new MockSpotify(config.spotify, (ref) => {
      if (ref.kind === 'speaker') {
        return this.findSpeaker(ref.id) ?? null;
      }
      const room = this.world.permissions.findRoom(ref.id);
      return room
        ? { name: room.name, online: this.world.permissions.roomMemberIds(room.id).some((id) => this.findSpeaker(id)?.online) }
        : null;
    });
    this.floors = structuredClone([...(config.floors ?? [])]);
    this.roomPlans = new Map(
      (config.roomPlans ?? []).map((seed) => [seed.roomId, planFromSeed(seed)]),
    );
    this.pairings = new Map(
      // A seeded code whose pending speaker lists no expiry has expired.
      Object.entries(config.pairingCodes ?? {}).map(([id, code]) => [
        id,
        {
          code,
          expired:
            config.pendingSpeakers.find((pending) => pending.id === id)?.pairingCodeExpiresAt === null,
        },
      ]),
    );
    this.rejectedIds = new Set();
    this.stopResults = new Map();
    this.serverControlFingerprint = config.serverControlFingerprint;
    this.faults = new Map(
      Object.entries(config.faults).map(([path, fault]) => [
        normalizeFaultPath(path),
        structuredClone(fault),
      ]),
    );
    this.delayMs = config.delayMs;
    this.events.reset();
    this.events.setPrincipalResolver((sessionId) => {
      const session = this.world.sessionById(sessionId);
      const account = session ? this.world.accountById(session.userId) : undefined;
      return account ? { userId: account.id, isAdmin: account.isAdmin } : null;
    });
    for (const fault of config.streamOpenFaults ?? []) {
      this.events.failNextOpen(fault);
    }
    this.ensureCurrentSession();
  }

  /** The Spotify experiment (FR-AUDIO-004). */
  get spotify(): MockSpotify {
    return this.spotifyStore;
  }

  /** The event stream of this mock server runtime (`GET /events`). */
  getEventHub(): MockEventHub {
    return this.events;
  }

  /**
   * Runs a store mutation and, only when it returned without throwing, emits the matching
   * event(s), so a re-read already returns the new state (the store stays the one source of
   * truth). `events` may be built from the mutation's result.
   */
  mutateAndEmit<T>(
    mutation: () => T,
    events: ChangeEvent | readonly ChangeEvent[] | ((result: T) => ChangeEvent | readonly ChangeEvent[]),
    options?: EmitOptions,
  ): T {
    const result = mutation();
    const resolved = typeof events === 'function' ? events(result) : events;
    for (const event of Array.isArray(resolved) ? resolved : [resolved as ChangeEvent]) {
      this.events.emit(event, options);
    }
    return result;
  }

  /** Emits `user` `resource_changed` to the user and administrators (A2 audience rule). */
  emitUserChanged(userId: string): void {
    this.events.emit(
      { type: 'resource_changed', resourceType: 'user', resourceId: userId },
      { audience: { userId, admins: true } },
    );
  }

  /** Emits `user` `resource_deleted` to administrators. */
  emitUserDeleted(userId: string): void {
    this.events.emit(
      { type: 'resource_deleted', resourceType: 'user', resourceId: userId },
      { audience: { admins: true } },
    );
  }

  /** Emits `invitation` `resource_changed` to administrators. */
  emitInvitationChanged(invitationId: string): void {
    this.events.emit(
      { type: 'resource_changed', resourceType: 'invitation', resourceId: invitationId },
      { audience: { admins: true } },
    );
  }

  /**
   * Emits `rights` `resource_changed` to `RightsAudience` (A4): the user whose rights changed and
   * the administrators (setAdministratorStatus; grant replacements use the same audience).
   */
  emitRightsChanged(userId: string): void {
    this.events.emit(
      { type: 'resource_changed', resourceType: 'rights', resourceId: userId },
      { audience: this.rightsAudience(userId) },
    );
  }

  /**
   * Deletes an account the way the server does: its `user` deletion, the `invitation` changes
   * of every invitation that named it, and the `signed_out` of its sessions.
   */
  deleteAccountAndEmit(userId: string): void {
    const named = this.world.invitations
      .filter((invitation) => invitation.createdBy === userId || invitation.redeemedBy === userId)
      .map((invitation) => invitation.id);
    // Read before the delete: the member counts of these groups change (A4 `deleteAccount`).
    const groupIds = this.permissions.userGroupIdsOf(userId);
    this.world.deleteAccount(userId);
    this.emitUserDeleted(userId);
    for (const id of named) {
      this.emitInvitationChanged(id);
    }
    for (const id of groupIds) {
      this.emitUserGroupChanged(id);
    }
  }

  /** Emits `userGroup` `resource_changed` to administrators (A4: `events.Administrators`). */
  emitUserGroupChanged(groupId: string): void {
    this.events.emit(
      { type: 'resource_changed', resourceType: 'userGroup', resourceId: groupId },
      { audience: { admins: true } },
    );
  }

  /**
   * Deletes a user group that is not the default group, as `deleteUserGroup` does (A4): the
   * administrators get `userGroup` `resource_deleted`, every member (read before the delete) a
   * `user` change, and, when the group held any grant, a `rights` change.
   */
  deleteUserGroupAndEmit(groupId: string): void {
    const group = this.permissions.findUserGroup(groupId);
    if (!group || group.isDefault) {
      throw new RangeError(`User group ${groupId} is missing or the default group`);
    }
    const members = [...group.memberIds].sort();
    const hadGrants = this.permissions.userGroupHasGrants(groupId);
    this.mutateAndEmit(
      () => this.permissions.deleteUserGroup(groupId),
      { type: 'resource_deleted', resourceType: 'userGroup', resourceId: groupId },
      { audience: { admins: true } },
    );
    for (const id of members) {
      this.emitUserChanged(id);
    }
    if (hadGrants) {
      for (const id of members) {
        this.emitRightsChanged(id);
      }
    }
  }

  /**
   * Sends `signed_out` to the streams of the given sign-in sessions and closes them. Call it
   * when a session ends (logout, revocation, account deletion); the C1 routes are wired to it
   * in task C2.4.
   */
  endSessionStreams(sessionIds: readonly string[]): void {
    this.events.endSessionStreams(sessionIds);
  }

  /**
   * Fault: the server ends sessions and tells their streams (`signed_out`, then close). Without
   * an id it ends the browser's session and every session that holds a stream; later calls
   * answer `401 unauthenticated`.
   */
  signOutStreams(sessionId?: string): void {
    const ids =
      sessionId !== undefined
        ? [sessionId]
        : [
            ...new Set([
              ...this.events.openSessionIds(),
              ...(this.world.currentSessionId === null ? [] : [this.world.currentSessionId]),
            ]),
          ];
    this.events.endSessionStreams(ids);
    for (const id of ids) {
      if (id === this.world.currentSessionId) {
        this.endCurrentSession();
      } else {
        this.world.endSession(id);
      }
    }
  }

  /* ----------------------------------- speakers ---------------------------------- */

  /** Pending speakers as listPendingSpeakers shows them: an expired code reads as null. */
  listPendingSpeakers(): PendingSpeaker[] {
    return structuredClone(this.pendingSpeakers).map((pending) =>
      this.isPairingExpired(pending.id) ? { ...pending, pairingCodeExpiresAt: null } : pending,
    );
  }

  findPendingSpeaker(id: string): PendingSpeaker | undefined {
    return this.pendingSpeakers.find((pending) => pending.id === id);
  }

  /** True once a pending speaker was rejected (A3 keeps the row as `rejected`). */
  isRejected(id: string): boolean {
    return this.rejectedIds.has(id);
  }

  getPairingCode(speakerId: string): string | null {
    const pairing = this.pairings.get(speakerId);
    return pairing === undefined || this.isPairingExpired(speakerId) ? null : pairing.code;
  }

  /** The pairing record of a pending speaker, for the adoption route's check. */
  getPairing(speakerId: string): { readonly code: string; readonly expired: boolean } | undefined {
    const pairing = this.pairings.get(speakerId);
    return pairing === undefined
      ? undefined
      : { code: pairing.code, expired: this.isPairingExpired(speakerId) };
  }

  private isPairingExpired(speakerId: string): boolean {
    const pairing = this.pairings.get(speakerId);
    return (
      pairing !== undefined &&
      (pairing.expired || (pairing.expiresAtMs !== undefined && pairing.expiresAtMs <= this.world.now()))
    );
  }

  /** Removes a pending speaker (adoption or rejection); rejection keeps the ID for `speaker_not_pending`. */
  removePendingSpeaker(id: string, rejected: boolean): void {
    this.pendingSpeakers = this.pendingSpeakers.filter((pending) => pending.id !== id);
    this.pairings.delete(id);
    if (rejected) {
      this.rejectedIds.add(id);
    }
  }

  addPendingNode(node: MockPendingNodeSeed = {}): PendingSpeaker & { pairingCode: string | null } {
    const id = node.id ?? newId(this.world.now());
    // A rejected identity creates no pending speaker (A3, adopt-speaker E11, D-028).
    if (this.rejectedIds.has(id) || this.findSpeaker(id) !== undefined || this.findPendingSpeaker(id) !== undefined) {
      throw new RangeError(`Pending speaker ${id} is rejected, already adopted or already pending.`);
    }
    const hex = (n: number) => id.replace(/-/g, '').padEnd(64, '0').slice(0, n);
    const pairingCode = node.pairingCode === undefined ? randomPairingCode() : node.pairingCode;
    const nowMs = this.world.now();
    const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
    const pending: PendingSpeaker = {
      id,
      placeholderName: node.placeholderName ?? `New speaker ${hex(8)}`,
      nodeIdentity: node.nodeIdentity ?? `sha256:${hex(64)}`,
      address: node.address ?? '192.168.1.50',
      firstSeenAt: iso(nowMs),
      pairingCodeExpiresAt: pairingCode === null ? null : iso(nowMs + 10 * 60_000),
    };
    this.mutateAndEmit(
      () => {
        this.pendingSpeakers.push(pending);
        if (pairingCode !== null) {
          this.pairings.set(id, { code: pairingCode, expired: false, expiresAtMs: nowMs + 10 * 60_000 });
        }
      },
      { type: 'resource_changed', resourceType: 'pendingSpeaker', resourceId: id },
      { audience: { admins: true } },
    );
    return { ...structuredClone(pending), pairingCode };
  }

  /** The adopted speakers, live (the routes mutate them inside `mutateAndEmit`). */
  getSpeakers(): MockSpeaker[] {
    return this.speakers;
  }

  findSpeaker(id: string): MockSpeaker | undefined {
    return this.speakers.find((speaker) => speaker.id === id);
  }

  /** Adds an adopted speaker (adoption, C3.2). A new speaker starts without a heartbeat unless seeded. */
  addSpeaker(seed: MockSpeakerSeed): MockSpeaker {
    const speaker = speakerFromSeed(seed);
    this.speakers.push(speaker);
    return speaker;
  }

  /**
   * Deletes the speaker record, its grants and its speaker-group memberships (the server's
   * cascades); the route ends its session and emits the events.
   */
  deleteSpeakerRecord(id: string): void {
    this.speakers = this.speakers.filter((speaker) => speaker.id !== id);
    this.dropPositionOf(id);
    this.world.permissions.forgetSpeaker(id);
    this.world.dropPhones((phone) => phone.speakerId === id);
    this.stopResults.delete(id);
  }

  /** The session store (C5.1): the one source of session state, reservations and stop results. */
  get playback(): MockPlayback {
    return this.sessionStore;
  }

  /** The library store (C6.1): libraries, their file trees, publication and "in use" (the C6.2 seam). */
  get libraries(): MockLibraries {
    return this.libraryStore;
  }

  /** The playback sessions, live. */
  getPlaybackSessions(): PlaybackSession[] {
    return this.sessionStore.sessions;
  }

  /** Removes the session record without events (the routes emit their own). */
  endPlaybackSession(sessionId: string): void {
    this.sessionStore.remove(sessionId);
  }

  /** The session whose origin is the room (whatever its lifecycle), if any. */
  roomSession(roomId: string): PlaybackSession | undefined {
    return this.sessionStore.sessionOfOrigin({ kind: 'room', id: roomId });
  }

  /**
   * Control: a session starts in the room as if a phone were already connected. The online members
   * play, the offline ones are skipped (FR-PLAY-006); members reserved elsewhere are not checked.
   * Emits `playbackSession` and one `speaker` change per member. Returns the session ID.
   */
  startRoomPlayback(roomId: string, sourceKind: 'bluetooth' | 'file' = 'bluetooth'): string {
    if (this.world.permissions.findRoom(roomId) === undefined) {
      throw new RangeError(`No room ${roomId}`);
    }
    if (this.roomSession(roomId) !== undefined) {
      throw new RangeError(`Room ${roomId} is already playing`);
    }
    return this.startControlSession({ kind: 'room', id: roomId }, sourceKind);
  }

  /** The session whose origin is the speaker group (whatever its lifecycle), if any. */
  speakerGroupSession(speakerGroupId: string): PlaybackSession | undefined {
    return this.sessionStore.sessionOfOrigin({ kind: 'speakerGroup', id: speakerGroupId });
  }

  /** Control: a session starts on the speaker group, as `startRoomPlayback` does for a room. Returns the session ID. */
  startSpeakerGroupPlayback(speakerGroupId: string): string {
    if (this.world.permissions.findSpeakerGroup(speakerGroupId) === undefined) {
      throw new RangeError(`No speaker group ${speakerGroupId}`);
    }
    if (this.speakerGroupSession(speakerGroupId) !== undefined) {
      throw new RangeError(`Speaker group ${speakerGroupId} is already playing`);
    }
    return this.startControlSession({ kind: 'speakerGroup', id: speakerGroupId });
  }

  /** Control: the group's session ends; a no-op when the group is idle. */
  stopSpeakerGroupPlayback(speakerGroupId: string): void {
    const session = this.speakerGroupSession(speakerGroupId);
    if (session !== undefined) {
      this.sessionStore.end(session);
    }
  }

  /**
   * Deletes the group record with its memberships and grants; the speakers stay. The route ends
   * the session and emits the events.
   */
  deleteSpeakerGroupRecord(speakerGroupId: string): void {
    const groups = this.world.permissions.speakerGroups;
    const index = groups.findIndex((group) => group.id === speakerGroupId);
    if (index >= 0) {
      groups.splice(index, 1);
    }
    this.world.permissions.dropGrantsOn('speakerGroups', speakerGroupId);
  }

  private startControlSession(origin: PlaybackSession['origin'], sourceKind: 'bluetooth' | 'file' = 'bluetooth'): string {
    const speakers = this.sessionStore
      .requestedSpeakerIds(origin)
      .map((id) => this.findSpeaker(id))
      .filter((speaker): speaker is MockSpeaker => speaker !== undefined);
    const session = this.sessionStore.create(
      origin,
      speakers.filter((speaker) => speaker.online),
      speakers.filter((speaker) => !speaker.online).map((speaker) => speaker.id),
      { startedBy: null, lifecycle: 'active', connected: true, displayName: 'Mock phone', sourceKind },
    );
    this.sessionStore.emitStarted(session);
    return session.id;
  }

  /** Control: the room's session ends (no stop result is asked of the speakers). Emits `playbackSession` deleted. */
  stopRoomPlayback(roomId: string): void {
    const session = this.roomSession(roomId);
    if (session !== undefined) {
      this.sessionStore.end(session);
    }
  }

  /** Control: while set, the room's session cannot be stopped (deleteRoom `500`, E10; stopPlayback `refused`). `'*'` is every room. */
  setRoomStopFailure(roomId: string, fail: boolean): void {
    this.sessionStore.setOriginStopFailure({ kind: 'room', id: roomId }, fail);
  }

  /**
   * Deletes the room record with its grants and clears its speakers' assignment (the server's
   * foreign-key actions, in one step); the route ends the session and emits the events.
   */
  deleteRoomRecord(roomId: string): void {
    for (const speaker of this.speakers) {
      if (speaker.roomId === roomId) {
        speaker.roomId = null;
      }
    }
    this.roomPlans.delete(roomId); // the plan and its positions cascade with the room
    const rooms = this.world.permissions.rooms;
    const index = rooms.findIndex((room) => room.id === roomId);
    if (index >= 0) {
      rooms.splice(index, 1);
    }
    this.world.permissions.dropGrantsOn('rooms', roomId);
  }

  /* -------------------------------- room plans (C4.12) -------------------------------- */

  /** The plan of a room, live, or undefined when the room has none. */
  getRoomPlan(roomId: string): MockRoomPlan | undefined {
    return this.roomPlans.get(roomId);
  }

  hasRoomPlan(roomId: string): boolean {
    return this.roomPlans.has(roomId);
  }

  /**
   * Removes the speaker's position wherever it is (the data model trigger on a room change, the
   * cascade on removal) and returns the room it was on, or null when it had none.
   */
  dropPositionOf(speakerId: string): string | null {
    for (const [roomId, plan] of this.roomPlans) {
      if (plan.positions.delete(speakerId)) {
        return roomId;
      }
    }
    return null;
  }

  private emitRoomPlan(type: 'resource_changed' | 'resource_deleted', roomId: string): void {
    this.events.emit(
      { type, resourceType: 'roomPlan', resourceId: roomId },
      { audience: this.roomAudience(roomId) },
    );
  }

  /** `roomPlan` changed for each room that lost a position (A4: sent after the commit). */
  emitRoomPlansChanged(roomIds: readonly (string | null)[]): void {
    for (const roomId of new Set(roomIds)) {
      if (roomId !== null) {
        this.emitRoomPlan('resource_changed', roomId);
      }
    }
  }

  /** `putRoomPlan`: upsert the rectangle, drop positions beyond it (edges stay allowed), emit `roomPlan` changed. */
  putRoomPlanAndEmit(roomId: string, width: number, height: number): MockRoomPlan {
    const plan = this.roomPlans.get(roomId) ?? { width, height, positions: new Map() };
    plan.width = width;
    plan.height = height;
    for (const [speakerId, position] of plan.positions) {
      if (position.x > width || position.y > height) {
        plan.positions.delete(speakerId);
      }
    }
    this.roomPlans.set(roomId, plan);
    this.emitRoomPlan('resource_changed', roomId);
    return plan;
  }

  /** The `size` of `setRoomPlaces`: speakers stay in the house, a room without a plan gets one. Returns whether the plan changed. */
  resizeRoomPlan(roomId: string, size: { width: number; height: number }, before: MockPlace | null, after: MockPlace | null): boolean {
    const old = this.roomPlans.get(roomId);
    if (old?.width === size.width && old.height === size.height) {
      return false;
    }
    const positions = [...(old?.positions ?? [])].map(([id, at]) => [id, positionInNewSize(at, old!, size, before, after)] as const);
    this.roomPlans.set(roomId, { width: size.width, height: size.height, positions: new Map(positions) });
    return true;
  }

  /** `deleteRoomPlan`: silent when there is no plan; otherwise `roomPlan` deleted. Returns whether one existed. */
  deleteRoomPlanAndEmit(roomId: string): boolean {
    if (!this.roomPlans.delete(roomId)) {
      return false;
    }
    this.emitRoomPlan('resource_deleted', roomId);
    return true;
  }

  /** Stores or clears a position and emits `roomPlan` changed when something changed. Returns whether it did. */
  setPositionAndEmit(speakerId: string, roomId: string, position: MockPosition | null): boolean {
    const plan = this.roomPlans.get(roomId);
    if (plan === undefined) {
      return false;
    }
    if (position === null) {
      if (!plan.positions.delete(speakerId)) {
        return false;
      }
    } else {
      plan.positions.set(speakerId, { x: position.x, y: position.y });
    }
    this.emitRoomPlan('resource_changed', roomId);
    return true;
  }

  /* --------------------------------- permissions --------------------------------- */
  /*
   * Every rights decision of the mock goes through the one evaluator, `MockPermissions`
   * (permissions.ts; its header lists the store API). The members below are shortcuts for the
   * routes: `rooms`, `speakerGroups`, `userGroups` (live records), `permissions` (the stores and
   * the evaluator), `userRights(account)` (getUserRights), `rightsOnSpeaker` / `rightsOnRoom` /
   * `rightsOnSpeakerGroup` (CallerRights of a view, none for an unknown item), `canUseTarget`,
   * `speakerUseHolders` and the audiences `speakerAudience`, `roomAudience`,
   * `speakerGroupAudience` and `rightsAudience`.
   */

  /** The permission stores and the effective-rights evaluator. */
  get permissions(): MockPermissions {
    return this.world.permissions;
  }

  get rooms(): MockRoom[] {
    return this.world.permissions.rooms;
  }

  get speakerGroups(): MockSpeakerGroup[] {
    return this.world.permissions.speakerGroups;
  }

  get userGroups(): MockUserGroup[] {
    return this.world.permissions.userGroups;
  }

  /** Direct grants and effective rights with provenance (getUserRights). */
  userRights(account: MockAccount): MockUserRights {
    return this.world.permissions.userRights(account);
  }

  /** Effective Use and Manage of a user on one speaker: administrators on all, others from their grants. */
  rightsOnSpeaker(account: MockAccount, speakerId: string): CallerRights {
    return this.world.permissions.rightsOn(account, 'speakers', speakerId);
  }

  rightsOnRoom(account: MockAccount, roomId: string): CallerRights {
    return this.world.permissions.rightsOn(account, 'rooms', roomId);
  }

  rightsOnSpeakerGroup(account: MockAccount, speakerGroupId: string): CallerRights {
    return this.world.permissions.rightsOn(account, 'speakerGroups', speakerGroupId);
  }

  /** Use on the origin of a session (FR-PLAY-007, FR-SPKR-005). */
  canUseTarget(account: MockAccount, target: { kind: string; id: string }): boolean {
    const kind: ItemKind =
      target.kind === 'speaker' ? 'speakers' : target.kind === 'room' ? 'rooms' : 'speakerGroups';
    return this.world.permissions.rightsOn(account, kind, target.id).use;
  }

  /** The standard users whose grants give Use on the speaker (A4 `SpeakerUseHolders`). */
  speakerUseHolders(speakerId: string): string[] {
    return this.world.permissions.useHolders('speakers', speakerId);
  }

  /**
   * `SpeakerAudience` of A3: the users whose grants give Use on the speaker (read now, so a
   * snapshot) plus administrators at delivery.
   */
  speakerAudience(speakerId: string): EventAudience {
    return { userIds: this.speakerUseHolders(speakerId), admins: true };
  }

  /** `RoomAudience` of A4: holders of a room grant (own or through a user group) plus administrators. */
  roomAudience(roomId: string): EventAudience {
    return { userIds: this.world.permissions.useHolders('rooms', roomId), admins: true };
  }

  /** `SpeakerGroupAudience` of A4. */
  speakerGroupAudience(speakerGroupId: string): EventAudience {
    return {
      userIds: this.world.permissions.useHolders('speakerGroups', speakerGroupId),
      admins: true,
    };
  }

  /** `RightsAudience` of A4 (`SelfOrAdmin`): a `rights` event about one user. */
  rightsAudience(userId: string): EventAudience {
    return { userId, admins: true };
  }

  /** Merges audiences (A3 `AnyOf`), for changes that move Use: the before and after snapshots. */
  mergeAudiences(...audiences: readonly EventAudience[]): EventAudience {
    return {
      userIds: [...new Set(audiences.flatMap((audience) => audience.userIds ?? []))],
      admins: audiences.some((audience) => audience.admins === true),
    };
  }

  setSpeakerOnline(speakerId: string, online: boolean): void {
    const speaker = this.findSpeaker(speakerId);
    if (!speaker) {
      throw new RangeError(`No adopted speaker ${speakerId}`);
    }
    if (speaker.online === online) {
      return;
    }
    this.mutateAndEmit(
      () => {
        speaker.online = online;
        if (online) {
          speaker.lastHeartbeatAt = new Date(this.world.now()).toISOString().replace(/\.\d{3}Z$/, 'Z');
        }
      },
      { type: 'resource_changed', resourceType: 'speaker', resourceId: speakerId },
      { audience: this.speakerAudience(speakerId) },
    );
    // A member keeps its row as `offline` and plays again when it returns (FR-PLAY-011).
    this.sessionStore.speakerOnlineChanged(speakerId, online);
  }

  setSpeakerOutputs(
    speakerId: string,
    outputs: readonly { id: string; label: string }[],
    selectedOutputId?: string | null,
  ): void {
    const speaker = this.findSpeaker(speakerId);
    if (!speaker) {
      throw new RangeError(`No adopted speaker ${speakerId}`);
    }
    speaker.outputs = structuredClone([...outputs]);
    if (selectedOutputId !== undefined) {
      speaker.selectedOutputId = selectedOutputId;
    }
  }

  getStopResult(speakerId: string): MockStopResult {
    return this.stopResults.get(speakerId) ?? this.stopResults.get('*') ?? 'confirmed';
  }

  setStopFailure(speakerId: string, result: 'refused' | 'unconfirmed' | null): void {
    if (result === null) {
      this.stopResults.delete(speakerId);
    } else {
      this.stopResults.set(speakerId, result);
    }
  }

  /** The domain model behind the C1 operations (accounts, sessions, invitations, throttling). */
  getWorld(): MockWorld {
    return this.world;
  }

  /** The account the browser is (or was last) signed in as. */
  getCurrentAccount(): MockAccount | undefined {
    return this.world.accountById(this.currentUserId);
  }

  /**
   * Resolves the caller of a protected operation. Null when the browser's session no longer
   * exists (ended elsewhere) or its account was deleted; the caller then is unauthenticated.
   */
  resolveCaller(): { readonly account: MockAccount; readonly session: MockAuthSession } | null {
    const sessionId = this.world.currentSessionId;
    const session = sessionId === null ? undefined : this.world.sessionById(sessionId);
    const account = session ? this.world.accountById(session.userId) : undefined;
    if (!session || !account) {
      return null;
    }
    return { account, session };
  }

  /** Signs the browser in as a user with a new session (login). */
  startSession(userId: string, deviceLabel: string | null): MockAuthSession {
    // Signing in replaces the browser's own credentials, so its previous session is abandoned.
    const previous = this.world.currentSessionId;
    if (previous !== null) {
      this.world.endSession(previous, false);
    }
    const session = this.world.createSession(userId, deviceLabel);
    this.currentUserId = userId;
    this.world.currentSessionId = session.id;
    this.authState = 'authenticated';
    this.refreshBehavior = 'succeed';
    this.logoutBehavior = 'succeed';
    return session;
  }

  /** Ends the browser's own session (logout, ending the current session, deleting the account). */
  endCurrentSession(): void {
    const sessionId = this.world.currentSessionId;
    if (sessionId !== null) {
      this.world.endSession(sessionId);
    }
    this.world.currentSessionId = null;
    this.authState = 'unauthenticated';
  }

  /** Signs the browser out when its session or account was removed by another operation. */
  reconcileAuth(): void {
    if (this.authState !== 'unauthenticated' && this.resolveCaller() === null) {
      this.endCurrentSession();
    }
  }

  /** Guarantees the browser holds a live session of the current user while it is signed in. */
  private ensureCurrentSession(): void {
    if (this.authState === 'unauthenticated') {
      return;
    }
    const sessionId = this.world.currentSessionId;
    const existing = sessionId === null ? undefined : this.world.sessionById(sessionId);
    if (existing && existing.userId === this.currentUserId) {
      return;
    }
    if (this.world.accountById(this.currentUserId) === undefined) {
      return;
    }
    const session = this.world.createSession(this.currentUserId, 'Laptop \u2014 Firefox on Linux');
    this.world.currentSessionId = session.id;
  }

  mintSignupLink(origin: string = defaultOrigin()): string {
    const caller = this.getCurrentAccount();
    const issuer =
      caller?.isAdmin === true
        ? caller.id
        : (this.world.accounts.find((account) => account.isAdmin)?.id ?? null);
    const invitation = this.world.createInvitation(issuer);
    return `${origin}/signup#token=${invitation.token}`;
  }

  mintRecoveryLink(username: string, origin: string = defaultOrigin()): string | null {
    const account = this.world.accountByUsername(username);
    if (!account || account.isAdmin) {
      return null;
    }
    const link = this.world.issueRecoveryLink(account.id);
    return `${origin}/recover/link#token=${link.token}`;
  }

  getResetCode(username: string): string | null {
    return this.world.accountByUsername(username)?.resetCode ?? null;
  }

  advanceTime(ms: number): void {
    this.world.advanceTime(ms);
  }

  /** Returns the currently active scenario name. */
  getScenario(): MockScenarioName {
    return this.scenario;
  }

  /** Returns an immutable snapshot of the current store state. */
  getState(): MockStoreState {
    const faultsRecord: Record<string, MockFaultSpec> = {};
    for (const [path, fault] of this.faults.entries()) {
      faultsRecord[path] = structuredClone(fault);
    }
    return {
      scenario: this.scenario,
      ready: this.ready,
      authState: this.authState,
      currentUser: this.currentUserView(),
      refreshBehavior: this.refreshBehavior,
      logoutBehavior: this.logoutBehavior,
      playbackSessions: structuredClone(this.sessionStore.sessions),
      pendingSpeakers: structuredClone(this.pendingSpeakers),
      pairingCodes: Object.fromEntries([...this.pairings].map(([id, pairing]) => [id, pairing.code])),
      speakers: structuredClone(this.speakers),
      serverControlFingerprint: this.serverControlFingerprint,
      faults: faultsRecord,
      delayMs: this.delayMs,
      users: this.world.accounts.map((account) => this.world.toUser(account, true)),
      authSessions: this.world.sessions.map((session) => ({
        ...this.world.toAuthSession(session),
        userId: session.userId,
      })),
      invitations: this.world.listInvitations().map((entry) => this.world.toInvitation(entry)),
      currentSessionId: this.world.currentSessionId,
    };
  }

  private currentUserView(): Me {
    const account = this.getCurrentAccount();
    if (!account) {
      // The account was deleted; keep showing the last known profile in snapshots.
      return structuredClone(this.lastKnownUser);
    }
    this.lastKnownUser = this.world.toMe(account);
    return structuredClone(this.lastKnownUser);
  }

  setReady(ready: boolean): void {
    this.ready = ready;
  }

  setAuthState(authState: MockAuthState): void {
    this.authState = authState;
    this.ensureCurrentSession();
  }

  /** Makes the given profile the browser's user (inserting or updating the account). */
  setUser(user: Me): void {
    this.world.upsertAccount(user);
    this.currentUserId = user.id;
    this.ensureCurrentSession();
  }

  setRefreshBehavior(behavior: MockRefreshBehavior): void {
    this.refreshBehavior = behavior;
  }

  setLogoutBehavior(behavior: MockLogoutBehavior): void {
    this.logoutBehavior = behavior;
  }

  /** Sets or clears a fault injection rule for an operation path (or '*' for protected routes). */
  setFault(path: string, fault: MockFaultSpec | null): void {
    const normalized = normalizeFaultPath(path);
    if (fault === null) {
      this.faults.delete(normalized);
      return;
    }
    this.faults.set(normalized, structuredClone(fault));
  }

  setDelayMs(ms: number): void {
    if (!Number.isFinite(ms) || ms < 0) {
      throw new RangeError(`Mock delay must be a non-negative finite number, received ${ms}`);
    }
    this.delayMs = ms;
  }

  /** Reads and consumes (when once: true) the fault configured for path or global '*'. */
  consumeFault(path: string): MockFaultSpec | null {
    const normalized = normalizeFaultPath(path);
    const direct = this.faults.get(normalized);
    if (direct !== undefined) {
      if (direct.once) {
        this.faults.delete(normalized);
      }
      return structuredClone(direct);
    }

    if (normalized !== '/health/ready') {
      const wildcard = this.faults.get('*');
      if (wildcard !== undefined) {
        if (wildcard.once) {
          this.faults.delete('*');
        }
        return structuredClone(wildcard);
      }
    }

    return null;
  }
}

const CROCKFORD = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';

/** A pairing code in the server's shape: 8 Crockford Base32 characters in two groups (`7KQ2-M9XD`). */
function randomPairingCode(): string {
  const chars = Array.from({ length: 8 }, () => CROCKFORD[Math.floor(Math.random() * 32)]);
  return `${chars.slice(0, 4).join('')}-${chars.slice(4).join('')}`;
}

/** The server's `normalizePairingCode`: upper case, no hyphens or spaces, O as 0, I and L as 1. */
export function normalizePairingCode(typed: string): string | null {
  const code = typed
    .toUpperCase()
    .replace(/[-\s]/g, '')
    .replace(/O/g, '0')
    .replace(/[IL]/g, '1');
  return /^[0-9A-HJKMNP-TV-Z]{8}$/.test(code) ? `${code.slice(0, 4)}-${code.slice(4)}` : null;
}

/** Creates a new stateful MockStore seeded with the given scenario (defaults to 'user'). */
export function createMockStore(initialScenario: MockScenarioName = 'user'): MockStore {
  return new MockStore(initialScenario);
}

/** Builds the typed test-only handle attached to window.__MOTIF_MOCK__. */
export function createMockControlHandle(store: MockStore): MotifMockControlHandle {
  return {
    setScenario(scenario: MockScenarioName): void {
      store.reset(scenario);
    },
    getScenario(): MockScenarioName {
      return store.getScenario();
    },
    getState(): MockStoreState {
      return store.getState();
    },
    setReady(ready: boolean): void {
      store.setReady(ready);
    },
    setAuthState(authState: MockAuthState): void {
      store.setAuthState(authState);
    },
    setLogoutBehavior(behavior: MockLogoutBehavior): void {
      store.setLogoutBehavior(behavior);
    },
    setFault(path: string, fault: MockFaultSpec | null): void {
      store.setFault(path, fault);
    },
    setDelayMs(ms: number): void {
      store.setDelayMs(ms);
    },
    reset(scenario?: MockScenarioName): void {
      store.reset(scenario);
    },
    mintSignupLink(): string {
      return store.mintSignupLink();
    },
    mintRecoveryLink(username: string): string | null {
      return store.mintRecoveryLink(username);
    },
    getResetCode(username: string): string | null {
      return store.getResetCode(username);
    },
    setSpeakerOnline(speakerId, online) {
      store.setSpeakerOnline(speakerId, online);
    },
    setSpeakerOutputs(speakerId, outputs, selectedOutputId) {
      store.setSpeakerOutputs(speakerId, outputs, selectedOutputId);
    },
    endPlaybackSession(sessionId) {
      const session = store.playback.find(sessionId);
      if (session === undefined) {
        throw new RangeError(`No playback session ${sessionId}`);
      }
      store.playback.end(session);
    },
    setSessionState(sessionId, change) {
      store.playback.setSessionState(sessionId, change);
    },
    setStartFault(kind, options) {
      store.playback.setStartFault(kind, options);
    },
    setStopFailure(speakerId, result) {
      store.setStopFailure(speakerId, result);
    },
    bumpIncarnation(sessionId) {
      store.playback.bumpIncarnation(sessionId);
    },
    requestBluetoothPairing(sessionId, comparisonCode) {
      return store.playback.requestPairing(sessionId, comparisonCode);
    },
    setBluetoothTrack(sessionId, song) {
      return store.playback.phones.setTrack(sessionId, song);
    },
    setBluetoothCover(sessionId, cover) {
      return store.playback.phones.setCover(sessionId, cover);
    },
    setBluetoothPlayback(sessionId, state) {
      store.playback.phones.setPlayback(sessionId, state);
    },
    setBluetoothPhone(sessionId, options) {
      store.playback.phones.configure(sessionId, options);
    },
    deleteLibraryExternally(libraryId) {
      store.libraries.deleteExternally(libraryId);
    },
    setLibraryPublishedExternally(libraryId, published) {
      store.libraries.setPublishedExternally(libraryId, published);
    },
    setLibraryEnabledExternally(libraryId, enabled) {
      store.libraries.setEnabledExternally(libraryId, enabled);
    },
    setLibraryUploadBehavior(behavior) {
      store.libraries.files.configure(behavior);
    },
    setLibraryInUse(libraryId, inUse) {
      store.libraries.setInUse(libraryId, inUse);
    },
    cutLibraryCovers(keep) {
      store.libraries.cutFirstCovers(keep);
    },
    addLibraryEntries(libraryId, folderId, entries) {
      return store.libraries.addEntries(libraryId, folderId, entries);
    },
    removeLibraryEntry(libraryId, itemId) {
      store.libraries.removeEntry(libraryId, itemId);
    },
    advanceQueue(sessionId) {
      store.playback.files.advanceElsewhere(sessionId);
    },
    failQueueItem(sessionId, position, code) {
      store.playback.files.failItem(sessionId, position, code);
    },
    editQueueElsewhere(sessionId, edit) {
      store.playback.files.editElsewhere(sessionId, edit);
    },
    endCurrentFile(sessionId) {
      return store.playback.files.endCurrentFile(sessionId);
    },
    setMediaDuration(sessionId, position, durationMs) {
      store.playback.files.setMediaDuration(sessionId, position, durationMs);
    },
    setMediaClock(now) {
      store.playback.files.setMediaClock(now);
    },
    setPausePosition(sessionId, mediaPositionMs) {
      store.playback.files.setPausePosition(sessionId, mediaPositionMs);
    },
    setShuffleSeed(seed) {
      store.playback.files.setShuffleSeed(seed);
    },
    startRoomPlayback(roomId, sourceKind) {
      return store.startRoomPlayback(roomId, sourceKind);
    },
    stopRoomPlayback(roomId) {
      store.stopRoomPlayback(roomId);
    },
    setRoomStopFailure(roomId, fail) {
      store.setRoomStopFailure(roomId, fail);
    },
    startSpeakerGroupPlayback(speakerGroupId) {
      return store.startSpeakerGroupPlayback(speakerGroupId);
    },
    stopSpeakerGroupPlayback(speakerGroupId) {
      store.stopSpeakerGroupPlayback(speakerGroupId);
    },
    addPendingNode(node) {
      return store.addPendingNode(node);
    },
    getPairingCode(speakerId) {
      return store.getPairingCode(speakerId);
    },
    replaceDirectGrants(userId, kind, grants) {
      store.mutateAndEmit(
        () => store.permissions.replaceDirectGrants(userId, kind, grants),
        { type: 'resource_changed', resourceType: 'rights', resourceId: userId },
        { audience: store.rightsAudience(userId) },
      );
    },
    deleteUserGroup(userGroupId) {
      store.deleteUserGroupAndEmit(userGroupId);
    },
    deleteAccount(userId) {
      store.deleteAccountAndEmit(userId);
      store.reconcileAuth();
    },
    putRoomPlanExternally(roomId, size) {
      if (store.permissions.findRoom(roomId) === undefined) {
        throw new RangeError(`No room ${roomId}`);
      }
      store.putRoomPlanAndEmit(roomId, size.width, size.height);
    },
    setSpeakerPositionExternally(speakerId, position) {
      const roomId = store.findSpeaker(speakerId)?.roomId ?? null;
      if (roomId === null || !store.hasRoomPlan(roomId)) {
        throw new RangeError(`Speaker ${speakerId} is not in a room with a plan`);
      }
      store.setPositionAndEmit(speakerId, roomId, position);
    },
    mutateAndEmit(mutation, events, options) {
      return store.mutateAndEmit(mutation, events, options);
    },
    emitEvent(event, options) {
      store.getEventHub().emit(event, options);
    },
    dropStreams() {
      store.getEventHub().dropStreams();
    },
    signOutStreams(sessionId) {
      store.signOutStreams(sessionId);
    },
    failNextStreamOpen(fault) {
      store.getEventHub().failNextOpen(fault);
    },
    getStreamObservation() {
      return store.getEventHub().observe();
    },
    getRequestLog() {
      return store.getEventHub().getRequestLog();
    },
    clearRequestLog() {
      store.getEventHub().clearRequestLog();
    },
  };
}
