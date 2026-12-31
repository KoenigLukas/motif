import type { EntitySymbol, Schemas } from '../api';

export type MockUserRights = Schemas['UserRights'];
export type MockEffectiveRight = Schemas['EffectiveRight'];
export type MockRightSource = MockEffectiveRight['via'][number];
export type MockGrantsByKind = Schemas['GrantsByKind'];
export type MockUserGroupRef = Schemas['UserGroupRef'];

/**
 * Permission stores and the one effective-rights evaluator of the mock App API (C4.1).
 *
 * Mirrors the rules of A4 (server/docs/internals.md, "Browser sessions and item rights" and
 * "Grants and effective rights"; FR-PERM-002, -003, -007, -011, D-014):
 * - A grant means Use on its item; `manage` adds Manage. A user's grants are the union of their
 *   direct grants and the grants of every user group they belong to.
 * - Use (never Manage) on a room extends to the adopted speakers in it, Use on a speaker group to
 *   its member speakers. Rooms and speaker groups get rights only from their own grants.
 * - Administrators hold Use and Manage on every existing item (`administrator` source).
 * - One `EffectiveRight` per item, every source in `via`, in the order administrator, direct,
 *   userGroup (by group ID), room, speakerGroup.
 *
 * Store API for the routes (later tasks build the room, speaker-group and user-group routes on it):
 * - `rooms`, `speakerGroups`, `userGroups`: the live records; mutate them inside
 *   `MockStore.mutateAndEmit`. A room's members are not stored: they are the speakers whose
 *   `roomId` names it (`roomMemberIds`), so a speaker is in at most one room.
 * - `findRoom`, `findSpeakerGroup`, `findUserGroup`, `defaultUserGroup()`.
 * - `directGrantsOf(userId)` / `replaceDirectGrants(userId, kind, grants)`.
 * - `userGroupIdsOf(userId)`, `userGroupRefsOf(userId)`, `setUserGroupMembers(groupId, userIds)`.
 * - `addUserGroup`, `deleteUserGroup`, `userGroupGrantsOf`, `userGroupHasGrants`,
 *   `replaceUserGroupGrants` (C4.11, the user-group routes).
 * - `userRights(account)`: the `UserRights` answer of `getUserRights`.
 * - `rightsOn(account, kind, itemId)`: `{ use, manage }` on one item (the `CallerRights` of a view).
 * - `useHolders(kind, itemId)`: the standard users with Use on the item (event audiences).
 * - `missingItemIds(kind, ids)`: the IDs that name no existing item of the kind (grant checks).
 * - `forgetSpeaker(id)`, `forgetUser(id)`: drop grants and memberships with the item or account.
 * - Libraries (FEAT-021.7, ADR 0063) are the fourth kind: a grant is Use, `manage` adds Manage, both
 *   through direct or user-group grants; no propagation. `setLibrarySource` tells the evaluator which
 *   libraries exist. `rightsOn(account, 'libraries', id)` and `effective.libraries` are grants only;
 *   the publication path to Use (D-075) and the `use:library` / `manage:library` gates are in
 *   `MockLibraries` (`rightsOf`, `requireLibraryUse`, `requireLibraryManage`).
 */

export type ItemKind = 'speakers' | 'rooms' | 'speakerGroups' | 'libraries';
export const ITEM_KINDS: readonly ItemKind[] = ['speakers', 'rooms', 'speakerGroups', 'libraries'];

/** One grant: Use on the item, `manage` adds Manage (D-014). */
export interface MockGrant {
  readonly itemId: string;
  readonly manage: boolean;
}

export type MockGrants = Record<ItemKind, MockGrant[]>;

export interface MockRoom {
  readonly id: string;
  name: string;
  description: string | null;
  /** The chosen symbol (ADR 0118); absent or null while none is chosen. */
  symbol?: EntitySymbol | null;
  /** The floor it stands on and where it stands there (D-288); absent or null for none. */
  floorId?: string | null;
  place?: Schemas['RoomPlace'] | null;
}

export interface MockSpeakerGroup {
  readonly id: string;
  name: string;
  description: string | null;
  /** The chosen symbol (ADR 0118); absent or null while none is chosen. */
  symbol?: EntitySymbol | null;
  /** Member speaker IDs (adopted speakers), in the order they were set. */
  memberIds: string[];
}

