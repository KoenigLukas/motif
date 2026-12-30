import createClient, { removeTrailingSlash, type Client, type Middleware } from 'openapi-fetch';
import { API_BASE_PATH } from './base';
import type { paths } from './generated/app-api';
import { aloneAmongTabs, isRenewedSince, noteRenewal } from './renewal';
import { noteReceived } from './receivedAt';
import type { Me, Readiness } from './schemas';
import {
  normalizeHttpError,
  normalizeNetworkError,
  type NormalizedApiError,
} from '../errors/catalogue';

export type PlaybackSessionList =
  paths['/playback/sessions']['get']['responses']['200']['content']['application/json'];
export type PendingSpeakerList =
  paths['/pending-speakers']['get']['responses']['200']['content']['application/json'];

export type SessionEndReason = 'unauthenticated' | 'refresh_failed';

/** Configuration options for createMotifApiClient. */
export interface MotifApiClientOptions {
  readonly baseUrl?: string;
  readonly fetch?: (input: Request) => Promise<Response>;
  readonly onSessionEnded?: (reason: SessionEndReason) => void;
  readonly onDatabaseUnavailable?: (retryAfterSeconds?: number) => void;
  readonly onForbidden?: (operationPath: string) => void;
}

/** Optional per-call controls for typed operation wrappers. */
export interface ApiCallOptions {
  readonly signal?: AbortSignal;
}

/** Options of streamEvents (CON-APP-002). */
export interface StreamEventsOptions {
  /** Sent as the Last-Event-ID request header only when set (a first open sends none). */
  readonly lastEventId?: string;
  readonly signal?: AbortSignal;
  /**
   * Called when the stream request was answered `401 access_expired` and the client's
   * shared refreshSession is about to run (LU-8); the retried answer is the call's result.
   */
  readonly onAccessExpired?: () => void;
}

/** Normalized outcome returned by typed operation wrappers and callApi. */
export type ApiResult<T> =
  | { readonly ok: true; readonly data: T; readonly status: number }
  | { readonly ok: false; readonly error: NormalizedApiError };

/** Session-aware motif App API client and C0 operation wrappers. */
export interface MotifApiClient {
  readonly client: Client<paths>;
  getReadiness(options?: ApiCallOptions): Promise<ApiResult<Readiness>>;
  getMe(options?: ApiCallOptions): Promise<ApiResult<Me>>;
  refreshSession(options?: ApiCallOptions): Promise<ApiResult<void>>;
  /**
   * Renews the session through the client's single-flight refresh (a refresh in flight is joined;
   * the server rotates the refresh token without grace, FR-AUTH-004). True when the session was
   * renewed, or was since `sentAt` in any tab. The upload client uses it so two uploads never send two refreshes.
   */
  refreshSingleFlight(sentAt?: number): Promise<boolean>;
  /** Whether a 401 to a request sent then comes from a renewal meanwhile, in any tab: it may be sent once more. */
  wasRenewedSince(sentAt: number): Promise<boolean>;
  logout(options?: ApiCallOptions): Promise<ApiResult<void>>;
  listPlaybackSessions(options?: ApiCallOptions): Promise<ApiResult<PlaybackSessionList>>;
  listPendingSpeakers(options?: ApiCallOptions): Promise<ApiResult<PendingSpeakerList>>;
  /**
   * Opens the Server-Sent Events stream. Resolves once the response headers arrived; on
   * success `data` is the unread response body. 401 renewal, session end and the
   * readiness gate run through the same session middleware as every other call.
   */
  streamEvents(options?: StreamEventsOptions): Promise<ApiResult<ReadableStream<Uint8Array>>>;
}

// The public account operations (login, signup, recoverWithResetCode, recoverWithLink) carry
// no session: a 401 from them is a form error, never a reason to refresh or end the session
// (ia.md section 7). Not cloning their requests also keeps passwords and link tokens out of
// the retry map.
const NO_REFRESH_PATHS: ReadonlySet<string> = new Set([
  '/auth/refresh',
  '/auth/login',
  '/auth/signup',
  '/auth/recover/reset-code',
  '/auth/recover/link',
]);

