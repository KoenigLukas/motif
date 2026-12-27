import { http, HttpResponse, type HttpHandler } from 'msw';
import type { ErrorResponse, GrantSet, IssuedLink, User, UserRights } from '../../api';
import {
  createErrorResponse,
  delayWithSignal,
  emptyNoContent,
  guard,
  isPlainRecord,
  isUuid,
  readJsonObject,
  unknownFieldProblems,
  validationFailed,
  type Caller,
  type ContractFieldProblem,
  type RouteContext,
} from './common';
import type { ItemKind, MockGrant } from '../permissions';
import type { MockAccount } from '../world';

interface UserGrantParams {
  userId: string;
  itemKind: string;
}

interface UserList {
  items: User[];
}

interface UserParams {
  userId: string;
}

type Lookup =
  | { readonly account: MockAccount }
  | { readonly response: HttpResponse<ErrorResponse> };

/**
 * getUser, getUserRights, replaceUserGrants, deleteUser, setAdministratorStatus, endUserSessions,
 * issueRecoveryLink, listUsers.
 */
export function createUserRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  /** Path ID checks of an administrator operation: malformed is 400, unknown is 404. */
  function findForAdmin(userId: string): Lookup {
    if (!isUuid(userId)) {
      return { response: createErrorResponse('invalid_request') };
    }
    const account = store.getWorld().accountById(userId);
    return account ? { account } : { response: createErrorResponse('not_found') };
  }

  /** self_or_admin: a standard user sees only themselves; any other ID answers not_found. */
  function findForSelfOrAdmin(caller: Caller, userId: string): Lookup {
    if (!isUuid(userId)) {
      return { response: createErrorResponse('invalid_request') };
    }
    if (!caller.account.isAdmin && userId !== caller.account.id) {
      return { response: createErrorResponse('not_found') };
    }
    const account = store.getWorld().accountById(userId);
    return account ? { account } : { response: createErrorResponse('not_found') };
  }

  return [
    http.get<never, never, UserList | ErrorResponse>(endpoint('/users'), async ({ request }) => {
      // The scenario delay (slow-load, `setDelayMs`) applies to this list read, so the loading
      // state of `/admin/users` can be shown and tested.
      const { delayMs } = store.getState();
      if (delayMs > 0) {
        await delayWithSignal(delayMs, request.signal);
      }
      const guarded = guard(ctx, request, { admin: true });
      if ('response' in guarded) {
        return guarded.response;
      }
      const world = store.getWorld();
      const items = [...world.accounts]
        .sort((a, b) => a.username.toLowerCase().localeCompare(b.username.toLowerCase()))
        .map((account) => world.toUser(account, true));
      return HttpResponse.json<UserList>({ items }, { status: 200 });
    }),

    http.get<UserParams, never, User | ErrorResponse>(
      endpoint('/users/:userId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const found = findForSelfOrAdmin(guarded.caller, params.userId);
        if ('response' in found) {
          return found.response;
        }
        return HttpResponse.json<User>(
          store.getWorld().toUser(found.account, guarded.caller.account.isAdmin),
          { status: 200 },
        );
      },
    ),

    http.delete<UserParams, never, null | ErrorResponse>(
      endpoint('/users/:userId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        const found = findForAdmin(params.userId);
        if ('response' in found) {
          return found.response;
        }
        const world = store.getWorld();
        if (found.account.isAdmin && world.adminCount() <= 1) {
          return createErrorResponse('last_administrator');
        }
        store.deleteAccountAndEmit(found.account.id);
        store.reconcileAuth();
        return emptyNoContent();
      },
    ),

    http.put<UserParams, never, User | ErrorResponse>(
      endpoint('/users/:userId/administrator'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.userId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const fields: ContractFieldProblem[] = unknownFieldProblems(body, ['isAdmin']);
        if (typeof body.isAdmin !== 'boolean') {
          fields.push({
            field: '/isAdmin',
            problem: body.isAdmin === undefined ? 'required' : 'invalid_type',
          });
        }
        if (fields.length > 0) {
          return validationFailed(fields);
        }
        const found = findForAdmin(params.userId);
        if ('response' in found) {
          return found.response;
        }
        const world = store.getWorld();
        if (body.isAdmin === false && found.account.isAdmin && world.adminCount() <= 1) {
          return createErrorResponse('last_administrator');
        }
        found.account.isAdmin = body.isAdmin as boolean;
        // Same order as the server: rights first, then the user.
        store.emitRightsChanged(found.account.id);
        store.emitUserChanged(found.account.id);
        return HttpResponse.json<User>(world.toUser(found.account, true), { status: 200 });
      },
    ),

    http.post<UserParams, never, null | ErrorResponse>(
      endpoint('/users/:userId/sessions/end'),
      ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        const found = findForAdmin(params.userId);
        if ('response' in found) {
          return found.response;
        }
        store.getWorld().endAllSessions(found.account.id);
        store.getWorld().dropDeviceTokens((token) => token.userId === found.account.id);
        store.reconcileAuth();
        return emptyNoContent();
      },
    ),

    http.post<UserParams, never, IssuedLink | ErrorResponse>(
      endpoint('/users/:userId/recovery-links'),
      ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        const found = findForAdmin(params.userId);
        if ('response' in found) {
          return found.response;
        }
        if (found.account.isAdmin) {
          return createErrorResponse('administrator_recovery');
        }
        const link = store.getWorld().issueRecoveryLink(found.account.id);
        const origin = new URL(request.url).origin;
        return HttpResponse.json<IssuedLink>(
          {
            link: `${origin}/recover/link#token=${link.token}`,
            expiresAt: new Date(link.expiresAtMs).toISOString().replace(/\.\d{3}Z$/, 'Z'),
          },
          { status: 201 },
        );
      },
    ),

    http.get<UserParams, never, UserRights | ErrorResponse>(
      endpoint('/users/:userId/rights'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const found = findForSelfOrAdmin(guarded.caller, params.userId);
        if ('response' in found) {
          return found.response;
        }
        return HttpResponse.json<UserRights>(store.userRights(found.account), { status: 200 });
      },
    ),

    // replaceUserGrants (admin; FR-PERM-001, FR-PERM-002, A4.5 `replaceGrants`).
    http.put<UserGrantParams, never, GrantSet | ErrorResponse>(
      endpoint('/users/:userId/grants/:itemKind'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        const kind = PATH_KINDS[params.itemKind];
        if (!isUuid(params.userId) || kind === undefined) {
          return createErrorResponse('invalid_request');
        }
        const read = await readJsonObject(request);
        if ('response' in read) {
          return read.response;
        }
        const parsed = parseGrantSet(read.body);
        if ('response' in parsed) {
          return parsed.response;
        }
        const found = findForAdmin(params.userId);
        if ('response' in found) {
          return found.response;
        }
        const missing = new Set(
          store.permissions.missingItemIds(kind, parsed.grants.map((grant) => grant.itemId)),
        );
        const unknown: ContractFieldProblem[] = parsed.grants.flatMap((grant, index) =>
          missing.has(grant.itemId) ? [{ field: `/grants/${index}/itemId`, problem: 'unknown_item' }] : [],
        );
        if (unknown.length > 0) {
          return validationFailed(unknown);
        }
        const userId = found.account.id;
        // Every replacement emits, also when the set is unchanged (A4.5).
        const stored = store.mutateAndEmit(
          () => store.permissions.replaceDirectGrants(userId, kind, parsed.grants),
          { type: 'resource_changed', resourceType: 'rights', resourceId: userId },
          { audience: store.rightsAudience(userId) },
        );
        return HttpResponse.json<GrantSet>({ grants: stored }, { status: 200 });
      },
    ),
  ];
}

