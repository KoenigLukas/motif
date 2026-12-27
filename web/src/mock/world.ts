import type { Schemas } from '../api';
import { newId, newLinkToken, newResetCode, normalizeResetCode, toIso } from './ids';
import {
  MockPermissions,
  type MockUserGroupRef,
  type MockUserRights,
  type PermissionSpeaker,
  type PermissionsSeed,
} from './permissions';

export type MockUser = Schemas['User'];
export type MockMe = Schemas['Me'];
export type MockAuthSessionView = Schemas['AuthSession'];
export type MockInvitationView = Schemas['Invitation'];
export type { MockUserGroupRef, MockUserRights };

/** The five-session cap per account (NFR-AUTH-004). */
export const SESSION_CAP = 5;
/** Consecutive failures after which sign-in and reset-code recovery pause (NFR-AUTH-005). */
export const THROTTLE_THRESHOLD = 5;
export const THROTTLE_BASE_SECONDS = 30;
export const THROTTLE_MAX_SECONDS = 900;
export const INVITATION_LIFETIME_MS = 7 * 24 * 60 * 60 * 1000;
export const RECOVERY_LINK_LIFETIME_MS = 24 * 60 * 60 * 1000;

/** The built-in avatar set served by listAvatars (D-105, D-108). */
export const MOCK_AVATARS: readonly { readonly key: string; readonly label: string }[] = [
  { key: 'cat', label: 'Cat' },
  { key: 'dog', label: 'Dog' },
  { key: 'fox', label: 'Fox' },
  { key: 'bear', label: 'Bear' },
  { key: 'panda', label: 'Panda' },
  { key: 'rabbit', label: 'Rabbit' },
  { key: 'owl', label: 'Owl' },
  { key: 'penguin', label: 'Penguin' },
  { key: 'frog', label: 'Frog' },
  { key: 'koala', label: 'Koala' },
];

export interface MockAccount {
  id: string;
  username: string;
  /** null means "lenient": any password except the literal 'wrong' is accepted (C0 compatibility). */
  password: string | null;
  resetCode: string;
  avatar: string | null;
  isAdmin: boolean;
  createdAt: string;
}

export interface MockAuthSession {
  id: string;
  userId: string;
  deviceLabel: string | null;
  createdAtMs: number;
  lastRefreshedAtMs: number;
}

export type StoredInvitationStatus = 'valid' | 'revoked' | 'redeemed';

export interface MockInvitation {
  id: string;
  token: string;
  createdBy: string | null;
  createdAtMs: number;
  expiresAtMs: number;
  status: StoredInvitationStatus;
  redeemedBy: string | null;
  note?: string;
}

export type StoredLinkStatus = 'valid' | 'revoked' | 'consumed';

export interface MockRecoveryLink {
  id: string;
  token: string;
  userId: string;
  createdAtMs: number;
  expiresAtMs: number;
  status: StoredLinkStatus;
}

interface ThrottleEntry {
  failures: number;
  lockedUntilMs: number;
}

/* ------------------------------ seed description ------------------------------ */

export interface SeedAccount {
  readonly id: string;
  readonly username: string;
  readonly password: string | null;
  readonly resetCode: string;
  readonly avatar: string | null;
  readonly isAdmin: boolean;
  readonly createdAt: string;
  /** The user groups the account is a member of (by ID; they must exist in `permissions`). */
  readonly userGroups: readonly MockUserGroupRef[];
}

export interface SeedAuthSession {
  readonly id: string;
  readonly userId: string;
  readonly deviceLabel: string | null;
  readonly createdAgoMs: number;
  readonly refreshedAgoMs: number;
  /** Marks the browser's own session. At most one. */
  readonly current?: boolean;
}

export interface SeedInvitation {
  readonly id: string;
  readonly token: string;
  readonly createdBy: string | null;
  readonly createdAgoMs: number;
  /** Positive: expires in the future. Negative or zero: already expired. */
  readonly expiresInMs: number;
  readonly status: StoredInvitationStatus;
  readonly redeemedBy?: string | null;
  readonly note?: string;
}

export interface SeedThrottle {
  readonly username: string;
  readonly failures: number;
  readonly lockedForMs: number;
}

/** A phone remembered for one user on one speaker (FR-AUDIO-024). The mock has no Bluetooth address. */
export interface MockPhone {
  readonly id: string;
  readonly userId: string;
  readonly speakerId: string;
  readonly name: string | null;
  readonly pairedAtMs: number;
  lastUsedAtMs: number;
}