const NO_SESSION_END_PATHS: ReadonlySet<string> = new Set([
  '/auth/login',
  '/auth/signup',
  '/auth/recover/reset-code',
  '/auth/recover/link',
]);

type RefreshOutcome =
  | { readonly ok: true }
  | {
      readonly ok: false;
      readonly status: number;
      readonly bodyText: string;
      readonly headers: [string, string][];
    };

function canConstructRelativeRequest(): boolean {
  try {
    // Node's global Request rejects relative paths without a base origin; browsers allow them.
    new Request('/__motif_relative_probe__');
    return true;
  } catch {
    return false;
  }
}

function resolveBaseUrl(rawBaseUrl: string): string {
  const normalized = rawBaseUrl === '/' ? '/' : removeTrailingSlash(rawBaseUrl);
  if (
    normalized.startsWith('/') &&
    !normalized.startsWith('//') &&
    !canConstructRelativeRequest()
  ) {
    const origin =
      typeof globalThis.location?.origin === 'string' && globalThis.location.origin !== 'null'
        ? globalThis.location.origin
        : 'http://localhost';
    return removeTrailingSlash(new URL(normalized, origin).toString());
  }
  return normalized;
}

function isReadinessPayload(value: unknown): value is Readiness {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const record = value as Record<string, unknown>;
  return (
    typeof record.ready === 'boolean' &&
    (record.database === 'reachable' || record.database === 'unreachable')
  );
}

function parseResponseBodyText(rawText: string): unknown {
  if (rawText.length === 0) {
    return undefined;
  }
  try {
    return JSON.parse(rawText) as unknown;
  } catch {
    return rawText;
  }
}

async function readErrorResponse(
  response: Response,
  cloneBeforeRead: boolean,
): Promise<{ readonly bodyText: string; readonly normalized: NormalizedApiError }> {
  const target = cloneBeforeRead ? response.clone() : response;
  let bodyText = '';
  try {
    bodyText = await target.text();
  } catch {
    bodyText = '';
  }
  return {
    bodyText,
    normalized: normalizeHttpError({
      status: response.status,
      body: parseResponseBodyText(bodyText),
      headers: response.headers,
    }),
  };
}

/**
 * Executes an openapi-fetch call and converts HTTP failures and network/TypeError
 * rejections into a plain-English ApiResult without throwing.
 */
export async function callApi<T>(
  operation: () => Promise<{
    data?: T;
    error?: unknown;
    response: Response;
  }>,
): Promise<ApiResult<T>> {
  try {
    const result = await operation();
    if (result.response.ok) {
      noteReceived(result.data);
      return {
        ok: true,
        data: result.data as T,
        status: result.response.status,
      };
    }
    return {
      ok: false,
      error: normalizeHttpError({
        status: result.response.status,
        body: result.error,
        headers: result.response.headers,
      }),
    };
  } catch (err) {
    return {
      ok: false,
      error: normalizeNetworkError(err),
    };
  }
}

/** The result of an operation when the session client is not ready (never on an authenticated screen). */
export function noClient(): Extract<ApiResult<never>, { readonly ok: false }> {
  return { ok: false, error: normalizeNetworkError() };
}

/** Runs `operation` with the session client, or answers `noClient()` while there is none. */
export async function callWithApi<T>(
  api: MotifApiClient | null,
  operation: (api: MotifApiClient) => Promise<ApiResult<T>>,
): Promise<ApiResult<T>> {
  return api ? operation(api) : noClient();
}

/**
 * Creates a typed, session-aware motif App API client backed by openapi-fetch.
 * Uses same-origin cookies exclusively and never accesses script-readable storage.
 */
