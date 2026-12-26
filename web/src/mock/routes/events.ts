import { http, type HttpHandler } from 'msw';
import { MOCK_FAULT_HEADER, type StreamOpenFault } from '../events';
import { createErrorResponse, guard, type RouteContext } from './common';

function openFaultResponse(fault: StreamOpenFault): Response {
  const seconds = fault.retryAfterSeconds ?? 3;
  const response =
    fault.kind === 'rate_limited' || fault.kind === 'too_many_streams'
      ? createErrorResponse(fault.kind, undefined, undefined, { 'Retry-After': String(seconds) })
      : fault.kind === 'database_unavailable'
        ? createErrorResponse(fault.kind, undefined, { retryAfterSeconds: seconds })
        : createErrorResponse(fault.kind);
  // A marked fault (Q7): the contract may not declare it for streamEvents.
  response.headers.set(MOCK_FAULT_HEADER, fault.kind);
  return response;
}

/**
 * `streamEvents`: `GET /events`, the Server-Sent Events stream of change notifications
 * (CON-APP-002). Order: injected open fault, the shared protected-route checks
 * (`401`), the per-session cap (`429 too_many_streams`), then the stream.
 */
export function createEventRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;
  return [
    http.get(endpoint('/events'), ({ request }) => {
      const hub = store.getEventHub();
      const fault = hub.takeOpenFault();
      if (fault) {
        return openFaultResponse(fault);
      }

      const result = guard(ctx, request);
      if ('response' in result) {
        return result.response;
      }

      const sessionId = result.caller.session.id;
      if (hub.isAtCap(sessionId)) {
        return createErrorResponse('too_many_streams', undefined, undefined, {
          'Retry-After': '5',
        });
      }
      return hub.open(sessionId, request.headers.get('Last-Event-ID'), request.signal);
    }),
  ];
}
