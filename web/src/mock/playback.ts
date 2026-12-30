import type {
  ErrorCode,
  ErrorDetails,
  MemberStopResult,
  PlaybackSession,
  PlaybackSummary,
  Schemas,
  SessionMember,
  SourceStatus,
  StopResult,
} from '../api';
import type { EventAudience } from './events';
import { MockFileSessions, type MockQueueSeed } from './fileSessions';
import { newId, toIso } from './ids';
import { MockPhones, phoneStatus } from './phone';
import { MockTargets } from './targets';
import type { MockSpeaker } from './speakers';
import type { MockStore } from './store';
import type { MockAccount } from './world';

export type PlaybackTarget = Schemas['Target'];
export type SessionLifecycle = PlaybackSession['lifecycle'];

/** How the preparation of a start fails (NFR-PLAY-001): `502 node_refused` or `504 node_timeout`. */
export type MockStartFaultKind = 'node_refused' | 'node_timeout';

export interface MockStartFaultOptions {
  /** The speaker that fails; the first admitted one when omitted or not admitted. */
  readonly speakerId?: string;
  /** Fails only the next start (a Retry then succeeds). */
  readonly once?: boolean;
}

/** A refused start or stop, as the route answers it. */
export interface PlaybackRefusal {
  readonly code: ErrorCode;
  readonly message: string;
  readonly details?: ErrorDetails;
}

export type Admission =
  | { readonly refusal: PlaybackRefusal }
  | { readonly admitted: readonly MockSpeaker[]; readonly skippedSpeakerIds: readonly string[] };

export interface MockStopOutcome {
  readonly result: StopResult;
  /** True when the backend session ended; false when a member refused (Stop failed, the session stays `stopping`). */
  readonly ended: boolean;
}

/** The initial source wait of a Bluetooth session (D-044). */
export const SOURCE_WAIT_MS = 2 * 60_000;

export const sameTarget = (a: PlaybackTarget, b: PlaybackTarget): boolean => a.kind === b.kind && a.id === b.id;

/** Server parity (`playbackView`): `starting` when the session is, or when every member is still `starting`. */
const isStarting = (session: PlaybackSession): boolean =>
  session.lifecycle === 'starting' ||
  (session.members.length > 0 && session.members.every((member) => member.status === 'starting'));

/** Schema `PlaybackSession.endReason` (D-207). */
export type EndReason = NonNullable<PlaybackSession['endReason']>;

/** Records why the session ends; the first reason stays, as on a stop retry (D-224). An ending session names no song (D-237, D-279). */
function markEnding(session: PlaybackSession, reason: EndReason): void {
  (session as Writable<PlaybackSession>).endReason ??= reason;
  delete session.bluetoothTrack;
  delete session.spotifyTrack;
}

/** The mock writes the server's read-only members (`originName`, `endReason`). */
type Writable<T> = { -readonly [K in keyof T]: T[K] };

/**
 * The reason of a session that ends on its own (lifecycle `ending`), by its source status when the
 * deadline passed (work file FEAT-002): the initial wait, the reconnect grace, or a source error,
 * which also covers the loss of the capturing node or of every member.
 */
export function endReasonOfDeadline(sourceStatus: SourceStatus): EndReason {
  switch (sourceStatus) {
    case 'waiting':
      return 'wait_expired';
    case 'reconnect_wait':
      return 'source_lost';
    default:
      return 'source_error';
  }
}

function speakerNamesText(speakers: readonly { name: string }[]): string {
  const names = speakers.map((speaker) => speaker.name);
  return names.length <= 1 ? (names[0] ?? 'A speaker') : `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`;
}

/**
 * The playback sessions of the mock and their rules (C5.1): the one source of "starting, playing,
 * busy" for speakers, rooms and speaker groups, of the room and speaker-group refusals during
 * playback (FR-GRP-004, FR-ROOM-008) and of the stops that removals do first (FR-PLAY-003).
 *
 * Reservations follow the data model: a member row reserves its speaker (offline members keep
 * theirs, FR-PLAY-011); skipped speakers get none (FR-PLAY-006). Every change raises the session's
 * incarnation (D-067). Events: `playbackSession` to the users with Use on the origin plus
 * administrators, `speaker` to `SpeakerAudience` for each speaker whose `playback` changed.
 */