export interface MockUserGroup {
  readonly id: string;
  name: string;
  /** The group every new account joins; exactly one exists and it cannot be deleted. */
  readonly isDefault: boolean;
  memberIds: string[];
  grants: MockGrants;
}

/** What the evaluator needs to know about an adopted speaker. */
export interface PermissionSpeaker {
  readonly id: string;
  readonly name: string;
  readonly roomId: string | null;
}

/** What the evaluator needs to know about an account. */
export interface PermissionAccount {
  readonly id: string;
  readonly isAdmin: boolean;
}

/* ------------------------------ seed description ------------------------------ */

export type SeedGrants = Partial<Record<ItemKind, readonly MockGrant[]>>;

export interface SeedRoom {
  readonly id: string;
  readonly name: string;
  readonly description?: string | null;
  readonly floorId?: string | null;
}

export interface SeedSpeakerGroup {
  readonly id: string;
  readonly name: string;
  readonly description?: string | null;
  readonly memberIds?: readonly string[];
}

/** A user group; its members come from the accounts' `userGroups` refs. */
export interface SeedUserGroup {
  readonly id: string;
  readonly name: string;
  readonly isDefault?: boolean;
  readonly grants?: SeedGrants;
}

export interface PermissionsSeed {
  readonly rooms: readonly SeedRoom[];
  readonly speakerGroups: readonly SeedSpeakerGroup[];
  /** Must contain exactly one group with `isDefault: true`. */
  readonly userGroups: readonly SeedUserGroup[];
  /** Direct grants per user ID; users without an entry have none. */
  readonly directGrants: Readonly<Record<string, SeedGrants>>;
}

export interface PermissionsDeps {
  /** The adopted speakers, read on every evaluation (the store's live list). */
  readonly speakers: () => readonly PermissionSpeaker[];
  /** Every account, read on every evaluation. */
  readonly accounts: () => readonly PermissionAccount[];
}

function emptyGrants(): MockGrants {
  return { speakers: [], rooms: [], speakerGroups: [], libraries: [] };
}

function grantsFromSeed(seed: SeedGrants | undefined): MockGrants {
  return {
    speakers: (seed?.speakers ?? []).map((g) => ({ itemId: g.itemId, manage: g.manage })),
    rooms: (seed?.rooms ?? []).map((g) => ({ itemId: g.itemId, manage: g.manage })),
    speakerGroups: (seed?.speakerGroups ?? []).map((g) => ({ itemId: g.itemId, manage: g.manage })),
    libraries: (seed?.libraries ?? []).map((g) => ({ itemId: g.itemId, manage: g.manage })),
  };
}

/** Copies the grants of every kind, ordered by item ID (`GrantsByKind`). */
function grantsByKind(grants: MockGrants): MockGrantsByKind {
  const ordered = (kind: ItemKind) => [...grants[kind]].sort(byItemId).map((g) => ({ ...g }));
  return {
    speakers: ordered('speakers'),
    rooms: ordered('rooms'),
    speakerGroups: ordered('speakerGroups'),
    libraries: ordered('libraries'),
  };
}

const byId = (a: { readonly id: string }, b: { readonly id: string }) =>
  a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
const byItemId = (a: { readonly itemId: string }, b: { readonly itemId: string }) =>
  a.itemId < b.itemId ? -1 : a.itemId > b.itemId ? 1 : 0;

/** Rights being folded for one item. */
/** A right's source without its flags; the evaluator fills `use` and `manage`. */
type SourceRef = Omit<MockRightSource, 'use' | 'manage'>;

interface Fold {
  use: boolean;
  manage: boolean;
  via: MockRightSource[];
}

export class MockPermissions {
  readonly rooms: MockRoom[];
  readonly speakerGroups: MockSpeakerGroup[];
  readonly userGroups: MockUserGroup[];
  private readonly direct = new Map<string, MockGrants>();
  /** The libraries that exist (id and name); the store wires it to its library list (FEAT-021.7). */
  private libraryItems: () => readonly { readonly id: string; readonly name: string }[] = () => [];

