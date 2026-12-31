import { http, HttpResponse, type HttpHandler } from 'msw';
import type {
  ErrorResponse,
  PendingSpeakerList,
  Readiness,
} from '../api';
import { findContractOperationId, validateContractRequest } from './contractValidator';
import { createAuthRoutes } from './routes/auth';
import { createEventRoutes } from './routes/events';
import { createFloorRoutes } from './routes/floors';
import {
  checkAuth,
  checkPostAuthFault,
  checkPreAuthFaultOrReadiness,
  createErrorResponse,
  faultToResponse,
  type RouteContext,
} from './routes/common';
import { createInvitationRoutes } from './routes/invitations';
import { createLibraryRoutes } from './routes/libraries';
import { createLibraryCoverRoutes } from './routes/libraryCovers';
import { createLibraryFileRoutes } from './routes/libraryFiles';
import { createMeRoutes } from './routes/me';
import { createMusicRoutes } from './routes/music';
import { createPlaybackRoutes } from './routes/playback';
import { createQueueRoutes } from './routes/queue';
import { createRoomPlanRoutes } from './routes/roomPlan';
import { createRoomRoutes } from './routes/rooms';
import { createSpeakerGroupRoutes } from './routes/speakerGroups';
import { createSpeakerRoutes } from './routes/speakers';
import { createMonitoringRoutes } from './routes/monitoring';
import { createSpotifyRoutes } from './routes/spotify';
import { createUserGroupRoutes } from './routes/userGroups';
import { createUserRoutes } from './routes/users';
import type { MockStore } from './store';

export interface MockHandlersOptions {
  readonly baseUrl?: string;
  /**
   * Checks the body of every request against the contract (`requestBody` of the operation) before
   * the route runs; a body that does not match answers `500` naming the problem. Only the test
   * server (`createMockServer`) switches it on: the mock that runs in the browser never turns the
   * web app's own request into a 500. A function decides per request, so the test server can let
   * a test opt out (`allowInvalidRequests`, `uncheckedRequests.ts`).
   */
  readonly checkRequests?: boolean | (() => boolean);
}

/** Validates the body of a request against the contract; the `500` answer when it does not match, else undefined. */
async function checkRequestAgainstContract(
  request: Request,
  operationId: string,
): Promise<HttpResponse<ErrorResponse> | undefined> {
  const contentType = request.headers.get('Content-Type');
  const mediaType = (contentType ?? '').split(';', 1)[0]?.trim().toLowerCase();
  let body: unknown;
  if (request.body !== null) {
    const copy = request.clone();
    if (mediaType === 'application/json') {
      const text = await copy.text();
      try {
        body = text === '' ? undefined : JSON.parse(text);
      } catch {
        return requestCheckFailure(operationId, ['The request body is not valid JSON']);
      }
    } else {
      const bytes = new Uint8Array(await copy.arrayBuffer());
      body = bytes.length === 0 && contentType === null ? undefined : bytes;
    }
  }
  const result = validateContractRequest({ operationId, contentType, body });
  return result.valid ? undefined : requestCheckFailure(operationId, result.errors);
}

function requestCheckFailure(operationId: string, errors: readonly string[]): HttpResponse<ErrorResponse> {
  return HttpResponse.json<ErrorResponse>(
    {
      error: {
        code: 'internal_error',
        message: `Mock request check: the request of "${operationId}" does not match the contract: ${errors.join('; ')}`,
      },
    },
    { status: 500 },
  );
}

const DEFAULT_API_BASE_PATH = '/api/v1';

function resolveMockApiBaseUrl(explicitBaseUrl?: string): string {
  const raw = explicitBaseUrl ?? DEFAULT_API_BASE_PATH;
  const trimmed = raw === '/' ? '' : raw.replace(/\/+$/, '');
  if (trimmed.startsWith('http://') || trimmed.startsWith('https://')) {
    return trimmed;
  }
  const hasValidLocation =
    typeof globalThis.location?.origin === 'string' && globalThis.location.origin !== 'null';
  if (hasValidLocation) {
    return trimmed;
  }
  return `http://localhost${trimmed.startsWith('/') ? trimmed : `/${trimmed}`}`;
}