export class MockPlayback {
  readonly sessions: PlaybackSession[];
  /** The queues of the file sessions and their controls (C6.2). */
  readonly files: MockFileSessions;
  /** The phones of the Bluetooth sessions: song, cover and controls (FEAT-164). */
  readonly phones: MockPhones;
  /** Places added to and taken out of running sessions (FR-PLAY-013). */
  readonly targets: MockTargets;
  private startFault: (MockStartFaultOptions & { readonly kind: MockStartFaultKind }) | null = null;
  /** Origins whose stop fails (`room:<id>`, `speakerGroup:<id>`, `<kind>:*`): every online member refuses. */
  private readonly originStopFailures = new Set<string>();

  constructor(
    private readonly store: MockStore,
    seed: readonly PlaybackSession[],
    queueSeeds: readonly MockQueueSeed[] = [],
    private readonly connectsRememberedPhones = false,
  ) {
    this.sessions = structuredClone([...seed]);
    // Needs the library store (the store builds it first) to resolve seeded queue items.
    this.files = new MockFileSessions(store, this, queueSeeds);
    this.phones = new MockPhones(store, this, this.sessions);
    this.targets = new MockTargets(store, this);
  }

  /* ------------------------------- reads ------------------------------- */

  find(sessionId: string): PlaybackSession | undefined {
    return this.sessions.find((session) => session.id === sessionId);
  }

  /** The session whose origin is the target (one per origin, data model). */
  sessionOfOrigin(target: PlaybackTarget): PlaybackSession | undefined {
    return this.sessions.find((session) => sameTarget(session.origin, target));
  }

  /** The session that reserves the speaker: as a member, or as the origin of a speaker session. */
  sessionOfSpeaker(speakerId: string): PlaybackSession | undefined {
    return this.sessions.find(
      (session) =>
        session.members.some((member) => member.speaker.id === speakerId) ||
        sameTarget(session.origin, { kind: 'speaker', id: speakerId }),
    );
  }

  /** listPlaybackSessions: only the sessions whose origin the caller can use (FR-PLAY-007). */
  visibleTo(account: MockAccount): PlaybackSession[] {
    return this.sessions.filter((session) => this.store.canUseTarget(account, session.origin));
  }

  /** The target exists (adopted speaker, room or speaker group). */
  exists(target: PlaybackTarget): boolean {
    switch (target.kind) {
      case 'speaker':
        return this.store.findSpeaker(target.id) !== undefined;
      case 'room':
        return this.store.permissions.findRoom(target.id) !== undefined;
      case 'speakerGroup':
        return this.store.permissions.findSpeakerGroup(target.id) !== undefined;
    }
  }

  /** The target's current name (`PlaybackSession.originName`, D-206); undefined when it is gone. */
  targetName(target: PlaybackTarget): string | undefined {
    switch (target.kind) {
      case 'speaker':
        return this.store.findSpeaker(target.id)?.name;
      case 'room':
        return this.store.permissions.findRoom(target.id)?.name;
      case 'speakerGroup':
        return this.store.permissions.findSpeakerGroup(target.id)?.name;
    }
  }

  /** The speakers a start on the target requests (all members, offline ones included). */
  requestedSpeakerIds(target: PlaybackTarget): string[] {
    switch (target.kind) {
      case 'speaker':
        return [target.id];
      case 'room':
        return this.store.permissions.roomMemberIds(target.id);
      case 'speakerGroup':
        return [...(this.store.permissions.findSpeakerGroup(target.id)?.memberIds ?? [])];
    }
  }

  /** The users with Use on the origin plus administrators (`playbackSession` events). */
  originAudience(origin: PlaybackTarget): EventAudience {
    switch (origin.kind) {
      case 'speaker':
        return this.store.speakerAudience(origin.id);
      case 'room':
        return this.store.roomAudience(origin.id);
      case 'speakerGroup':
        return this.store.speakerGroupAudience(origin.id);
    }
  }