export interface SeedPhone {
  readonly id: string;
  readonly userId: string;
  readonly speakerId: string;
  readonly name: string | null;
  readonly pairedAgoMs: number;
  readonly usedAgoMs: number;
}

/** A program that holds a device token of a user (FR-AUTH-017). The mock keeps no token. */
export interface MockDeviceToken {
  readonly id: string;
  readonly userId: string;
  readonly name: string;
  readonly createdAtMs: number;
  readonly lastUsedAtMs: number;
}

export interface SeedDeviceToken {
  readonly id: string;
  readonly userId: string;
  readonly name: string;
  readonly createdAgoMs: number;
  readonly usedAgoMs: number;
}

export interface MockWorldSeed {
  readonly deviceTokens?: readonly SeedDeviceToken[];
  readonly phones?: readonly SeedPhone[];
  readonly accounts: readonly SeedAccount[];
  readonly sessions: readonly SeedAuthSession[];
  readonly invitations: readonly SeedInvitation[];
  readonly throttles: readonly SeedThrottle[];
  /** Rooms, speaker groups, user groups (one default) and direct grants (C4.1). */
  readonly permissions: PermissionsSeed;
}

function removeWhere<T>(list: T[], matches: (item: T) => boolean): void {
  for (let i = list.length - 1; i >= 0; i -= 1) {
    if (matches(list[i]!)) {
      list.splice(i, 1);
    }
  }
}

/* ---------------------------------- the world --------------------------------- */

/**
 * In-memory accounts, sign-in sessions, invitations, recovery links and throttling for the
 * mock App API. Mirrors the observable behavior of the accepted contract (app-api.yaml 1.1.0).
 */
export class MockWorld {
  readonly accounts: MockAccount[] = [];
  readonly sessions: MockAuthSession[] = [];
  readonly invitations: MockInvitation[] = [];
  readonly links: MockRecoveryLink[] = [];
  readonly phones: MockPhone[] = [];
  readonly deviceTokens: MockDeviceToken[] = [];
  private readonly throttles = new Map<string, ThrottleEntry>();
  /** Rooms, speaker groups, user groups, grants and the effective-rights evaluator (C4.1). */
  readonly permissions: MockPermissions;
  private clockOffsetMs = 0;
  /** ID of the browser's own session, or null when the browser holds none. */
  currentSessionId: string | null = null;
  /** Called with the IDs of sessions the server ended (the store signals their streams). */
  onSessionsEnded: ((sessionIds: readonly string[]) => void) | null = null;

  /** `speakers` gives the adopted speakers (the store's live list) to the rights evaluator. */
  constructor(seed: MockWorldSeed, speakers: () => readonly PermissionSpeaker[] = () => []) {
    const now = this.now();
    for (const account of seed.accounts) {
      this.accounts.push({
        id: account.id,
        username: account.username,
        password: account.password,
        resetCode: account.resetCode,
        avatar: account.avatar,
        isAdmin: account.isAdmin,
        createdAt: account.createdAt,
      });
    }
    this.permissions = new MockPermissions(
      seed.permissions,
      seed.accounts.map((account) => ({
        userId: account.id,
        groupIds: account.userGroups.map((group) => group.id),
      })),
      { speakers, accounts: () => this.accounts },
    );
    for (const token of seed.deviceTokens ?? []) {
      this.deviceTokens.push({
        id: token.id,
        userId: token.userId,
        name: token.name,
        createdAtMs: now - token.createdAgoMs,
        lastUsedAtMs: now - token.usedAgoMs,
      });
    }
    for (const phone of seed.phones ?? []) {
      this.phones.push({
        id: phone.id,
        userId: phone.userId,
        speakerId: phone.speakerId,
        name: phone.name,
        pairedAtMs: now - phone.pairedAgoMs,
        lastUsedAtMs: now - phone.usedAgoMs,
      });
    }
    for (const session of seed.sessions) {
      this.sessions.push({
        id: session.id,
        userId: session.userId,
        deviceLabel: session.deviceLabel,
        createdAtMs: now - session.createdAgoMs,
        lastRefreshedAtMs: now - session.refreshedAgoMs,
      });
      if (session.current === true) {
        this.currentSessionId = session.id;
      }
    }
    for (const invitation of seed.invitations) {
      this.invitations.push({
        id: invitation.id,
        token: invitation.token,
        createdBy: invitation.createdBy,
        createdAtMs: now - invitation.createdAgoMs,
        expiresAtMs: now + invitation.expiresInMs,
        status: invitation.status,
        redeemedBy: invitation.redeemedBy ?? null,
        ...(invitation.note === undefined ? {} : { note: invitation.note }),
      });
    }
    for (const throttle of seed.throttles) {
      this.throttles.set(throttle.username.toLowerCase(), {
        failures: throttle.failures,
        lockedUntilMs: now + throttle.lockedForMs,
      });
    }
  }