export function createMotifApiClient(options?: MotifApiClientOptions): MotifApiClient {
  const resolvedBaseUrl = resolveBaseUrl(options?.baseUrl ?? API_BASE_PATH);
  const invokeFetch = (request: Request): Promise<Response> => {
    const fetchFn = options?.fetch ?? globalThis.fetch;
    return fetchFn(request);
  };

  const retryRequests = new Map<string, { readonly request: Request; readonly sentAt: number }>();
  let inFlightRefresh: Promise<RefreshOutcome> | null = null;

  const notifyForNonAuthStatus = async (
    response: Response,
    schemaPath: string,
    method: string,
    precomputed?: NormalizedApiError,
  ): Promise<void> => {
    if (response.status === 403) {
      const normalized = precomputed ?? (await readErrorResponse(response, true)).normalized;
      if (normalized.code === 'forbidden') {
        options?.onForbidden?.(schemaPath);
      }
    } else if (
      response.status === 503 &&
      !(method === 'GET' && schemaPath === '/health/ready')
    ) {
      const normalized = precomputed ?? (await readErrorResponse(response, true)).normalized;
      if (normalized.code === 'database_unavailable') {
        options?.onDatabaseUnavailable?.(normalized.details.retryAfterSeconds);
      }
    }
  };

  /** Renews the session for a request sent at `sentAt`, unless that was done since. */
  const runSingleFlightRefresh = (sentAt: number): Promise<RefreshOutcome> => {
    if (inFlightRefresh !== null) {
      return inFlightRefresh;
    }

    inFlightRefresh = aloneAmongTabs(async (): Promise<RefreshOutcome> => {
      if (isRenewedSince(sentAt)) return { ok: true };
      const refreshRequest = new Request(`${resolvedBaseUrl}/auth/refresh`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
          Accept: 'application/json',
        },
      });

      // Without an answer nothing is known of the session: the call fails as any other without the server.
      const refreshResponse = await invokeFetch(refreshRequest);
      if (refreshResponse.ok) {
        noteRenewal();
        return { ok: true };
      }

      const { bodyText, normalized } = await readErrorResponse(refreshResponse, false);

      await notifyForNonAuthStatus(refreshResponse, '/auth/refresh', 'POST', normalized);
      if (refreshResponse.status < 500 && refreshResponse.status !== 429) {
        options?.onSessionEnded?.('refresh_failed');
      }

      return {
        ok: false,
        status: refreshResponse.status,
        bodyText,
        headers: Array.from(refreshResponse.headers.entries()),
      };
    }).finally(() => {
      inFlightRefresh = null;
    });

    return inFlightRefresh;
  };

  const wasRenewedSince = (sentAt: number): Promise<boolean> => aloneAmongTabs(() => Promise.resolve(isRenewedSince(sentAt)));

  const sessionMiddleware: Middleware = {
    onRequest({ request, schemaPath, id }) {
      if (!NO_REFRESH_PATHS.has(schemaPath)) {
        // Clone before fetch consumes the request body so a 401 refresh replay works for POST/PUT/PATCH.
        retryRequests.set(id, { request: request.clone(), sentAt: Date.now() });
      }
      return undefined;
    },
    onError({ id }) {
      retryRequests.delete(id);
      return undefined;
    },
    async onResponse({ request, response, schemaPath, id }) {
      const retry = retryRequests.get(id);
      retryRequests.delete(id);

      if (response.ok) {
        return undefined;
      }

      const method = request.method.toUpperCase();
      if (method === 'GET' && schemaPath === '/health/ready' && response.status === 503) {
        return undefined;
      }

      if (response.status === 403 || response.status === 503) {
        await notifyForNonAuthStatus(response, schemaPath, method);
        return undefined;
      }

      if (response.status !== 401) {
        return undefined;
      }

      const { normalized } = await readErrorResponse(response, true);

      const isExpired = normalized.code === 'access_expired';
      // Sent before a renewal and answered after it: the server no longer knows the credential of then.
      const isStale = normalized.code === 'unauthenticated' && retry !== undefined && (await wasRenewedSince(retry.sentAt));
      if (retry !== undefined && (isExpired || isStale)) {
        const refreshOutcome: RefreshOutcome = isStale ? { ok: true } : await runSingleFlightRefresh(retry.sentAt);
        if (!refreshOutcome.ok) {
          return new Response(refreshOutcome.bodyText.length > 0 ? refreshOutcome.bodyText : null, {
            status: refreshOutcome.status,
            headers: refreshOutcome.headers,
          });
        }

        const retriedResponse = await invokeFetch(retry.request);
        if (retriedResponse.status === 401) {
          options?.onSessionEnded?.('refresh_failed');
        } else if (retriedResponse.status === 403 || retriedResponse.status === 503) {
          await notifyForNonAuthStatus(retriedResponse, schemaPath, method);
        }
        return retriedResponse;
      }

      if (normalized.code === 'unauthenticated' && !NO_SESSION_END_PATHS.has(schemaPath)) {
        options?.onSessionEnded?.('unauthenticated');
      }

      return undefined;
    },
  };

  const client = createClient<paths>({
    baseUrl: resolvedBaseUrl,
    credentials: 'same-origin',
    headers: {
      Accept: 'application/json',
    },
    fetch: invokeFetch,
  });

  client.use(sessionMiddleware);

  return {
    client,

    async getReadiness(callOptions?: ApiCallOptions): Promise<ApiResult<Readiness>> {
      try {
        const result = await client.GET('/health/ready', {
          signal: callOptions?.signal,
        });
        if (result.response.ok && isReadinessPayload(result.data)) {
          return {
            ok: true,
            data: result.data,
            status: result.response.status,
          };
        }
        if (result.response.status === 503 && isReadinessPayload(result.error)) {
          return {
            ok: true,
            data: result.error,
            status: 503,
          };
        }
        return {
          ok: false,
          error: normalizeHttpError({
            status: result.response.status,
            body: result.response.ok ? result.data : result.error,
            headers: result.response.headers,
          }),
        };
      } catch (err) {
        return {
          ok: false,
          error: normalizeNetworkError(err),
        };
      }
    },

    getMe(callOptions?: ApiCallOptions): Promise<ApiResult<Me>> {
      return callApi(() => client.GET('/me', { signal: callOptions?.signal }));
    },

    refreshSession(callOptions?: ApiCallOptions): Promise<ApiResult<void>> {
      return callApi(() => client.POST('/auth/refresh', { signal: callOptions?.signal }));
    },

    wasRenewedSince,

    async refreshSingleFlight(sentAt = Date.now()): Promise<boolean> {
      try {
        return (await runSingleFlightRefresh(sentAt)).ok;
      } catch {
        return false;
      }
    },

    logout(callOptions?: ApiCallOptions): Promise<ApiResult<void>> {
      return callApi(() => client.POST('/auth/logout', { signal: callOptions?.signal }));
    },

    listPlaybackSessions(callOptions?: ApiCallOptions): Promise<ApiResult<PlaybackSessionList>> {
      return callApi(() => client.GET('/playback/sessions', { signal: callOptions?.signal }));
    },

    listPendingSpeakers(callOptions?: ApiCallOptions): Promise<ApiResult<PendingSpeakerList>> {
      return callApi(() => client.GET('/pending-speakers', { signal: callOptions?.signal }));
    },

    async streamEvents(
      streamOptions?: StreamEventsOptions,
    ): Promise<ApiResult<ReadableStream<Uint8Array>>> {
      const onAccessExpired = streamOptions?.onAccessExpired;
      // Request middleware runs its onResponse before the shared session middleware, so it
      // only observes the 401 and leaves renewal and retry to sessionMiddleware.
      const accessExpiredObserver: Middleware = {
        async onResponse({ response }) {
          if (onAccessExpired !== undefined && response.status === 401) {
            const { normalized } = await readErrorResponse(response, true);
            if (normalized.code === 'access_expired') {
              onAccessExpired();
            }
          }
          return undefined;
        },
      };
      const lastEventId = streamOptions?.lastEventId;
      const result = await callApi(() =>
        client.GET('/events', {
          parseAs: 'stream',
          signal: streamOptions?.signal,
          headers: { Accept: 'text/event-stream' },
          params:
            lastEventId !== undefined && lastEventId.length > 0
              ? { header: { 'Last-Event-ID': lastEventId } }
              : {},
          middleware: [accessExpiredObserver],
        }),
      );
      if (!result.ok) {
        return result;
      }
      const body = result.data as ReadableStream<Uint8Array> | null | undefined;
      return {
        ok: true,
        status: result.status,
        // A 200 without a body is read as an immediately closed stream (a clean close).
        data: body ?? new ReadableStream<Uint8Array>({ start: (c) => c.close() }),
      };
    },
  };
}