  /**
   * `Speaker.playback`: `busy` without session data when the origin is hidden; the speaker's own
   * levels show even then (Use on the speaker permits them). `starting` carries no volumes.
   */
  speakerSummary(account: MockAccount, speakerId: string): PlaybackSummary {
    const session = this.sessionOfSpeaker(speakerId);
    if (session === undefined) {
      return { state: 'idle' };
    }
    const member = session.members.find((m) => m.speaker.id === speakerId);
    const sessionVolume =
      member === undefined
        ? {}
        : { sessionVolume: { individualVolume: member.individualVolume, outputVolume: member.outputVolume } };
    if (!this.store.canUseTarget(account, session.origin)) {
      return { state: 'busy', ...sessionVolume };
    }
    if (session.lifecycle === 'starting') {
      return { state: 'starting', sessionId: session.id, origin: session.origin };
    }
    return { state: 'playing', sessionId: session.id, origin: session.origin, ...sessionVolume };
  }

  /**
   * `Room.playback` and `SpeakerGroup.playback`: the item's own session (`starting` or `playing`;
   * the caller has Use on the item, so on the origin); else the earliest session holding one of its
   * speakers (`playing` with that session, `busy` when its origin is hidden); else `idle`. The
   * server reads it the same way (A5.7), so the Play of a group with a busy member is disabled.
   */
  itemSummary(account: MockAccount, target: PlaybackTarget): PlaybackSummary {
    const own = this.sessionOfOrigin(target);
    if (own !== undefined) {
      return {
        state: isStarting(own) ? 'starting' : 'playing',
        sessionId: own.id,
        origin: own.origin,
      };
    }
    // Else the earliest session that holds one of its speakers (A5.7 `playbackView`): `playing` with
    // that session when the caller can use its origin, `busy` without it when not.
    const holding = this.sessions.find((session) =>
      this.requestedSpeakerIds(target).some(
        (id) =>
          session.members.some((member) => member.speaker.id === id) ||
          sameTarget(session.origin, { kind: 'speaker', id }),
      ),
    );
    if (holding === undefined) {
      return { state: 'idle' };
    }
    if (!this.store.canUseTarget(account, holding.origin)) {
      return { state: 'busy' };
    }
    return {
      state: isStarting(holding) ? 'starting' : 'playing',
      sessionId: holding.id,
      origin: holding.origin,
    };
  }

  /* ------------------------------- start ------------------------------- */

  /**
   * The state rules of startPlayback after lookup and rights, in the contract's order:
   * `group_empty`, `speaker_busy` (any requested speaker, offline ones too, FR-PLAY-005; the
   * session ID only with Use on its origin), `speaker_offline` (individual speaker),
   * `no_online_member` (a room without members too, start-playback Q11).
   */
  admit(account: MockAccount, target: PlaybackTarget): Admission {
    const ids = this.requestedSpeakerIds(target);
    if (target.kind === 'speakerGroup' && ids.length === 0) {
      return { refusal: { code: 'group_empty', message: 'This speaker group has no speakers.' } };
    }
    const speakers = ids
      .map((id) => this.store.findSpeaker(id))
      .filter((speaker): speaker is MockSpeaker => speaker !== undefined);
    const busy = speakers.filter((speaker) => this.sessionOfSpeaker(speaker.id) !== undefined);
    if (busy.length > 0) {
      const visible = busy
        .map((speaker) => this.sessionOfSpeaker(speaker.id)!)
        .find((session) => this.store.canUseTarget(account, session.origin));
      return {
        refusal: {
          code: 'speaker_busy',
          message: `${speakerNamesText(busy)} ${busy.length === 1 ? 'is' : 'are'} already playing in another session.`,
          details: {
            speakerIds: busy.map((speaker) => speaker.id),
            ...(visible === undefined ? {} : { sessionId: visible.id }),
          },
        },
      };
    }
    if (target.kind === 'speaker') {
      const speaker = speakers[0];
      if (speaker !== undefined && !speaker.online) {
        return {
          refusal: {
            code: 'speaker_offline',
            message: `${speaker.name} is offline.`,
            details: { speakerIds: [speaker.id] },
          },
        };
      }
    }
    const admitted = speakers.filter((speaker) => speaker.online);
    if (admitted.length === 0) {
      return { refusal: { code: 'no_online_member', message: 'No speaker of the target is online.' } };
    }
    return {
      admitted,
      skippedSpeakerIds: speakers.filter((speaker) => !speaker.online).map((speaker) => speaker.id),
    };
  }

