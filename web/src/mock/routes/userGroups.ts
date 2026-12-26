import { http, HttpResponse, type HttpHandler } from 'msw';
import type { ErrorResponse, GrantSet, UserGroup, UserGroupDetail } from '../../api';
import { newId } from '../ids';
import type { MockUserGroup } from '../permissions';
import {
  byName,
  createErrorResponse,
  emptyNoContent,
  type ContractFieldProblem,
  guard,
  isUuid,
  nameDescriptionProblems,
  nameShapeProblems,
  readJsonObject,
  type RouteContext,
  unknownFieldProblems,
  validationFailed,
} from './common';
import { parseGrantSet, PATH_KINDS } from './users';

interface UserGroupParams {
  userGroupId: string;
}

interface UserGroupGrantParams {
  userGroupId: string;
  itemKind: string;
}

type FoundUserGroup = { readonly group: MockUserGroup } | { readonly response: HttpResponse<ErrorResponse> };

/**
 * listUserGroups, createUserGroup, getUserGroup, renameUserGroup, deleteUserGroup,
 * replaceUserGroupMembers, replaceUserGroupGrants: the user-group operations of A4
 * (server/docs/internals.md, "User administration and account deletion", "User groups", and
 * "Grants and effective rights"), against the mock store. Every operation is rule `admin`
 * (standard user `403`). Check order as the server: path ID, body, then the group (`404`), then
 * conflicts and unknown references.
 */