  /* ----------------------------------- clock ----------------------------------- */

  now(): number {
    return Date.now() + this.clockOffsetMs;
  }

  /** Moves the mock clock forward (expires invitations, links and throttles). */
  advanceTime(ms: number): void {
    if (!Number.isFinite(ms) || ms < 0) {
      throw new RangeError(`Cannot advance the mock clock by ${ms}`);
    }
    this.clockOffsetMs += ms;
  }

  /* ---------------------------------- accounts --------------------------------- */

  accountById(id: string): MockAccount | undefined {
    return this.accounts.find((account) => account.id === id);
  }

  accountByUsername(username: string): MockAccount | undefined {
    const wanted = username.trim().toLowerCase();
    return this.accounts.find((account) => account.username.toLowerCase() === wanted);
  }

  adminCount(): number {
    return this.accounts.filter((account) => account.isAdmin).length;
  }

  toUser(account: MockAccount, includeGroups: boolean): MockUser {
    return {
      id: account.id,
      username: account.username,
      avatar: account.avatar,
      isAdmin: account.isAdmin,
      createdAt: account.createdAt,
      ...(includeGroups ? { userGroups: this.permissions.userGroupRefsOf(account.id) } : {}),
    };
  }

  /** Me always carries sessionCount in 1..5; userGroups only for administrators. */
  toMe(account: MockAccount): MockMe {
    const count = Math.min(SESSION_CAP, Math.max(1, this.sessionsOf(account.id).length));
    return { ...this.toUser(account, account.isAdmin), sessionCount: count };
  }

  /** Creates a standard account in the default user group; returns it with its first reset code. */
  createAccount(username: string, password: string): MockAccount {
    const account: MockAccount = {
      id: newId(this.now()),
      username,
      password,
      resetCode: newResetCode(),
      avatar: null,
      isAdmin: false,
      createdAt: toIso(this.now()),
    };
    this.accounts.push(account);
    this.permissions.joinDefaultGroup(account.id);
    return account;
  }

  /** Inserts or replaces an account (used by test controls such as setUser). */
  upsertAccount(me: MockMe): MockAccount {
    const existing = this.accountById(me.id);
    if (existing) {
      existing.username = me.username;
      existing.avatar = me.avatar;
      existing.isAdmin = me.isAdmin;
      existing.createdAt = me.createdAt;
      if (me.userGroups !== undefined) {
        this.permissions.setGroupsOfUser(existing.id, me.userGroups);
      }
      return existing;
    }
    const account: MockAccount = {
      id: me.id,
      username: me.username,
      password: null,
      resetCode: newResetCode(),
      avatar: me.avatar,
      isAdmin: me.isAdmin,
      createdAt: me.createdAt,
    };
    this.accounts.push(account);
    this.permissions.setGroupsOfUser(account.id, me.userGroups ?? []);
    return account;
  }

  /** Removes the account, its sessions, its links and every reference to it. */
  deleteAccount(id: string): void {
    const index = this.accounts.findIndex((account) => account.id === id);
    if (index < 0) {
      return;
    }
    this.accounts.splice(index, 1);
    this.endAllSessions(id);
    for (let i = this.links.length - 1; i >= 0; i -= 1) {
      if (this.links[i]!.userId === id) {
        this.links.splice(i, 1);
      }
    }
    for (const invitation of this.invitations) {
      if (invitation.createdBy === id) {
        invitation.createdBy = null;
      }
      if (invitation.redeemedBy === id) {
        invitation.redeemedBy = null;
      }
    }
    this.permissions.forgetUser(id);
    this.dropPhones((phone) => phone.userId === id);
    this.dropDeviceTokens((token) => token.userId === id);
  }

  /* ----------------------------------- phones ---------------------------------- */

