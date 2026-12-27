import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components, ErrorResponse, Invitation, IssuedLink } from '../../api';
import { createErrorResponse, guard, isUuid, type RouteContext, validationFailed } from './common';

type InvitationCreate = components['schemas']['InvitationCreate'];

interface InvitationList {
  items: Invitation[];
}

/** listInvitations, createInvitation, revokeInvitation (all administrator-only). */
export function createInvitationRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  return [
    http.get<never, never, InvitationList | ErrorResponse>(
      endpoint('/invitations'),
      ({ request }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        const world = store.getWorld();
        const items = world.listInvitations().map((invitation) => world.toInvitation(invitation));
        return HttpResponse.json<InvitationList>({ items }, { status: 200 });
      },
    ),

    http.post<never, never, (Invitation & IssuedLink) | ErrorResponse>(
      endpoint('/invitations'),
      async ({ request }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        // The body is optional (2.0.0).
        const text = await request.text();
        const sent = text === '' ? undefined : (JSON.parse(text) as InvitationCreate).note?.trim();
        if (sent === '') return validationFailed([{ field: '/note', problem: 'required' }]);
        const world = store.getWorld();
        const invitation = world.createInvitation(guarded.caller.account.id, sent);
        store.emitInvitationChanged(invitation.id);
        const origin = new URL(request.url).origin;
        const view = world.toInvitation(invitation);
        return HttpResponse.json<Invitation & IssuedLink>(
          { ...view, link: `${origin}/signup#token=${invitation.token}`, expiresAt: view.expiresAt },
          { status: 201 },
        );
      },
    ),

    http.post<{ invitationId: string }, never, Invitation | ErrorResponse>(
      endpoint('/invitations/:invitationId/revoke'),
      ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.invitationId)) {
          return createErrorResponse('invalid_request');
        }
        const world = store.getWorld();
        const invitation = world.invitationById(params.invitationId);
        if (!invitation) {
          return createErrorResponse('not_found');
        }
        const state = world.invitationState(invitation);
        if (state === 'valid') {
          invitation.status = 'revoked';
          store.emitInvitationChanged(invitation.id);
        } else if (state !== 'revoked') {
          // A redeemed or expired invitation can no longer be revoked.
          return createErrorResponse(
            'invitation_invalid',
            'This invitation can no longer be revoked.',
          );
        }
        return HttpResponse.json<Invitation>(world.toInvitation(invitation), { status: 200 });
      },
    ),
  ];
}