/** The path's `itemKind` (contract `ItemKind`) to the store's kind. */
export const PATH_KINDS: Readonly<Record<string, ItemKind | undefined>> = {
  speakers: 'speakers',
  rooms: 'rooms',
  'speaker-groups': 'speakerGroups',
  libraries: 'libraries',
};

/** Schema checks of a `GrantSet` body, then repeated item IDs (`duplicate`, before any lookup). */
export function parseGrantSet(
  body: Record<string, unknown>,
): { readonly grants: MockGrant[] } | { readonly response: HttpResponse<ErrorResponse> } {
  const problems = unknownFieldProblems(body, ['grants']);
  if (!('grants' in body)) {
    problems.push({ field: '/grants', problem: 'required' });
  } else if (!Array.isArray(body.grants)) {
    problems.push({ field: '/grants', problem: 'invalid_type' });
  } else {
    body.grants.forEach((grant: unknown, index) => {
      const at = `/grants/${index}`;
      if (!isPlainRecord(grant)) {
        problems.push({ field: at, problem: 'invalid_type' });
        return;
      }
      problems.push(
        ...unknownFieldProblems(grant, ['itemId', 'manage']).map((p) => ({ ...p, field: `${at}${p.field}` })),
      );
      if (!('itemId' in grant)) {
        problems.push({ field: `${at}/itemId`, problem: 'required' });
      } else if (typeof grant.itemId !== 'string' || !isUuid(grant.itemId)) {
        problems.push({ field: `${at}/itemId`, problem: 'invalid_format' });
      }
      if (!('manage' in grant)) {
        problems.push({ field: `${at}/manage`, problem: 'required' });
      } else if (typeof grant.manage !== 'boolean') {
        problems.push({ field: `${at}/manage`, problem: 'invalid_type' });
      }
    });
  }
  if (problems.length > 0) {
    return { response: validationFailed(problems) };
  }
  const grants = (body.grants as { itemId: string; manage: boolean }[]).map((grant) => ({
    itemId: grant.itemId,
    manage: grant.manage,
  }));
  const seen = new Set<string>();
  const duplicates: ContractFieldProblem[] = [];
  grants.forEach((grant, index) => {
    if (seen.has(grant.itemId)) {
      duplicates.push({ field: `/grants/${index}/itemId`, problem: 'duplicate' });
    }
    seen.add(grant.itemId);
  });
  return duplicates.length > 0 ? { response: validationFailed(duplicates) } : { grants };
}