  /** Control: the next start (or every start) fails while preparing; null clears. */
  setStartFault(kind: MockStartFaultKind | null, options: MockStartFaultOptions = {}): void {
    this.startFault = kind === null ? null : { kind, ...options };
  }

  /**
   * The preparation of the admitted speakers: the start fault refuses (IR-PLAY-002). Null when all
   * are prepared.
   */
  takePrepareFailure(admitted: readonly MockSpeaker[]): PlaybackRefusal | null {
    const fault = this.startFault;
    if (fault !== null) {
      const failing =
        admitted.find((speaker) => speaker.id === fault.speakerId) ??
        (fault.speakerId === undefined ? admitted[0] : undefined);
      if (failing !== undefined) {
        if (fault.once === true) {
          this.startFault = null;
        }
        return this.prepareRefusal(fault.kind, failing);
      }
    }
    return null;
  }

  private prepareRefusal(kind: MockStartFaultKind, speaker: MockSpeaker): PlaybackRefusal {
    return {
      code: kind,
      message:
        kind === 'node_timeout'
          ? `${speaker.name} did not answer in time, so nothing was started.`
          : `${speaker.name} refused to prepare, so nothing was started.`,
      details: { speakerIds: [speaker.id] },
    };
  }

  /**
   * Creates and stores a session (no events). A Bluetooth start answers waiting for the phone
   * (NFR-PLAY-002): `sourceStatus` `waiting` until `sourceDeadlineAt`; the members of an active session play
   * (they hold authority, A5.9), those of a `starting` one (the start request) are `starting`. With `connected` the phone is connected (the C4 controls).
   */
  create(
    target: PlaybackTarget,
    admitted: readonly MockSpeaker[],
    skippedSpeakerIds: readonly string[],
    options: {
      readonly startedBy: MockAccount | null;
      readonly lifecycle: 'starting' | 'active';
      readonly connected?: boolean;
      readonly displayName?: string;
      /** A file session (C6.2): no source wait; `files.attach` gives it its queue. */
      readonly sourceKind?: 'bluetooth' | 'file';
    },
  ): PlaybackSession {
    const now = this.store.getWorld().now();
    const masterVolume = target.kind === 'speaker' ? null : 100;
    const file = options.sourceKind === 'file';
    const connected = options.connected === true || file;
    // The member that knows the starter's last used phone, else the first (ADR 0143 point 8).
    const known = options.startedBy === null ? [] : this.store.getWorld().phonesOf(options.startedBy.id);
    const capture =
      known.map((phone) => admitted.find((speaker) => speaker.id === phone.speakerId)).find((speaker) => speaker !== undefined) ??
      admitted[0];
    const originName = (this.targetName(target) ?? '').slice(0, 200);
    const session: PlaybackSession = {
      id: newId(now),
      canControl: true,
      incarnation: 1,
      origin: { kind: target.kind, id: target.id },
      originName,
      // Without a given name the source takes the target's name, as on the server (BUG-041).
      source: file
        ? { kind: 'file', displayName: (options.displayName ?? originName).slice(0, 200) }
        : { kind: 'bluetooth', displayName: options.displayName ?? originName },
      lifecycle: options.lifecycle,
      sourceStatus: connected ? 'connected' : 'waiting',
      sourceDeadlineAt: connected ? null : toIso(now + SOURCE_WAIT_MS),
      masterVolume,
      members: admitted.map((speaker) => ({
        speaker: { id: speaker.id, name: speaker.name, online: speaker.online },
        canSetVolume: true,
        status: options.lifecycle === 'active' ? 'playing' : 'starting',
        individualVolume: speaker.savedVolume,
        outputVolume: Math.round((speaker.savedVolume * (masterVolume ?? 100)) / 100),
      })),
      skippedSpeakerIds: [...skippedSpeakerIds],
      ...(file || capture === undefined ? {} : { sourceSpeakerId: capture.id }),
      startedBy:
        options.startedBy === null
          ? null
          : { id: options.startedBy.id, username: options.startedBy.username },
      startedAt: toIso(now),
    };
    this.sessions.push(session);
    return session;
  }

  /** The prepared session becomes active (the start's answer). */
  activate(session: PlaybackSession): void {
    session.lifecycle = 'active';
    // The prepared nodes hold authority at once (A5.9): the members play while the source waits.
    for (const member of session.members) {
      if (member.status === 'starting') {
        member.status = 'playing';
      }
    }
    session.incarnation += 1;
  }

