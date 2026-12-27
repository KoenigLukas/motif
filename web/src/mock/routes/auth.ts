import { http, HttpResponse, type HttpHandler } from 'msw';
import { type AccountWithResetCode, codePointLength, type ErrorResponse, type Me, type ResetCodeOnly } from '../../api';
import {
  checkPostAuthFault,
  checkPreAuthFaultOrReadiness,
  createErrorResponse,
  deviceLabelFromUserAgent,
  emptyNoContent,
  guard,
  linkTokenProblems,
  passwordPolicyError,
  passwordPolicyProblems,
  passwordShapeProblems,
  readJsonObject,
  unknownFieldProblems,
  usernameProblems,
  validationFailed,
  type ContractFieldProblem,
  type RouteContext,
} from './common';

function usernameFieldProblems(value: unknown, field: string): ContractFieldProblem[] {
  if (typeof value !== 'string' || value.trim().length === 0) {
    return [{ field, problem: 'required' }];
  }
  return codePointLength(value) > 64 ? [{ field, problem: 'too_long' }] : [];
}

function resetCodeFieldProblems(value: unknown, field: string): ContractFieldProblem[] {
  if (typeof value !== 'string' || value.length === 0) {
    return [{ field, problem: 'required' }];
  }
  return codePointLength(value) > 64 ? [{ field, problem: 'too_long' }] : [];
}