  /** The user's remembered phones, most recently used first. */
  phonesOf(userId: string): MockPhone[] {
    return this.phones.filter((phone) => phone.userId === userId).sort((a, b) => b.lastUsedAtMs - a.lastUsedAtMs);
  }

  /** A phone connected: the user's entry of that name on the speaker is used now, or a new one is added. */
  rememberPhone(userId: string, speakerId: string, name: string | null): MockPhone {
    const now = this.now();
    let phone = this.phones.find((p) => p.userId === userId && p.speakerId === speakerId && p.name === name);
    if (phone === undefined) {
      phone = { id: newId(now), userId, speakerId, name, pairedAtMs: now, lastUsedAtMs: now };
      this.phones.push(phone);
    }
    phone.lastUsedAtMs = now;
    return phone;
  }

  dropPhones(matches: (phone: MockPhone) => boolean): void {
    removeWhere(this.phones, matches);
  }

  /* -------------------------------- device tokens ------------------------------ */

  /** The user's connected programs, most recently used first. */
  deviceTokensOf(userId: string): MockDeviceToken[] {
    return this.deviceTokens.filter((token) => token.userId === userId).sort((a, b) => b.lastUsedAtMs - a.lastUsedAtMs);
  }

  dropDeviceTokens(matches: (token: MockDeviceToken) => boolean): void {
    removeWhere(this.deviceTokens, matches);
  }

  verifyPassword(account: MockAccount, supplied: string): boolean {
    return account.password === null ? supplied !== 'wrong' : account.password === supplied;
  }

  matchesResetCode(account: MockAccount, supplied: string): boolean {
    return normalizeResetCode(account.resetCode) === normalizeResetCode(supplied);
  }

  /** Replaces the account's reset code and returns the new one (shown once). */
  rotateResetCode(account: MockAccount): string {
    account.resetCode = newResetCode();
    return account.resetCode;
  }

  /* ---------------------------------- sessions --------------------------------- */

  sessionById(id: string): MockAuthSession | undefined {
    return this.sessions.find((session) => session.id === id);
  }

  /** The caller's sessions, most recently refreshed first. */
  sessionsOf(userId: string): MockAuthSession[] {
    return this.sessions
      .filter((session) => session.userId === userId)
      .sort((a, b) => b.lastRefreshedAtMs - a.lastRefreshedAtMs);
  }

  toAuthSession(session: MockAuthSession): MockAuthSessionView {
    return {
      id: session.id,
      deviceLabel: session.deviceLabel,
      createdAt: toIso(session.createdAtMs),
      lastRefreshedAt: toIso(session.lastRefreshedAtMs),
      current: session.id === this.currentSessionId,
    };
  }

  /** Starts a session; at the cap the least recently used one ends first (NFR-AUTH-004). */
  createSession(userId: string, deviceLabel: string | null): MockAuthSession {
    const live = this.sessionsOf(userId);
    if (live.length >= SESSION_CAP) {
      const oldest = live[live.length - 1]!;
      this.endSession(oldest.id);
    }
    const now = this.now();
    const session: MockAuthSession = {
      id: newId(now),
      userId,
      deviceLabel,
      createdAtMs: now,
      lastRefreshedAtMs: now,
    };
    this.sessions.push(session);
    return session;
  }

  touchSession(id: string): void {
    const session = this.sessionById(id);
    if (session) {
      session.lastRefreshedAtMs = this.now();
    }
  }

  /**
   * Ends a session. `signal` false skips `onSessionsEnded` (the browser replacing its own
   * credentials at sign-in does not delete the old session on the real server).
   */
  endSession(id: string, signal = true): void {
    const index = this.sessions.findIndex((session) => session.id === id);
    if (index >= 0) {
      this.sessions.splice(index, 1);
      if (signal) {
        this.onSessionsEnded?.([id]);
      }
    }
  }

  /** Ends every session of a user, optionally keeping one. */
  endAllSessions(userId: string, exceptId?: string): void {
    const ended: string[] = [];
    for (let i = this.sessions.length - 1; i >= 0; i -= 1) {
      const session = this.sessions[i]!;
      if (session.userId === userId && session.id !== exceptId) {
        this.sessions.splice(i, 1);
        ended.push(session.id);
      }
    }
    if (ended.length > 0) {
      this.onSessionsEnded?.(ended);
    }
  }

  /* ---------------------------------- throttle --------------------------------- */