  constructor(
    seed: PermissionsSeed,
    memberships: readonly { readonly userId: string; readonly groupIds: readonly string[] }[],
    private readonly deps: PermissionsDeps,
  ) {
    this.rooms = seed.rooms.map((room) => ({
      id: room.id,
      name: room.name,
      description: room.description ?? null,
      floorId: room.floorId ?? null,
    }));
    this.speakerGroups = seed.speakerGroups.map((group) => ({
      id: group.id,
      name: group.name,
      description: group.description ?? null,
      memberIds: [...(group.memberIds ?? [])],
    }));
    this.userGroups = seed.userGroups.map((group) => ({
      id: group.id,
      name: group.name,
      isDefault: group.isDefault === true,
      memberIds: [],
      grants: grantsFromSeed(group.grants),
    }));
    if (this.userGroups.filter((group) => group.isDefault).length !== 1) {
      throw new RangeError('The mock world needs exactly one default user group.');
    }
    for (const { userId, groupIds } of memberships) {
      for (const groupId of groupIds) {
        const group = this.findUserGroup(groupId);
        if (!group) {
          throw new RangeError(`Account ${userId} names unknown user group ${groupId}.`);
        }
        if (!group.memberIds.includes(userId)) {
          group.memberIds.push(userId);
        }
      }
    }
    for (const [userId, grants] of Object.entries(seed.directGrants)) {
      this.direct.set(userId, grantsFromSeed(grants));
    }
  }

  /** Tells the evaluator which libraries exist (libraries are the fourth grantable kind, ADR 0063). */
  setLibrarySource(source: () => readonly { readonly id: string; readonly name: string }[]): void {
    this.libraryItems = source;
  }

  /* ---------------------------------- lookups ---------------------------------- */

  findRoom(id: string): MockRoom | undefined {
    return this.rooms.find((room) => room.id === id);
  }

  findSpeakerGroup(id: string): MockSpeakerGroup | undefined {
    return this.speakerGroups.find((group) => group.id === id);
  }

  findUserGroup(id: string): MockUserGroup | undefined {
    return this.userGroups.find((group) => group.id === id);
  }

  defaultUserGroup(): MockUserGroup {
    return this.userGroups.find((group) => group.isDefault)!;
  }

  /** The adopted speakers in the room (by `Speaker.roomId`), ordered by ID. */
  roomMemberIds(roomId: string): string[] {
    return this.deps
      .speakers()
      .filter((speaker) => speaker.roomId === roomId)
      .map((speaker) => speaker.id)
      .sort();
  }

  /** The IDs of `ids` that name no existing item of the kind (adopted speakers only). */
  missingItemIds(kind: ItemKind, ids: readonly string[]): string[] {
    const existing = new Set(this.items(kind).map((item) => item.id));
    return ids.filter((id) => !existing.has(id));
  }

  /* -------------------------------- memberships -------------------------------- */

  /** The user groups the user belongs to, ordered by ID. */
  userGroupIdsOf(userId: string): string[] {
    return this.userGroups
      .filter((group) => group.memberIds.includes(userId))
      .map((group) => group.id)
      .sort();
  }