function buildRouteContext(store: MockStore, baseUrl: string): RouteContext {
  const prefix = new URL(baseUrl, 'http://localhost').pathname.replace(/\/+$/, '');
  return {
    store,
    endpoint: (path: string) => `${baseUrl}${path}`,
    faultPath: (request: Request) => {
      const { pathname } = new URL(request.url);
      const below = prefix !== '' && pathname.startsWith(prefix) ? pathname.slice(prefix.length) : pathname;
      return below === '' ? '/' : below;
    },
  };
}

/**
 * Builds the MSW HTTP request handlers for the App API operations of C0 and C1 backed by store.
 * Every response body is typed from web/src/api/generated/app-api.ts, and the tests check every
 * answer against the contract (app-api.yaml and common.yaml).
 *
 * Faults (`MockStore.setFault`) are keyed by the request path below the API prefix, for example
 * `/users/<id>`, or `*` for every protected route.
 */
export function createMockHandlers(
  store: MockStore,
  options?: MockHandlersOptions,
): HttpHandler[] {
  const baseUrl = resolveMockApiBaseUrl(options?.baseUrl);
  const ctx = buildRouteContext(store, baseUrl);
  const { endpoint } = ctx;

  return [
    // Observation only: logs every App API request (operationId, time) and falls through.
    http.all(endpoint('/*'), async ({ request }) => {
      const path = ctx.faultPath(request);
      const operationId = findContractOperationId(request.method, path);
      if (operationId !== null) {
        store.getEventHub().logRequest({ operationId, method: request.method, path });
        const check = options?.checkRequests;
        if (check === true || (typeof check === 'function' && check())) {
          return checkRequestAgainstContract(request, operationId);
        }
      }
    }),

    http.get<never, never, Readiness | ErrorResponse>(endpoint('/health/ready'), () => {
      const fault = store.consumeFault('/health/ready');
      if (fault) {
        return faultToResponse(fault);
      }
      const { ready } = store.getState();
      if (!ready) {
        const body: Readiness = { ready: false, database: 'unreachable' };
        return HttpResponse.json<Readiness>(body, { status: 503 });
      }
      const body: Readiness = { ready: true, database: 'reachable' };
      return HttpResponse.json<Readiness>(body, { status: 200 });
    }),

    ...createAuthRoutes(ctx),
    ...createMeRoutes(ctx),
    ...createUserRoutes(ctx),
    ...createUserGroupRoutes(ctx),
    ...createInvitationRoutes(ctx),
    ...createSpeakerRoutes(ctx),
    ...createRoomRoutes(ctx),
    ...createFloorRoutes(ctx),
    ...createRoomPlanRoutes(ctx),
    ...createMonitoringRoutes(ctx),
    ...createSpotifyRoutes(ctx),
    ...createSpeakerGroupRoutes(ctx),
    ...createPlaybackRoutes(ctx),
    ...createQueueRoutes(ctx),
    ...createLibraryRoutes(ctx),
    ...createLibraryFileRoutes(ctx),
    ...createLibraryCoverRoutes(ctx),
    ...createMusicRoutes(ctx),
    ...createEventRoutes(ctx),

    http.get<never, never, PendingSpeakerList | ErrorResponse>(
      endpoint('/pending-speakers'),
      () => {
        const preAuth = checkPreAuthFaultOrReadiness(store, '/pending-speakers');
        if (preAuth) {
          return preAuth;
        }
        const authError = checkAuth(store);
        if (authError) {
          return authError;
        }
        const caller = store.resolveCaller();
        if (!caller) {
          store.setAuthState('unauthenticated');
          return createErrorResponse('unauthenticated');
        }
        if (!caller.account.isAdmin) {
          return createErrorResponse('forbidden');
        }
        const postAuth = checkPostAuthFault(store, '/pending-speakers');
        if (postAuth) {
          return postAuth;
        }

        const body: PendingSpeakerList = {
          items: store.listPendingSpeakers(),
          serverControlFingerprint: store.getState().serverControlFingerprint,
        };
        return HttpResponse.json<PendingSpeakerList>(body, { status: 200 });
      },
    ),

    // Last position: the logger above matches every App API request in MSW's eyes, so an
    // operation without a mock route would pass silently. Report it instead.
    http.all(endpoint('/*'), ({ request }) => {
      const message = `[motif-mock] No mock route for ${request.method} ${new URL(request.url).pathname}`;
      console.warn(message);
      return HttpResponse.json({ error: { code: 'internal_error', message } }, { status: 501 });
    }),
  ];
}
