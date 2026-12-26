import { HttpResponse } from 'msw';
import {
  codePointLength,
  ERROR_CODE_STATUS,
  isEntitySymbol,
  type EntitySymbol,
  type ErrorCode,
  type ErrorDetails,
  type ErrorResponse,
} from '../../api';
import type { PlaybackRefusal } from '../playback';
import type { MockFaultSpec } from '../scenarios';
import type { MockStore } from '../store';
import type { MockAccount, MockAuthSession } from '../world';

/** Everything a route module needs from the handler factory. */
export interface RouteContext {
  readonly store: MockStore;
  /** Builds the absolute URL pattern of an App API path (below /api/v1). */
  readonly endpoint: (path: string) => string;
  /** The request path below the API prefix; the key faults are registered under. */
  readonly faultPath: (request: Request) => string;
}

export type ContractFieldProblem = NonNullable<ErrorDetails['fields']>[number];

/** Path parameters shared by several route modules. */
export interface LibraryParams {
  libraryId: string;
}

export interface RoomParams {
  roomId: string;
}

export interface SessionParams {
  sessionId: string;
}

export interface SpeakerParams {
  speakerId: string;
}

/** List order of named resources: case-insensitive name, the id as tie-break. */
export const byName = (a: { name: string; id: string }, b: { name: string; id: string }) =>
  a.name.toLowerCase().localeCompare(b.name.toLowerCase()) || (a.id < b.id ? -1 : 1);

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const USERNAME_PATTERN = /^[A-Za-z0-9._-]{3,32}$/;

export function isUuid(value: string): boolean {
  return UUID_PATTERN.test(value);
}

export function isPlainRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function defaultServerMessage(code: ErrorCode): string {
  switch (code) {
    case 'invalid_content_type':
      return 'Content-Type must be application/json.';
    case 'invalid_request':
      return 'Request body is missing or malformed JSON.';
    case 'validation_failed':
      return 'Request validation failed.';
    case 'password_policy':
      return 'The password must have at least 8 characters and no spaces.';
    case 'invitation_invalid':
      return 'The invitation is unknown, expired, revoked or already used.';
    case 'recovery_link_invalid':
      return 'The recovery link is unknown, expired, revoked or already used.';
    case 'access_expired':
      return 'Access credential has expired.';
    case 'unauthenticated':
      return 'Authentication is required.';
    case 'invalid_credentials':
      return 'Invalid username or password.';
    case 'forbidden':
      return 'Caller lacks the required permission.';
    case 'wrong_password':
      return 'The current password is not correct.';
    case 'not_found':
      return 'The resource does not exist or you cannot see it.';
    case 'username_taken':
      return 'The username already exists.';
    case 'last_administrator':
      return 'The change would leave no administrator account.';
    case 'administrator_recovery':
      return 'Recovery links are only issued for standard accounts.';
    case 'administrator_self_delete':
      return 'Administrators cannot delete their own account.';
    case 'throttled':
      return 'Too many failed attempts. Try again later.';
    case 'audio_engine_unavailable':
      return 'The audio engine is not ready yet.';
    case 'database_unavailable':
      return 'Database is temporarily unavailable.';
    default:
      return `Request failed with ${code}.`;
  }
}

/** Builds an error envelope with the catalogue status; 429 and 503 carry Retry-After. */
export function createErrorResponse(
  code: ErrorCode,
  message?: string,
  details?: ErrorDetails,
  headers?: Readonly<Record<string, string>>,
): HttpResponse<ErrorResponse> {
  const status = ERROR_CODE_STATUS[code];
  const resolvedDetails: ErrorDetails | undefined =
    code === 'database_unavailable'
      ? { retryAfterSeconds: details?.retryAfterSeconds ?? 5, ...details }
      : code === 'audio_engine_unavailable'
        ? { retryAfterSeconds: details?.retryAfterSeconds ?? 2, ...details }
      : code === 'throttled'
        ? { retryAfterSeconds: details?.retryAfterSeconds ?? 30, ...details }
        : details;

  const responseHeaders: Record<string, string> = { ...(headers ?? {}) };
  if (
    (code === 'database_unavailable' || code === 'throttled' || code === 'audio_engine_unavailable') &&
    resolvedDetails?.retryAfterSeconds !== undefined &&
    responseHeaders['Retry-After'] === undefined &&
    responseHeaders['retry-after'] === undefined
  ) {
    responseHeaders['Retry-After'] = String(resolvedDetails.retryAfterSeconds);
  }

  const body: ErrorResponse = {
    error: {
      code,
      message: message ?? defaultServerMessage(code),
      ...(resolvedDetails !== undefined ? { details: resolvedDetails } : {}),
    },
  };

  return HttpResponse.json<ErrorResponse>(body, {
    status,
    headers: Object.keys(responseHeaders).length > 0 ? responseHeaders : undefined,
  });
}