  /** `User.userGroups`: the user's groups as references, ordered by name. */
  userGroupRefsOf(userId: string): MockUserGroupRef[] {
    return this.userGroups
      .filter((group) => group.memberIds.includes(userId))
      .map((group) => ({ id: group.id, name: group.name }))
      .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()) || byId(a, b));
  }

  /** Every new account joins the default group. */
  joinDefaultGroup(userId: string): void {
    const group = this.defaultUserGroup();
    if (!group.memberIds.includes(userId)) {
      group.memberIds.push(userId);
    }
  }

  /** Replaces the members of a user group (replaceUserGroupMembers). */
  setUserGroupMembers(groupId: string, userIds: readonly string[]): void {
    const group = this.findUserGroup(groupId);
    if (!group) {
      throw new RangeError(`No user group ${groupId}`);
    }
    group.memberIds = [...new Set(userIds)];
  }

  /**
   * Makes the user a member of exactly the given groups (test control `setUser`). A group
   * reference the store does not know is added as a group without grants.
   */
  setGroupsOfUser(userId: string, refs: readonly MockUserGroupRef[]): void {
    const wanted = new Set(refs.map((ref) => ref.id));
    for (const ref of refs) {
      if (!this.findUserGroup(ref.id)) {
        this.userGroups.push({
          id: ref.id,
          name: ref.name,
          isDefault: false,
          memberIds: [],
          grants: emptyGrants(),
        });
      }
    }
    for (const group of this.userGroups) {
      const member = group.memberIds.includes(userId);
      if (wanted.has(group.id) && !member) {
        group.memberIds.push(userId);
      } else if (!wanted.has(group.id) && member) {
        group.memberIds = group.memberIds.filter((id) => id !== userId);
      }
    }
  }

  /* ----------------------------------- grants ---------------------------------- */

  /** The user's own grants by kind, each ordered by item ID (`UserRights.direct`). */
  directGrantsOf(userId: string): MockGrantsByKind {
    return grantsByKind(this.direct.get(userId) ?? emptyGrants());
  }

  /** Replaces the user's direct grants of one kind; returns the stored set ordered by item ID. */
  replaceDirectGrants(userId: string, kind: ItemKind, grants: readonly MockGrant[]): MockGrant[] {
    const own = this.direct.get(userId) ?? emptyGrants();
    own[kind] = grants.map((g) => ({ itemId: g.itemId, manage: g.manage }));
    this.direct.set(userId, own);
    return [...own[kind]].sort(byItemId);
  }

  /** A user group's grants by kind, each ordered by item ID (`UserGroupDetail.grants`). */
  userGroupGrantsOf(groupId: string): MockGrantsByKind {
    const group = this.findUserGroup(groupId);
    if (!group) {
      throw new RangeError(`No user group ${groupId}`);
    }
    return grantsByKind(group.grants);
  }

  /** Whether the user group's set holds any grant (A4 `UserGroupHasGrants`). */
  userGroupHasGrants(groupId: string): boolean {
    const group = this.findUserGroup(groupId);
    return group !== undefined && ITEM_KINDS.some((kind) => group.grants[kind].length > 0);
  }

  /** Replaces a user group's grants of one kind; returns the stored set ordered by item ID. */
  replaceUserGroupGrants(groupId: string, kind: ItemKind, grants: readonly MockGrant[]): MockGrant[] {
    const group = this.findUserGroup(groupId);
    if (!group) {
      throw new RangeError(`No user group ${groupId}`);
    }
    group.grants[kind] = grants.map((g) => ({ itemId: g.itemId, manage: g.manage }));
    return [...group.grants[kind]].sort(byItemId);
  }

  /** Adds a user group with an empty permission set and no members (createUserGroup). */
  addUserGroup(id: string, name: string): MockUserGroup {
    const group: MockUserGroup = { id, name, isDefault: false, memberIds: [], grants: emptyGrants() };
    this.userGroups.push(group);
    return group;
  }

  /** Removes a user group with its memberships and grants; the default group cannot go. */
  deleteUserGroup(groupId: string): void {
    const index = this.userGroups.findIndex((group) => group.id === groupId);
    if (index < 0 || this.userGroups[index]!.isDefault) {
      throw new RangeError(`User group ${groupId} is missing or the default group`);
    }
    this.userGroups.splice(index, 1);
  }

  /** The speaker is gone: its grants and speaker-group memberships go with it (cascades). */
  forgetSpeaker(speakerId: string): void {
    this.dropGrantsOn('speakers', speakerId);
    for (const group of this.speakerGroups) {
      group.memberIds = group.memberIds.filter((id) => id !== speakerId);
    }
  }

  /** The account is gone: its direct grants and memberships go with it. */
  forgetUser(userId: string): void {
    this.direct.delete(userId);
    for (const group of this.userGroups) {
      group.memberIds = group.memberIds.filter((id) => id !== userId);
    }
  }

  /** Removes every grant (direct and user-group) on an item. */
  dropGrantsOn(kind: ItemKind, itemId: string): void {
    for (const grants of [...this.direct.values(), ...this.userGroups.map((group) => group.grants)]) {
      grants[kind] = grants[kind].filter((g) => g.itemId !== itemId);
    }
  }

  /* --------------------------------- evaluator --------------------------------- */

  /** `getUserRights`: direct grants and effective rights with provenance. */
  userRights(account: PermissionAccount): MockUserRights {
    const folds = this.evaluate(account);
    const effective = (kind: ItemKind): MockEffectiveRight[] =>
      this.items(kind)
        .filter((item) => folds[kind].has(item.id))
        .sort(byId)
        .map((item) => {
          const fold = folds[kind].get(item.id)!;
          return {
            itemId: item.id,
            name: item.name,
            use: fold.use,
            manage: fold.manage,
            via: fold.via.map((source) => ({ ...source })),
          };
        });
    return {
      userId: account.id,
      isAdmin: account.isAdmin,
      direct: this.directGrantsOf(account.id),
      effective: {
        speakers: effective('speakers'),
        rooms: effective('rooms'),
        speakerGroups: effective('speakerGroups'),
        // Grants only (FR-PERM-010): Use that comes from publication alone is not listed.
        libraries: effective('libraries'),
      },
    };
  }

  /** Effective Use and Manage of the account on one item; none for an unknown item. */
  rightsOn(account: PermissionAccount, kind: ItemKind, itemId: string): { use: boolean; manage: boolean } {
    const fold = this.evaluate(account)[kind].get(itemId);
    return { use: fold?.use ?? false, manage: fold?.manage ?? false };
  }

  /** The standard users with Use on the item, ordered by ID (administrators are added at delivery). */
  useHolders(kind: ItemKind, itemId: string): string[] {
    return this.deps
      .accounts()
      .filter((account) => !account.isAdmin && this.rightsOn(account, kind, itemId).use)
      .map((account) => account.id)
      .sort();
  }

  private items(kind: ItemKind): readonly { readonly id: string; readonly name: string }[] {
    switch (kind) {
      case 'speakers':
        return this.deps.speakers();
      case 'rooms':
        return this.rooms;
      case 'speakerGroups':
        return this.speakerGroups;
      case 'libraries':
        return this.libraryItems();
    }
  }

  /** Folds every source of the account's rights into one entry per existing item. */
  private evaluate(account: PermissionAccount): Record<ItemKind, Map<string, Fold>> {
    const folds: Record<ItemKind, Map<string, Fold>> = {
      speakers: new Map(),
      rooms: new Map(),
      speakerGroups: new Map(),
      libraries: new Map(),
    };
    const exists: Record<ItemKind, Set<string>> = {
      speakers: new Set(this.items('speakers').map((item) => item.id)),
      rooms: new Set(this.items('rooms').map((item) => item.id)),
      speakerGroups: new Set(this.items('speakerGroups').map((item) => item.id)),
      libraries: new Set(this.items('libraries').map((item) => item.id)),
    };
    // Every source gives Use; its Manage is what that source's grants give (D-206).
    const add = (kind: ItemKind, itemId: string, manage: boolean, source: SourceRef) => {
      if (!exists[kind].has(itemId)) {
        return;
      }
      const fold = folds[kind].get(itemId) ?? { use: false, manage: false, via: [] };
      fold.use = true;
      fold.manage ||= manage;
      const known = fold.via.find((v) => v.source === source.source && v.id === source.id);
      if (known) {
        known.manage ||= manage;
      } else {
        fold.via.push({ ...source, use: true, manage });
      }
      folds[kind].set(itemId, fold);
    };

    if (account.isAdmin) {
      for (const kind of ITEM_KINDS) {
        for (const id of exists[kind]) {
          add(kind, id, true, { source: 'administrator' });
        }
      }
    }
    const own = this.direct.get(account.id);
    const groups = this.userGroups.filter((group) => group.memberIds.includes(account.id)).sort(byId);
    // Room and speaker-group Use reaching speakers comes from grants only, never from the flag.
    const usedRooms = new Set<string>();
    const usedSpeakerGroups = new Set<string>();
    const applyGrants = (grants: MockGrants, source: SourceRef) => {
      for (const kind of ITEM_KINDS) {
        for (const grant of grants[kind]) {
          add(kind, grant.itemId, grant.manage, source);
          if (kind === 'rooms' && exists.rooms.has(grant.itemId)) {
            usedRooms.add(grant.itemId);
          }
          if (kind === 'speakerGroups' && exists.speakerGroups.has(grant.itemId)) {
            usedSpeakerGroups.add(grant.itemId);
          }
        }
      }
    };
    if (own) {
      applyGrants(own, { source: 'direct' });
    }
    for (const group of groups) {
      applyGrants(group.grants, { source: 'userGroup', id: group.id });
    }
    for (const roomId of [...usedRooms].sort()) {
      for (const speakerId of this.roomMemberIds(roomId)) {
        add('speakers', speakerId, false, { source: 'room', id: roomId });
      }
    }
    for (const groupId of [...usedSpeakerGroups].sort()) {
      for (const speakerId of [...this.findSpeakerGroup(groupId)!.memberIds].sort()) {
        add('speakers', speakerId, false, { source: 'speakerGroup', id: groupId });
      }
    }
    return folds;
  }
}