  /** How long a remembered phone takes to connect by itself. */
  static readonly REMEMBERED_CONNECT_MS = 1500;

  /** In a scenario that plays phones: the starter's phone on the capture speaker connects by itself (FR-AUDIO-024). */
  private connectRememberedPhone(session: PlaybackSession): void {
    const userId = session.startedBy?.id;
    const speakerId = session.sourceSpeakerId;
    const waits = session.lifecycle === 'active' && session.sourceStatus === 'waiting';
    if (!this.connectsRememberedPhones || !waits || !userId || !speakerId) {
      return;
    }
    const remembered = () => this.store.getWorld().phonesOf(userId).find((phone) => phone.speakerId === speakerId);
    if (!remembered()) {
      return;
    }
    setTimeout(() => {
      // Not after a reset of the mock, the end of the session, another phone or a removal of this one.
      const phone = remembered();
      if (this.store.playback !== this || !phone || this.find(session.id)?.sourceStatus !== 'waiting') {
        return;
      }
      this.store.getWorld().rememberPhone(userId, speakerId, phone.name);
      this.setSessionState(session.id, { sourceStatus: 'connected' });
    }, MockPlayback.REMEMBERED_CONNECT_MS);
  }

  /** Removes the session record (no events); the routes and controls emit. */
  remove(sessionId: string): void {
    const index = this.sessions.findIndex((session) => session.id === sessionId);
    if (index >= 0) {
      this.sessions.splice(index, 1);
    }
    this.files.drop(sessionId);
    this.phones.drop(sessionId);
    this.targets.drop(sessionId);
  }

  /* ------------------------------- stop ------------------------------- */

  /** Control: while set, a stop of the origin's session fails: every online member refuses. '*' as ID is every origin of the kind. */
  setOriginStopFailure(origin: PlaybackTarget, fail: boolean): void {
    const key = `${origin.kind}:${origin.id}`;
    if (fail) {
      this.originStopFailures.add(key);
    } else {
      this.originStopFailures.delete(key);
    }
  }

  originStopFails(origin: PlaybackTarget): boolean {
    return (
      this.originStopFailures.has(`${origin.kind}:${origin.id}`) || this.originStopFailures.has(`${origin.kind}:*`)
    );
  }

  /**
   * The cleanup answer of each member: an offline member cannot confirm (`unconfirmed`, D-048);
   * an online one refuses when its origin's stop fails, else reports the result `setStopFailure` set (`confirmed` by default).
   */
  stopResultOf(session: PlaybackSession): StopResult {
    const failing = this.originStopFails(session.origin);
    return {
      sessionId: session.id,
      members: session.members.map((member): MemberStopResult => {
        const speaker = this.store.findSpeaker(member.speaker.id);
        if (speaker === undefined || !speaker.online || member.status === 'offline') {
          return { speakerId: member.speaker.id, result: 'unconfirmed' };
        }
        return { speakerId: member.speaker.id, result: failing ? 'refused' : this.store.getStopResult(speaker.id) };
      }),
    };
  }

  /** A removal cannot stop the session first (a member refuses): the removal fails and changes nothing. */
  removalStopFails(session: PlaybackSession): boolean {
    return (
      this.originStopFails(session.origin) ||
      this.stopResultOf(session).members.some((member) => member.result === 'refused')
    );
  }

  /**
   * stopPlayback: records terminal stopping intent and asks every member to clean up. All confirmed
   * or unconfirmed: the session ends (`playbackSession` deleted, `speaker` changed per member). A
   * member refuses: Stop failed, the session and its reservations stay in `stopping`
   * (`playbackSession` changed when it was not already stopping). Stopping again asks again.
   */
  stop(session: PlaybackSession, reason: EndReason = 'stopped'): MockStopOutcome {
    const result = this.stopResultOf(session);
    if (result.members.some((member) => member.result === 'refused')) {
      if (session.lifecycle !== 'stopping') {
        session.lifecycle = 'stopping';
        markEnding(session, reason);
        for (const member of session.members) {
          if (member.status !== 'offline') {
            member.status = 'stopping';
          }
        }
        session.incarnation += 1;
        this.emitChanged(session);
      }
      return { result, ended: false };
    }
    this.endStopped(session, reason);
    return { result, ended: true };
  }

