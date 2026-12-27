import { http, HttpResponse, type HttpHandler } from 'msw';
import type { AuthSession, ErrorResponse, Me, RememberedPhone, Schemas } from '../../api';
import { toIso } from '../ids';
import { MOCK_AVATARS } from '../world';
import {
  createErrorResponse,
  emptyNoContent,
  guard,
  isUuid,
  passwordPolicyError,
  passwordPolicyProblems,
  passwordShapeProblems,
  readJsonObject,
  unknownFieldProblems,
  validationFailed,
  type ContractFieldProblem,
  type RouteContext,
} from './common';

interface AuthSessionList {
  items: AuthSession[];
}
interface PhoneList {
  items: RememberedPhone[];
}
interface DeviceTokenList {
  items: Schemas['DeviceToken'][];
}
interface AvatarList {
  items: { key: string; label: string }[];
}

const AVATAR_KEY_PATTERN = /^[a-z0-9-]{1,32}$/;

/** getMe, updateMe, listMySessions, endMySession, endMyOtherSessions, listMyDeviceTokens, revokeMyDeviceToken,
 * listAvatars, changeMyPassword, deleteMyAccount. */
export function createMeRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  return [
    http.get<never, never, Me | ErrorResponse>(endpoint('/me'), ({ request }) => {
      const guarded = guard(ctx, request);
      if ('response' in guarded) {
        return guarded.response;
      }
      return HttpResponse.json<Me>(store.getWorld().toMe(guarded.caller.account), { status: 200 });
    }),

    http.patch<never, never, Me | ErrorResponse>(endpoint('/me'), async ({ request }) => {
      const guarded = guard(ctx, request);
      if ('response' in guarded) {
        return guarded.response;
      }
      const parsed = await readJsonObject(request);
      if ('response' in parsed) {
        return parsed.response;
      }
      const { body } = parsed;

      const fields: ContractFieldProblem[] = unknownFieldProblems(body, ['avatar']);
      if (!('avatar' in body)) {
        fields.push({ field: '/avatar', problem: 'required' });
      } else if (body.avatar !== null) {
        if (typeof body.avatar !== 'string') {
          fields.push({ field: '/avatar', problem: 'invalid_type' });
        } else if (!AVATAR_KEY_PATTERN.test(body.avatar)) {
          fields.push({ field: '/avatar', problem: 'invalid_format' });
        } else if (!MOCK_AVATARS.some((avatar) => avatar.key === body.avatar)) {
          fields.push({ field: '/avatar', problem: 'unknown_avatar' });
        }
      }
      if (fields.length > 0) {
        return validationFailed(fields);
      }

      guarded.caller.account.avatar = body.avatar as string | null;
      store.emitUserChanged(guarded.caller.account.id);
      return HttpResponse.json<Me>(store.getWorld().toMe(guarded.caller.account), { status: 200 });
    }),

    http.get<never, never, AuthSessionList | ErrorResponse>(
      endpoint('/me/sessions'),
      ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const world = store.getWorld();
        const items = world
          .sessionsOf(guarded.caller.account.id)
          .map((session) => world.toAuthSession(session));
        return HttpResponse.json<AuthSessionList>({ items }, { status: 200 });
      },
    ),

    http.post<{ authSessionId: string }, never, null | ErrorResponse>(
      endpoint('/me/sessions/:authSessionId/end'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { authSessionId } = params;
        if (!isUuid(authSessionId)) {
          return createErrorResponse('invalid_request');
        }
        // A session of another user and an unknown one are indistinguishable (FR-AUTH-016).
        const world = store.getWorld();
        const session = world.sessionById(authSessionId);
        if (!session || session.userId !== guarded.caller.account.id) {
          return createErrorResponse('not_found');
        }
        if (session.id === guarded.caller.session.id) {
          store.endCurrentSession();
        } else {
          world.endSession(session.id);
        }
        return emptyNoContent();
      },
    ),

    http.post<never, never, null | ErrorResponse>(
      endpoint('/me/sessions/end-others'),
      ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        store
          .getWorld()
          .endAllSessions(guarded.caller.account.id, guarded.caller.session.id);
        return emptyNoContent();
      },
    ),

    http.get<never, never, PhoneList | ErrorResponse>(
      endpoint('/me/bluetooth-phones'),
      ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { account } = guarded.caller;
        const items = store
          .getWorld()
          .phonesOf(account.id)
          .map((phone): RememberedPhone => {
            const speaker = store.findSpeaker(phone.speakerId);
            return {
              id: phone.id,
              name: phone.name,
              speaker:
                speaker && store.rightsOnSpeaker(account, speaker.id).use
                  ? { id: speaker.id, name: speaker.name, online: speaker.online }
                  : null,
              pairedAt: toIso(phone.pairedAtMs),
              lastUsedAt: toIso(phone.lastUsedAtMs),
            };
          });
        return HttpResponse.json<PhoneList>({ items }, { status: 200 });
      },
    ),

    http.delete<{ phoneId: string }, never, null | ErrorResponse>(
      endpoint('/me/bluetooth-phones/:phoneId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { phoneId } = params;
        if (!isUuid(phoneId)) {
          return createErrorResponse('invalid_request');
        }
        // A phone of another user and an unknown one are indistinguishable (FR-AUDIO-024).
        const world = store.getWorld();
        if (!world.phonesOf(guarded.caller.account.id).some((phone) => phone.id === phoneId)) {
          return createErrorResponse('not_found');
        }
        world.dropPhones((phone) => phone.id === phoneId);
        return emptyNoContent();
      },
    ),

    http.get<never, never, DeviceTokenList | ErrorResponse>(
      endpoint('/me/device-tokens'),
      ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const items = store
          .getWorld()
          .deviceTokensOf(guarded.caller.account.id)
          .map((token): Schemas['DeviceToken'] => ({
            id: token.id,
            name: token.name,
            createdAt: toIso(token.createdAtMs),
            lastUsedAt: toIso(token.lastUsedAtMs),
          }));
        return HttpResponse.json<DeviceTokenList>({ items }, { status: 200 });
      },
    ),

    http.delete<{ deviceTokenId: string }, never, null | ErrorResponse>(
      endpoint('/me/device-tokens/:deviceTokenId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { deviceTokenId } = params;
        if (!isUuid(deviceTokenId)) {
          return createErrorResponse('invalid_request');
        }
        // A token of another user and an unknown one are indistinguishable (FR-AUTH-017).
        const world = store.getWorld();
        if (!world.deviceTokensOf(guarded.caller.account.id).some((token) => token.id === deviceTokenId)) {
          return createErrorResponse('not_found');
        }
        world.dropDeviceTokens((token) => token.id === deviceTokenId);
        return emptyNoContent();
      },
    ),

    http.get<never, never, AvatarList | ErrorResponse>(endpoint('/avatars'), ({ request }) => {
      const guarded = guard(ctx, request);
      if ('response' in guarded) {
        return guarded.response;
      }
      return HttpResponse.json<AvatarList>(
        { items: MOCK_AVATARS.map((avatar) => ({ ...avatar })) },
        { status: 200 },
      );
    }),

    http.post<never, never, null | ErrorResponse>(
      endpoint('/me/password'),
      async ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;

        const fields: ContractFieldProblem[] = [
          ...unknownFieldProblems(body, ['currentPassword', 'newPassword']),
          ...passwordShapeProblems(body.currentPassword, '/currentPassword'),
          ...passwordShapeProblems(body.newPassword, '/newPassword'),
        ];
        if (fields.length > 0) {
          return validationFailed(fields);
        }

        const world = store.getWorld();
        const { account, session } = guarded.caller;
        // Server order: policy, then the shared throttle, then the password check (NFR-AUTH-005).
        const policy = passwordPolicyProblems(body.newPassword as string, '/newPassword');
        if (policy.length > 0) {
          return passwordPolicyError(policy);
        }
        const retryAfter = world.throttleRetryAfter(account.username);
        if (retryAfter !== null) {
          return createErrorResponse('throttled', undefined, { retryAfterSeconds: retryAfter });
        }
        if (!world.verifyPassword(account, body.currentPassword as string)) {
          world.recordFailure(account.username);
          return createErrorResponse('wrong_password');
        }

        world.clearFailures(account.username);
        account.password = body.newPassword as string;
        world.endAllSessions(account.id, session.id);
        return emptyNoContent();
      },
    ),

    http.post<never, never, null | ErrorResponse>(
      endpoint('/me/delete'),
      async ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;

        const fields: ContractFieldProblem[] = [
          ...unknownFieldProblems(body, ['currentPassword']),
          ...passwordShapeProblems(body.currentPassword, '/currentPassword'),
        ];
        if (fields.length > 0) {
          return validationFailed(fields);
        }

        const world = store.getWorld();
        const { account } = guarded.caller;
        if (account.isAdmin) {
          return createErrorResponse('administrator_self_delete');
        }
        const retryAfter = world.throttleRetryAfter(account.username);
        if (retryAfter !== null) {
          return createErrorResponse('throttled', undefined, { retryAfterSeconds: retryAfter });
        }
        if (!world.verifyPassword(account, body.currentPassword as string)) {
          world.recordFailure(account.username);
          return createErrorResponse('wrong_password');
        }

        world.clearFailures(account.username);
        store.deleteAccountAndEmit(account.id);
        store.endCurrentSession();
        return emptyNoContent();
      },
    ),
  ];
}