  /** Seconds the username remains paused, or null when attempts are allowed. */
  throttleRetryAfter(username: string): number | null {
    const entry = this.throttles.get(username.trim().toLowerCase());
    if (!entry) {
      return null;
    }
    const remainingMs = entry.lockedUntilMs - this.now();
    return remainingMs > 0 ? Math.max(1, Math.ceil(remainingMs / 1000)) : null;
  }

  /** Counts a failed sign-in, reset-code recovery, password change or account deletion; the pause doubles up to fifteen minutes. */
  recordFailure(username: string): void {
    const key = username.trim().toLowerCase();
    const entry = this.throttles.get(key) ?? { failures: 0, lockedUntilMs: 0 };
    entry.failures += 1;
    if (entry.failures >= THROTTLE_THRESHOLD) {
      const seconds = Math.min(
        THROTTLE_MAX_SECONDS,
        THROTTLE_BASE_SECONDS * 2 ** (entry.failures - THROTTLE_THRESHOLD),
      );
      entry.lockedUntilMs = this.now() + seconds * 1000;
    }
    this.throttles.set(key, entry);
  }

  clearFailures(username: string): void {
    this.throttles.delete(username.trim().toLowerCase());
  }

  /* -------------------------------- invitations -------------------------------- */

  invitationById(id: string): MockInvitation | undefined {
    return this.invitations.find((invitation) => invitation.id === id);
  }

  invitationByToken(token: string): MockInvitation | undefined {
    return this.invitations.find((invitation) => invitation.token === token);
  }

  invitationState(invitation: MockInvitation): MockInvitationView['state'] {
    if (invitation.status === 'redeemed') {
      return 'redeemed';
    }
    if (invitation.status === 'revoked') {
      return 'revoked';
    }
    return invitation.expiresAtMs <= this.now() ? 'expired' : 'valid';
  }

  private userRef(userId: string | null): { id: string; username: string } | null {
    const account = userId === null ? undefined : this.accountById(userId);
    return account ? { id: account.id, username: account.username } : null;
  }

  toInvitation(invitation: MockInvitation): MockInvitationView {
    const state = this.invitationState(invitation);
    return {
      id: invitation.id,
      createdBy: this.userRef(invitation.createdBy),
      createdAt: toIso(invitation.createdAtMs),
      expiresAt: toIso(invitation.expiresAtMs),
      state,
      ...(invitation.note === undefined ? {} : { note: invitation.note }),
      ...(state === 'redeemed' ? { redeemedBy: this.userRef(invitation.redeemedBy) } : {}),
    };
  }

  /** Newest first. */
  listInvitations(): MockInvitation[] {
    return this.invitations
      .map((invitation, index) => ({ invitation, index }))
      .sort((a, b) => b.invitation.createdAtMs - a.invitation.createdAtMs || b.index - a.index)
      .map((entry) => entry.invitation);
  }

  createInvitation(createdBy: string | null, note?: string): MockInvitation {
    const now = this.now();
    const invitation: MockInvitation = {
      id: newId(now),
      token: newLinkToken(),
      createdBy,
      createdAtMs: now,
      expiresAtMs: now + INVITATION_LIFETIME_MS,
      status: 'valid',
      redeemedBy: null,
      ...(note === undefined ? {} : { note }),
    };
    this.invitations.push(invitation);
    return invitation;
  }

  /* ------------------------------- recovery links ------------------------------ */

  linkByToken(token: string): MockRecoveryLink | undefined {
    return this.links.find((link) => link.token === token);
  }

  issueRecoveryLink(userId: string): MockRecoveryLink {
    const now = this.now();
    const link: MockRecoveryLink = {
      id: newId(now),
      token: newLinkToken(),
      userId,
      createdAtMs: now,
      expiresAtMs: now + RECOVERY_LINK_LIFETIME_MS,
      status: 'valid',
    };
    this.links.push(link);
    return link;
  }

  /** A link redeems only while valid, unexpired and bound to a standard account. */
  linkRedeemable(link: MockRecoveryLink): boolean {
    if (link.status !== 'valid' || link.expiresAtMs <= this.now()) {
      return false;
    }
    const account = this.accountById(link.userId);
    return account !== undefined && !account.isAdmin;
  }

  /** Invalidates every outstanding recovery link of a user. */
  revokeLinksOf(userId: string): void {
    for (const link of this.links) {
      if (link.userId === userId && link.status === 'valid') {
        link.status = 'revoked';
      }
    }
  }
}