  /**
   * A stop that ends the session: the server records `stopping` (a changed event) before it
   * deletes the session (A5.5 `endSession`), so a view open elsewhere first reads "stopped" and
   * then the deletion.
   */
  endStopped(session: PlaybackSession, reason: EndReason = 'stopped'): void {
    this.beginStop(session, reason);
    this.end(session);
  }

  /**
   * The session becomes `stopping` (terminal, new incarnation) with a `playbackSession` changed
   * event; `endReason` says why, and a later stop keeps the first reason (D-207, D-224).
   */
  beginStop(session: PlaybackSession, reason: EndReason = 'stopped'): void {
    if (session.lifecycle === 'stopping') {
      return;
    }
    session.lifecycle = 'stopping';
    markEnding(session, reason);
    for (const member of session.members) {
      member.status = 'stopping';
    }
    session.incarnation += 1;
    this.emitChanged(session);
  }

  /** The session ends (source deadline, all outputs lost, a stop): removed, with its events. */
  end(session: PlaybackSession): void {
    this.remove(session.id);
    this.emit('resource_deleted', session);
    this.emitSpeakers(session.members.map((member) => member.speaker.id));
  }

  /* ------------------------------- state controls ------------------------------- */

  /**
   * Control: the session's lifecycle or source status changes (Starting, the phone connects,
   * reconnect wait, source error). `connected` clears the deadline and turns `starting` members to
   * `playing`; `waiting` and `reconnect_wait` set a deadline from now. Emits `playbackSession`
   * changed, and `speaker` changed per member when the lifecycle moves between `starting` and the
   * rest (their `playback.state` changes).
   */
  setSessionState(
    sessionId: string,
    change: { readonly lifecycle?: SessionLifecycle; readonly sourceStatus?: SourceStatus },
  ): void {
    const session = this.requireSession(sessionId);
    const before = { lifecycle: session.lifecycle, sourceStatus: session.sourceStatus };
    if (change.lifecycle !== undefined) {
      session.lifecycle = change.lifecycle;
    }
    if (session.lifecycle === 'starting' || session.lifecycle === 'active') {
      delete (session as Writable<PlaybackSession>).endReason;
    }
    if (change.sourceStatus !== undefined && change.sourceStatus !== session.sourceStatus) {
      session.sourceStatus = change.sourceStatus;
      // An accepted pairing is complete when the phone connects: the starter's phone is remembered.
      if (
        change.sourceStatus === 'connected' &&
        session.bluetoothPairing?.status === 'accepted' &&
        session.startedBy &&
        session.sourceSpeakerId
      ) {
        this.store.getWorld().rememberPhone(session.startedBy.id, session.sourceSpeakerId, 'Mock phone');
      }
      if (change.sourceStatus !== 'waiting' && session.bluetoothPairing != null) {
        // The attempt ends with the initial source wait (connected, grace, error).
        session.bluetoothPairing = null;
      }
      if (!phoneStatus(change.sourceStatus)) {
        // The song and cover belong to the connected phone (D-237, D-243).
        this.phones.clear(session);
      }
      const now = this.store.getWorld().now();
      if (phoneStatus(change.sourceStatus)) {
        session.sourceDeadlineAt = null;
        if (change.sourceStatus === 'connected' && session.lifecycle === 'active') {
          for (const member of session.members) {
            if (member.status === 'starting') {
              member.status = 'playing';
            }
          }
        }
      } else if (change.sourceStatus === 'waiting') {
        session.sourceDeadlineAt = toIso(now + SOURCE_WAIT_MS);
      } else if (change.sourceStatus === 'reconnect_wait') {
        // The grace of a phone (FR-AUDIO-016), or the wait for a library (D-282).
        session.sourceDeadlineAt = toIso(now + (session.source.kind === 'file' ? 10 * 60_000 : 60_000));
      }
    }
    if (session.lifecycle === 'stopping') {
      markEnding(session, 'stopped');
    } else if (session.lifecycle === 'ending') {
      markEnding(session, endReasonOfDeadline(session.sourceStatus));
    }
    if (before.lifecycle === session.lifecycle && before.sourceStatus === session.sourceStatus) {
      return;
    }
    session.incarnation += 1;
    this.emitChanged(session);
    if ((before.lifecycle === 'starting') !== (session.lifecycle === 'starting')) {
      this.emitSpeakers(session.members.map((member) => member.speaker.id));
    }
  }