export function createUserGroupRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  function summaryOf(group: MockUserGroup): UserGroup {
    return {
      id: group.id,
      name: group.name,
      isDefault: group.isDefault,
      memberCount: group.memberIds.length,
    };
  }

  /** The detail: members ordered by username (then ID), grants by kind ordered by item ID. */
  function detailOf(group: MockUserGroup): UserGroupDetail {
    const world = store.getWorld();
    const members = group.memberIds
      .flatMap((id) => {
        const account = world.accountById(id);
        return account ? [{ id: account.id, username: account.username }] : [];
      })
      .sort(
        (a, b) =>
          a.username.toLowerCase().localeCompare(b.username.toLowerCase()) || (a.id < b.id ? -1 : 1),
      );
    return {
      ...summaryOf(group),
      members,
      grants: store.permissions.userGroupGrantsOf(group.id),
    };
  }

  function find(groupId: string): FoundUserGroup {
    const group = store.permissions.findUserGroup(groupId);
    return group ? { group } : { response: createErrorResponse('not_found') };
  }

  function nameTaken(name: string, exceptId?: string): boolean {
    return store.userGroups.some(
      (other) => other.id !== exceptId && other.name.toLowerCase() === name.toLowerCase(),
    );
  }

  function nameTakenResponse(name: string): HttpResponse<ErrorResponse> {
    return createErrorResponse('name_taken', `A user group called "${name}" already exists.`);
  }

  /** `UserGroupCreate` (DR-PERM-003): only `name`, trimmed, 1 to 100 characters. */
  function readName(
    body: Record<string, unknown>,
  ): { readonly name: string } | { readonly response: HttpResponse<ErrorResponse> } {
    const problems: ContractFieldProblem[] = unknownFieldProblems(body, ['name']);
    problems.push(...nameShapeProblems(body, true));
    const checked = nameDescriptionProblems(body, { nameMax: 100 });
    problems.push(...checked.problems);
    return problems.length > 0 ? { response: validationFailed(problems) } : { name: checked.name ?? '' };
  }

  /** The `userIds` of replaceUserGroupMembers: schema problems, then repeats (`duplicate`). */
  function readUserIds(
    body: Record<string, unknown>,
  ): { readonly userIds: string[] } | { readonly response: HttpResponse<ErrorResponse> } {
    const problems: ContractFieldProblem[] = unknownFieldProblems(body, ['userIds']);
    const value = body.userIds;
    if (!('userIds' in body) || value === null) {
      problems.push({ field: '/userIds', problem: 'required' });
    } else if (!Array.isArray(value)) {
      problems.push({ field: '/userIds', problem: 'invalid_type' });
    } else {
      value.forEach((item: unknown, index) => {
        if (typeof item !== 'string') {
          problems.push({ field: `/userIds/${index}`, problem: 'invalid_type' });
        } else if (!isUuid(item)) {
          problems.push({ field: `/userIds/${index}`, problem: 'invalid_format' });
        }
      });
    }
    if (problems.length > 0) {
      return { response: validationFailed(problems) };
    }
    const userIds = value as string[];
    const duplicates: ContractFieldProblem[] = [];
    userIds.forEach((id, index) => {
      if (userIds.indexOf(id) !== index) {
        duplicates.push({ field: `/userIds/${index}`, problem: 'duplicate' });
      }
    });
    return duplicates.length > 0 ? { response: validationFailed(duplicates) } : { userIds };
  }

  return [
    http.get<never, never, { items: UserGroup[] } | ErrorResponse>(
      endpoint('/user-groups'),
      ({ request }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        const items = [...store.userGroups].sort(byName).map(summaryOf);
        return HttpResponse.json({ items }, { status: 200 });
      },
    ),

    http.post<never, never, UserGroup | ErrorResponse>(
      endpoint('/user-groups'),
      async ({ request }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const read = readName(parsed.body);
        if ('response' in read) {
          return read.response;
        }
        if (nameTaken(read.name)) {
          return nameTakenResponse(read.name);
        }
        // An empty permission set and no members (FR-PERM-008, DR-PERM-003).
        const group = store.mutateAndEmit(
          () => store.permissions.addUserGroup(newId(store.getWorld().now()), read.name),
          [],
        );
        store.emitUserGroupChanged(group.id);
        const location = `${new URL(request.url).pathname}/${group.id}`;
        return HttpResponse.json(summaryOf(group), { status: 201, headers: { Location: location } });
      },
    ),

    http.get<UserGroupParams, never, UserGroupDetail | ErrorResponse>(
      endpoint('/user-groups/:userGroupId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.userGroupId)) {
          return createErrorResponse('invalid_request');
        }
        const found = find(params.userGroupId);
        if ('response' in found) {
          return found.response;
        }
        return HttpResponse.json(detailOf(found.group), { status: 200 });
      },
    ),

    // renameUserGroup: the default group can be renamed too (FR-PERM-009).
    http.patch<UserGroupParams, never, UserGroup | ErrorResponse>(
      endpoint('/user-groups/:userGroupId'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.userGroupId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const read = readName(parsed.body);
        if ('response' in read) {
          return read.response;
        }
        const found = find(params.userGroupId);
        if ('response' in found) {
          return found.response;
        }
        const { group } = found;
        if (nameTaken(read.name, group.id)) {
          return nameTakenResponse(read.name);
        }
        store.mutateAndEmit(() => {
          group.name = read.name;
        }, []);
        // The administrators re-read the group; every member's `userGroups` changed.
        store.emitUserGroupChanged(group.id);
        for (const id of [...group.memberIds].sort()) {
          store.emitUserChanged(id);
        }
        return HttpResponse.json(summaryOf(group), { status: 200 });
      },
    ),

    http.delete<UserGroupParams, never, null | ErrorResponse>(
      endpoint('/user-groups/:userGroupId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.userGroupId)) {
          return createErrorResponse('invalid_request');
        }
        const found = find(params.userGroupId);
        if ('response' in found) {
          return found.response;
        }
        if (found.group.isDefault) {
          return createErrorResponse(
            'default_group_protected',
            'The default user group cannot be deleted.',
          );
        }
        store.deleteUserGroupAndEmit(found.group.id);
        return emptyNoContent();
      },
    ),

    // replaceUserGroupMembers (FR-PERM-008): the stored membership equals the submitted set.
    http.put<UserGroupParams, never, UserGroupDetail | ErrorResponse>(
      endpoint('/user-groups/:userGroupId/members'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.userGroupId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const read = readUserIds(parsed.body);
        if ('response' in read) {
          return read.response;
        }
        const found = find(params.userGroupId);
        if ('response' in found) {
          return found.response;
        }
        const { group } = found;
        const world = store.getWorld();
        if (read.userIds.some((id) => world.accountById(id) === undefined)) {
          // Nothing changes; the server names the list, not the entry.
          return createErrorResponse('validation_failed', 'Some user IDs do not belong to an account.', {
            fields: [{ field: '/userIds', problem: 'unknown_user' }],
          });
        }
        const removed = group.memberIds.filter((id) => !read.userIds.includes(id)).sort();
        const added = read.userIds.filter((id) => !group.memberIds.includes(id)).sort();
        store.mutateAndEmit(
          () => store.permissions.setUserGroupMembers(group.id, read.userIds),
          [],
        );
        store.emitUserGroupChanged(group.id);
        const changed = [...removed, ...added];
        for (const id of changed) {
          store.emitUserChanged(id);
        }
        // Rights move only when the group's set holds a grant (A4 `UserGroupHasGrants`).
        if (store.permissions.userGroupHasGrants(group.id)) {
          for (const id of changed) {
            store.emitRightsChanged(id);
          }
        }
        return HttpResponse.json(detailOf(group), { status: 200 });
      },
    ),

    // replaceUserGroupGrants: same semantics as replaceUserGrants (FR-PERM-002, A4.5 `replaceGrants`).
    http.put<UserGroupGrantParams, never, GrantSet | ErrorResponse>(
      endpoint('/user-groups/:userGroupId/grants/:itemKind'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        const kind = PATH_KINDS[params.itemKind];
        if (!isUuid(params.userGroupId) || kind === undefined) {
          return createErrorResponse('invalid_request');
        }
        const parsedBody = await readJsonObject(request);
        if ('response' in parsedBody) {
          return parsedBody.response;
        }
        const parsed = parseGrantSet(parsedBody.body);
        if ('response' in parsed) {
          return parsed.response;
        }
        const found = find(params.userGroupId);
        if ('response' in found) {
          return found.response;
        }
        const { group } = found;
        const missing = new Set(
          store.permissions.missingItemIds(kind, parsed.grants.map((grant) => grant.itemId)),
        );
        const unknown: ContractFieldProblem[] = parsed.grants.flatMap((grant, index) =>
          missing.has(grant.itemId) ? [{ field: `/grants/${index}/itemId`, problem: 'unknown_item' }] : [],
        );
        if (unknown.length > 0) {
          return validationFailed(unknown);
        }
        // Every replacement emits, also when the set is unchanged (A4.5): the administrators'
        // `userGroup` event first, then one `rights` event per member.
        const stored = store.mutateAndEmit(
          () => store.permissions.replaceUserGroupGrants(group.id, kind, parsed.grants),
          [],
        );
        store.emitUserGroupChanged(group.id);
        for (const id of [...group.memberIds].sort()) {
          store.emitRightsChanged(id);
        }
        return HttpResponse.json<GrantSet>({ grants: stored }, { status: 200 });
      },
    ),
  ];
}