/** login, refreshSession, logout, signup, recoverWithResetCode and recoverWithLink. */
export function createAuthRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  return [
    http.post<never, never, Me | ErrorResponse>(endpoint('/auth/login'), async ({ request }) => {
      const preAuth = checkPreAuthFaultOrReadiness(store, '/auth/login');
      if (preAuth) {
        return preAuth;
      }
      const postAuth = checkPostAuthFault(store, '/auth/login');
      if (postAuth) {
        return postAuth;
      }

      const parsed = await readJsonObject(request);
      if ('response' in parsed) {
        return parsed.response;
      }
      const { body } = parsed;

      const fields: ContractFieldProblem[] = [
        ...unknownFieldProblems(body, ['username', 'password']),
        ...usernameFieldProblems(body.username, '/username'),
        ...passwordShapeProblems(body.password, '/password'),
      ];
      if (fields.length > 0) {
        return validationFailed(fields);
      }

      const world = store.getWorld();
      const username = (body.username as string).trim();
      const password = body.password as string;

      const retryAfter = world.throttleRetryAfter(username);
      if (retryAfter !== null) {
        return createErrorResponse('throttled', undefined, { retryAfterSeconds: retryAfter });
      }

      const account = world.accountByUsername(username);
      if (!account || !world.verifyPassword(account, password)) {
        world.recordFailure(username);
        return createErrorResponse('invalid_credentials');
      }

      world.clearFailures(username);
      store.startSession(
        account.id,
        deviceLabelFromUserAgent(request.headers.get('user-agent')),
      );
      return HttpResponse.json<Me>(world.toMe(account), { status: 200 });
    }),

    http.post<never, never, null | ErrorResponse>(endpoint('/auth/refresh'), () => {
      const preAuth = checkPreAuthFaultOrReadiness(store, '/auth/refresh');
      if (preAuth) {
        return preAuth;
      }
      const { authState, refreshBehavior } = store.getState();
      if (authState === 'unauthenticated') {
        return createErrorResponse('unauthenticated', 'Session has ended.');
      }
      if (refreshBehavior === 'fail_unauthenticated') {
        store.endCurrentSession();
        return createErrorResponse('unauthenticated', 'Refresh credential is no longer valid.');
      }
      const caller = store.resolveCaller();
      if (!caller) {
        store.endCurrentSession();
        return createErrorResponse('unauthenticated', 'Session has ended.');
      }
      const postAuth = checkPostAuthFault(store, '/auth/refresh');
      if (postAuth) {
        return postAuth;
      }
      store.getWorld().touchSession(caller.session.id);
      store.setAuthState('authenticated');
      return emptyNoContent();
    }),

    http.post<never, never, null | ErrorResponse>(endpoint('/auth/logout'), ({ request }) => {
      const { logoutBehavior } = store.getState();
      if (logoutBehavior === 'network_error') {
        return HttpResponse.error();
      }
      const guarded = guard(ctx, request);
      if ('response' in guarded) {
        return guarded.response;
      }
      store.endCurrentSession();
      return emptyNoContent();
    }),

    http.post<never, never, AccountWithResetCode | ErrorResponse>(
      endpoint('/auth/signup'),
      async ({ request }) => {
        const preAuth = checkPreAuthFaultOrReadiness(store, '/auth/signup');
        if (preAuth) {
          return preAuth;
        }
        const postAuth = checkPostAuthFault(store, '/auth/signup');
        if (postAuth) {
          return postAuth;
        }

        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;

        const fields: ContractFieldProblem[] = [
          ...unknownFieldProblems(body, ['token', 'username', 'password']),
          ...linkTokenProblems(body.token, '/token'),
          ...usernameProblems(body.username, '/username'),
          ...passwordShapeProblems(body.password, '/password'),
        ];
        if (fields.length > 0) {
          return validationFailed(fields);
        }

        const world = store.getWorld();
        const invitation = world.invitationByToken(body.token as string);
        if (!invitation || world.invitationState(invitation) !== 'valid') {
          return createErrorResponse('invitation_invalid');
        }

        const policy = passwordPolicyProblems(body.password as string, '/password');
        if (policy.length > 0) {
          return passwordPolicyError(policy);
        }

        if (world.accountByUsername(body.username as string)) {
          return createErrorResponse('username_taken');
        }

        // One transaction: the account exists and the invitation is redeemed, or neither.
        const account = world.createAccount(body.username as string, body.password as string);
        invitation.status = 'redeemed';
        invitation.redeemedBy = account.id;
        store.emitUserChanged(account.id);
        store.emitInvitationChanged(invitation.id);
        return HttpResponse.json<AccountWithResetCode>(
          { user: world.toUser(account, false), resetCode: account.resetCode },
          { status: 201 },
        );
      },
    ),

    http.post<never, never, ResetCodeOnly | ErrorResponse>(
      endpoint('/auth/recover/reset-code'),
      async ({ request }) => {
        const preAuth = checkPreAuthFaultOrReadiness(store, '/auth/recover/reset-code');
        if (preAuth) {
          return preAuth;
        }
        const postAuth = checkPostAuthFault(store, '/auth/recover/reset-code');
        if (postAuth) {
          return postAuth;
        }

        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;

        const fields: ContractFieldProblem[] = [
          ...unknownFieldProblems(body, ['username', 'resetCode', 'newPassword']),
          ...usernameFieldProblems(body.username, '/username'),
          ...resetCodeFieldProblems(body.resetCode, '/resetCode'),
          ...passwordShapeProblems(body.newPassword, '/newPassword'),
        ];
        if (fields.length > 0) {
          return validationFailed(fields);
        }

        const world = store.getWorld();
        const username = (body.username as string).trim();

        // The throttle is shared with sign-in and answers unknown usernames the same way.
        const retryAfter = world.throttleRetryAfter(username);
        if (retryAfter !== null) {
          return createErrorResponse('throttled', undefined, { retryAfterSeconds: retryAfter });
        }

        const account = world.accountByUsername(username);
        if (!account || !world.matchesResetCode(account, body.resetCode as string)) {
          world.recordFailure(username);
          return createErrorResponse(
            'invalid_credentials',
            'The username or reset code is not correct.',
          );
        }

        const policy = passwordPolicyProblems(body.newPassword as string, '/newPassword');
        if (policy.length > 0) {
          return passwordPolicyError(policy);
        }

        world.clearFailures(username);
        account.password = body.newPassword as string;
        world.revokeLinksOf(account.id);
        world.endAllSessions(account.id);
        world.dropDeviceTokens((token) => token.userId === account.id);
        store.reconcileAuth();
        const resetCode = world.rotateResetCode(account);
        return HttpResponse.json<ResetCodeOnly>({ resetCode }, { status: 200 });
      },
    ),

    http.post<never, never, ResetCodeOnly | ErrorResponse>(
      endpoint('/auth/recover/link'),
      async ({ request }) => {
        const preAuth = checkPreAuthFaultOrReadiness(store, '/auth/recover/link');
        if (preAuth) {
          return preAuth;
        }
        const postAuth = checkPostAuthFault(store, '/auth/recover/link');
        if (postAuth) {
          return postAuth;
        }

        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;

        const fields: ContractFieldProblem[] = [
          ...unknownFieldProblems(body, ['token', 'newPassword']),
          ...linkTokenProblems(body.token, '/token'),
          ...passwordShapeProblems(body.newPassword, '/newPassword'),
        ];
        if (fields.length > 0) {
          return validationFailed(fields);
        }

        const world = store.getWorld();
        const link = world.linkByToken(body.token as string);
        if (!link || !world.linkRedeemable(link)) {
          return createErrorResponse('recovery_link_invalid');
        }
        const account = world.accountById(link.userId);
        if (!account) {
          return createErrorResponse('recovery_link_invalid');
        }

        const policy = passwordPolicyProblems(body.newPassword as string, '/newPassword');
        if (policy.length > 0) {
          return passwordPolicyError(policy);
        }

        link.status = 'consumed';
        world.revokeLinksOf(account.id);
        account.password = body.newPassword as string;
        world.endAllSessions(account.id);
        world.dropDeviceTokens((token) => token.userId === account.id);
        store.reconcileAuth();
        const resetCode = world.rotateResetCode(account);
        return HttpResponse.json<ResetCodeOnly>({ resetCode }, { status: 200 });
      },
    ),
  ];
}