  /**
   * A member's speaker goes offline or comes back (the liveness tracker): the member keeps its row
   * with status `recovering` (FR-PLAY-011 "receiver-recovery status"; A5.9 `PlaybackPresence`) and
   * returns to `playing` when it renews its authority. Emits `playbackSession` changed for each
   * affected session.
   */
  speakerOnlineChanged(speakerId: string, online: boolean): void {
    for (const session of this.sessions) {
      const member = session.members.find((m) => m.speaker.id === speakerId);
      if (member === undefined) {
        continue;
      }
      member.speaker.online = online;
      if (!online && member.status !== 'recovering' && member.status !== 'stopping' && member.status !== 'stop_unconfirmed') {
        member.status = 'recovering';
      } else if (online && member.status === 'recovering') {
        // The returning node recovers through its next authority renewal (A5.9): playing again.
        member.status = session.lifecycle === 'active' ? 'playing' : 'starting';
      } else {
        continue;
      }
      session.incarnation += 1;
      this.emitChanged(session);
    }
  }

  /* ------------------------------- volume (C5.2) ------------------------------- */

  /**
   * setMasterVolume after the checks: every member's output is individual × master (FR-AUDIO-010);
   * individual levels and saved volumes stay. Raises the incarnation; emits `playbackSession`
   * changed and `speaker` changed per member (their `playback.sessionVolume`).
   */
  applyMasterVolume(session: PlaybackSession, volume: number): void {
    session.masterVolume = volume;
    for (const member of session.members) {
      member.outputVolume = Math.round((member.individualVolume * volume) / 100);
    }
    session.incarnation += 1;
    this.emitChanged(session);
    this.emitSpeakers(session.members.map((member) => member.speaker.id));
  }

  /**
   * setSpeakerSessionVolume after the checks: the member's individual level for this session only
   * (the saved volume stays, FR-AUDIO-009); output is individual × master in room and group sessions.
   */
  applyIndividualVolume(session: PlaybackSession, member: SessionMember, volume: number): void {
    member.individualVolume = volume;
    member.outputVolume = Math.round((volume * (session.masterVolume ?? 100)) / 100);
    session.incarnation += 1;
    this.emitChanged(session);
    this.emitSpeakers([member.speaker.id]);
  }

  /** Control: the session's incarnation rises as another person's change would (D-067); `playbackSession` changed. */
  bumpIncarnation(sessionId: string): void {
    const session = this.requireSession(sessionId);
    session.incarnation += 1;
    this.emitChanged(session);
  }

  /* ------------------------------- Bluetooth pairing (C5.2, D-194) ------------------------------- */

  /** A pairing attempt lives this long from its creation (FR-AUDIO-002, ADR 0077: 30 s on the node, D-194). */
  static readonly PAIRING_MS = 30_000;

  /** Every attempt ever created, by ID, so an answer can tell an over attempt (409) from an unknown one (404). */
  private readonly knownAttempts = new Set<string>();

  /** True for an attempt this mock created and that is no longer the session's current one. */
  isKnownAttempt(attemptId: string): boolean {
    return this.knownAttempts.has(attemptId);
  }

  /**
   * An answer to the current attempt: `accepted` keeps the attempt until the phone connects, `failed` keeps it until
   * it expires or a newer one comes (D-194). The incarnation rises and `playbackSession` changes.
   */
  answerPairing(session: PlaybackSession, accept: boolean): void {
    if (session.bluetoothPairing == null) {
      return;
    }
    session.bluetoothPairing.status = accept ? 'accepted' : 'failed';
    session.incarnation += 1;
    this.emitChanged(session);
  }