export function validationFailed(fields: ContractFieldProblem[]): HttpResponse<ErrorResponse> {
  return createErrorResponse('validation_failed', 'Validation failed.', { fields });
}

export function faultToResponse(fault: MockFaultSpec): HttpResponse<ErrorResponse> {
  if (fault.kind === 'network') {
    return HttpResponse.error() as HttpResponse<ErrorResponse>;
  }
  return createErrorResponse(fault.code, fault.message, fault.details, fault.headers);
}

export function hasJsonContentType(request: Request): boolean {
  const header = request.headers.get('Content-Type');
  if (!header) {
    return false;
  }
  const mediaType = header.split(';', 1)[0]?.trim().toLowerCase();
  return mediaType === 'application/json';
}

export function delayWithSignal(ms: number, signal?: AbortSignal): Promise<void> {
  if (ms <= 0) {
    return Promise.resolve();
  }
  if (signal?.aborted) {
    return Promise.resolve();
  }
  return new Promise((resolve) => {
    const onAbort = () => {
      clearTimeout(timer);
      resolve();
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve();
    }, ms);
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

/**
 * The scenario delay (`slow-load`, `setDelayMs`) of a route that reads or changes stored items.
 * True when the request was aborted while it waited: the route then answers a network error.
 */
export async function abortedAfterDelay(store: MockStore, request: Request): Promise<boolean> {
  await delayWithSignal(store.getState().delayMs, request.signal);
  return request.signal.aborted;
}

function peekFault(store: MockStore, path: string): MockFaultSpec | null {
  const snapshot = store.getState();
  return snapshot.faults[path] ?? (path !== '/health/ready' ? (snapshot.faults['*'] ?? null) : null);
}

export function checkPreAuthFaultOrReadiness(
  store: MockStore,
  path: string,
): HttpResponse<ErrorResponse> | null {
  const pendingFault = peekFault(store, path);
  if (pendingFault?.kind === 'network') {
    const consumed = store.consumeFault(path);
    return consumed ? faultToResponse(consumed) : HttpResponse.error();
  }

  const state = store.getState();
  if (!state.ready) {
    return createErrorResponse('database_unavailable', undefined, { retryAfterSeconds: 5 });
  }

  if (pendingFault?.kind === 'error' && pendingFault.code === 'database_unavailable') {
    const consumed = store.consumeFault(path);
    return consumed ? faultToResponse(consumed) : createErrorResponse('database_unavailable');
  }

  return null;
}

export function checkAuth(store: MockStore): HttpResponse<ErrorResponse> | null {
  const { authState } = store.getState();
  if (authState === 'access_expired') {
    return createErrorResponse('access_expired');
  }
  if (authState === 'unauthenticated') {
    return createErrorResponse('unauthenticated');
  }
  return null;
}

export function checkPostAuthFault(
  store: MockStore,
  path: string,
): HttpResponse<ErrorResponse> | null {
  const consumed = store.consumeFault(path);
  return consumed ? faultToResponse(consumed) : null;
}

export interface Caller {
  readonly account: MockAccount;
  readonly session: MockAuthSession;
}

export type GuardResult =
  | { readonly response: HttpResponse<ErrorResponse> }
  | { readonly caller: Caller };

/**
 * Runs the checks shared by every protected operation, in the order of the C0 handlers:
 * readiness and network faults, credential, administrator right (when `admin`), then an
 * injected post-auth fault. A session that was ended elsewhere answers `401 unauthenticated`.
 */
export function guard(
  ctx: RouteContext,
  request: Request,
  options: { readonly admin?: boolean } = {},
): GuardResult {
  const { store } = ctx;
  const path = ctx.faultPath(request);
  const preAuth = checkPreAuthFaultOrReadiness(store, path);
  if (preAuth) {
    return { response: preAuth };
  }
  const authError = checkAuth(store);
  if (authError) {
    return { response: authError };
  }
  const caller = store.resolveCaller();
  if (!caller) {
    store.setAuthState('unauthenticated');
    return { response: createErrorResponse('unauthenticated') };
  }
  if (options.admin === true && !caller.account.isAdmin) {
    return { response: createErrorResponse('forbidden') };
  }
  const postAuth = checkPostAuthFault(store, path);
  if (postAuth) {
    return { response: postAuth };
  }
  return { caller };
}

export type JsonBodyResult =
  | { readonly body: Record<string, unknown> }
  | { readonly response: HttpResponse<ErrorResponse> };

/** Reads a JSON object body: `invalid_content_type`, then `invalid_request`. */
export async function readJsonObject(request: Request): Promise<JsonBodyResult> {
  if (!hasJsonContentType(request)) {
    return { response: createErrorResponse('invalid_content_type') };
  }
  let raw: unknown;
  try {
    raw = await request.json();
  } catch {
    return { response: createErrorResponse('invalid_request') };
  }
  if (!isPlainRecord(raw)) {
    return { response: createErrorResponse('invalid_request') };
  }
  return { body: raw };
}

/** `unknown_field` problems for members outside the allowed set (additionalProperties: false). */
export function unknownFieldProblems(
  body: Record<string, unknown>,
  allowed: readonly string[],
): ContractFieldProblem[] {
  return Object.keys(body)
    .filter((key) => !allowed.includes(key))
    .map((key) => ({ field: `/${key}`, problem: 'unknown_field' }));
}

/**
 * Type problems of a `name` member: absent only when `required`, null or missing is `required`, a
 * non-string is `invalid_type` (the generated types cannot tell omitted from null).
 */
export function nameShapeProblems(body: Record<string, unknown>, required = false): ContractFieldProblem[] {
  if (!('name' in body)) {
    return required ? [{ field: '/name', problem: 'required' }] : [];
  }
  if (typeof body.name === 'string') {
    return [];
  }
  return [
    {
      field: '/name',
      problem: body.name === undefined || body.name === null ? 'required' : 'invalid_type',
    },
  ];
}

/** Type problems of the name and description members (a present description may be null). */
export function nameDescriptionShapeProblems(body: Record<string, unknown>): ContractFieldProblem[] {
  const problems = nameShapeProblems(body);
  if ('description' in body && body.description !== null && typeof body.description !== 'string') {
    problems.push({ field: '/description', problem: 'invalid_type' });
  }
  return problems;
}

/**
 * A `symbol` member that is neither a string nor null: the server's strict decoder refuses the body
 * as `400 invalid_request` before any other rule (`requestError`), so the routes check it right
 * after reading the body. Null for every other body.
 */
export function symbolShapeRefusal(body: Record<string, unknown>): HttpResponse<ErrorResponse> | null {
  const value = body.symbol;
  return 'symbol' in body && value !== null && typeof value !== 'string' ? createErrorResponse('invalid_request') : null;
}

/**
 * The `symbol` member of a room or speaker group (ADR 0118, D-236): omitted is undefined (an update
 * keeps the stored one), null clears it, a key of `EntitySymbol` sets it; any other string is
 * `unknown_value` on `/symbol`, as the server answers (a non-string is `symbolShapeRefusal`).
 */
export function symbolProblems(body: Record<string, unknown>): {
  problems: ContractFieldProblem[];
  symbol?: EntitySymbol | null;
} {
  if (!('symbol' in body)) {
    return { problems: [] };
  }
  const value = body.symbol;
  if (value === null || isEntitySymbol(value)) {
    return { problems: [], symbol: value };
  }
  return { problems: [{ field: '/symbol', problem: 'unknown_value' }] };
}

/**
 * The name and description rules of a create or an update (DR-ROOM-001, DR-GRP-001): the name is
 * trimmed and 1 to `nameMax` characters (`too_short`, `too_long`); a description over
 * `descriptionMax` is `too_long` and an empty or non-string one reads as null. Only members of the
 * right type are examined (see `nameDescriptionShapeProblems`); without `descriptionMax` the
 * description is not examined at all.
 */
export function nameDescriptionProblems(
  body: Record<string, unknown>,
  limits: { readonly nameMax: number; readonly descriptionMax?: number },
): { problems: ContractFieldProblem[]; name?: string; description?: string | null } {
  const problems: ContractFieldProblem[] = [];
  let name: string | undefined;
  let description: string | null | undefined;
  if (typeof body.name === 'string') {
    name = body.name.trim();
    if (codePointLength(name) < 1) {
      problems.push({ field: '/name', problem: 'too_short' });
    } else if (codePointLength(name) > limits.nameMax) {
      problems.push({ field: '/name', problem: 'too_long' });
    }
  }
  if (limits.descriptionMax !== undefined && 'description' in body) {
    if (typeof body.description === 'string') {
      if (codePointLength(body.description) > limits.descriptionMax) {
        problems.push({ field: '/description', problem: 'too_long' });
      }
      description = body.description === '' ? null : body.description;
    } else {
      description = null;
    }
  }
  return { problems, name, description };
}

/** Schema problems of a password member: required (missing, not a string, empty) or too_long. */
export function passwordShapeProblems(
  value: unknown,
  field: string,
  maxLength = 256,
): ContractFieldProblem[] {
  if (typeof value !== 'string' || value.length === 0) {
    return [{ field, problem: 'required' }];
  }
  return codePointLength(value) > maxLength ? [{ field, problem: 'too_long' }] : [];
}

/** Password policy of FR-AUTH-010: at least eight characters, no space U+0020. */
export function passwordPolicyProblems(value: string, field: string): ContractFieldProblem[] {
  const problems: ContractFieldProblem[] = [];
  if (codePointLength(value) < 8) {
    problems.push({ field, problem: 'too_short' });
  }
  if (value.includes(' ')) {
    problems.push({ field, problem: 'contains_space' });
  }
  return problems;
}

export function passwordPolicyError(fields: ContractFieldProblem[]): HttpResponse<ErrorResponse> {
  return createErrorResponse('password_policy', undefined, { fields });
}

/** Schema problems of a Username member (3 to 32 characters of letters, digits, `.`, `_`, `-`). */
export function usernameProblems(value: unknown, field: string): ContractFieldProblem[] {
  if (typeof value !== 'string' || value.length === 0) {
    return [{ field, problem: 'required' }];
  }
  if (value.length < 3) {
    return [{ field, problem: 'too_short' }];
  }
  if (value.length > 32) {
    return [{ field, problem: 'too_long' }];
  }
  return USERNAME_PATTERN.test(value) ? [] : [{ field, problem: 'invalid_format' }];
}

/** Schema problems of a LinkToken member (32 to 128 characters). */
export function linkTokenProblems(value: unknown, field: string): ContractFieldProblem[] {
  if (typeof value !== 'string' || value.length === 0) {
    return [{ field, problem: 'required' }];
  }
  if (codePointLength(value) < 32) {
    return [{ field, problem: 'too_short' }];
  }
  return codePointLength(value) > 128 ? [{ field, problem: 'too_long' }] : [];
}

/** Derives a short device label from a User-Agent header (null when nothing is recognised). */
export function deviceLabelFromUserAgent(userAgent: string | null): string | null {
  if (!userAgent) {
    return null;
  }
  const browser = /Edg\//.test(userAgent)
    ? 'Edge'
    : /Firefox\//.test(userAgent)
      ? 'Firefox'
      : /Chrome\//.test(userAgent)
        ? 'Chrome'
        : /Safari\//.test(userAgent)
          ? 'Safari'
          : null;
  const os = /Android/.test(userAgent)
    ? 'Android'
    : /iPhone|iPad|iOS/.test(userAgent)
      ? 'iOS'
      : /Windows/.test(userAgent)
        ? 'Windows'
        : /Mac OS X|Macintosh/.test(userAgent)
          ? 'macOS'
          : /Linux/.test(userAgent)
            ? 'Linux'
            : null;
  if (browser && os) {
    return `${browser} on ${os}`;
  }
  return browser ?? os;
}

export function emptyNoContent(): HttpResponse<null> {
  return new HttpResponse(null, { status: 204 });
}

/** The error answer of a playback refusal (start, transport and queue routes). */
export const refused = (refusal: PlaybackRefusal) => createErrorResponse(refusal.code, refusal.message, refusal.details);