  /**
   * Control: a phone asks to pair, so the starter has a comparison code to answer. Only a Bluetooth
   * session in its initial source wait takes one (no card during the reconnect grace, SP-21); a new
   * request replaces a pending attempt with a new `attemptId`. Returns the attempt ID.
   */
  requestPairing(sessionId: string, comparisonCode = '123456'): string {
    const session = this.requireSession(sessionId);
    if (!/^[0-9]{6}$/.test(comparisonCode)) {
      throw new RangeError('A comparison code is six digits');
    }
    if (session.source.kind !== 'bluetooth' || session.sourceStatus !== 'waiting') {
      throw new RangeError(`Session ${sessionId} is not waiting for a Bluetooth phone`);
    }
    const now = this.store.getWorld().now();
    const attemptId = newId(now);
    // The attempt never outlives the source deadline: the original deadline is not extended (FR-AUDIO-002).
    const deadline = session.sourceDeadlineAt == null ? Number.POSITIVE_INFINITY : Date.parse(session.sourceDeadlineAt);
    session.bluetoothPairing = {
      attemptId,
      comparisonCode,
      expiresAt: toIso(Math.min(now + MockPlayback.PAIRING_MS, deadline)),
      status: 'awaiting_answer',
    };
    this.knownAttempts.add(attemptId);
    session.incarnation += 1;
    this.emitChanged(session);
    return attemptId;
  }

  /** The pending attempt is gone (expired, answered): the incarnation rises and `playbackSession` changes. */
  clearPairing(session: PlaybackSession): void {
    if (session.bluetoothPairing === undefined || session.bluetoothPairing === null) {
      return;
    }
    session.bluetoothPairing = null;
    session.incarnation += 1;
    this.emitChanged(session);
  }

  /** The session as the caller reads it: the pairing attempt is shown only to the starter (FR-AUDIO-002). */
  viewFor(account: MockAccount, session: PlaybackSession): PlaybackSession {
    this.files.refreshPosition(session);
    const copy: Writable<PlaybackSession> = structuredClone(session);
    // The origin's name as it is now: a rename shows at the next read (D-206).
    copy.originName = (this.targetName(session.origin) ?? session.originName).slice(0, 200);
    copy.controls = this.phones.controlsOf(session);
    // The rights of this caller (D-268).
    copy.canControl = this.store.canUseTarget(account, session.origin);
    copy.members = copy.members.map((member) => ({
      ...member,
      canSetVolume: this.store.rightsOnSpeaker(account, member.speaker.id).use,
    }));
    if (copy.file !== undefined) Object.assign(copy.file, this.files.currentPlace(account, session));
    if (session.startedBy?.id !== account.id) {
      delete copy.bluetoothPairing;
    }
    // The current file's cover only for a caller with effective Use on its library (FR-AUDIO-021).
    if (copy.file?.cover !== undefined && 'error' in this.store.libraries.requireLibraryUse(account, copy.file.cover.libraryId)) {
      delete copy.file.cover;
    }
    return copy;
  }

  /* ------------------------------- events ------------------------------- */

  /** `playbackSession` changed to the origin's audience; after a handover also to the former origin's. */
  emitChanged(session: PlaybackSession, formerOrigin?: PlaybackTarget): void {
    this.emit('resource_changed', session, formerOrigin);
  }

  /** A new session: `playbackSession` changed, then `speaker` changed for each admitted member. */
  emitStarted(session: PlaybackSession): void {
    this.emitChanged(session);
    this.emitSpeakers(session.members.map((member) => member.speaker.id));
    this.connectRememberedPhone(session);
  }

  emitSpeakers(speakerIds: readonly string[]): void {
    for (const id of speakerIds) {
      if (this.store.findSpeaker(id) === undefined) {
        continue;
      }
      this.store
        .getEventHub()
        .emit(
          { type: 'resource_changed', resourceType: 'speaker', resourceId: id },
          { audience: this.store.speakerAudience(id) },
        );
    }
  }

  private emit(
    type: 'resource_changed' | 'resource_deleted',
    session: PlaybackSession,
    formerOrigin?: PlaybackTarget,
  ): void {
    const audience = this.originAudience(session.origin);
    this.store.getEventHub().emit(
      { type, resourceType: 'playbackSession', resourceId: session.id },
      {
        audience:
          formerOrigin === undefined
            ? audience
            : this.store.mergeAudiences(audience, this.originAudience(formerOrigin)),
      },
    );
  }

  private requireSession(sessionId: string): PlaybackSession {
    const session = this.find(sessionId);
    if (session === undefined) {
      throw new RangeError(`No playback session ${sessionId}`);
    }
    return session;
  }
}
