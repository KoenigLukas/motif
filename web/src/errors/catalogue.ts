import { ERROR_CODES, type ErrorCode } from '../api/generated/error-codes';

/**
 * UI presentation class for an API or transport error, mapped from
 * web/design/accessibility.md section 5.2.
 */
export type ErrorDisplayClass =
  | 'validation'
  | 'permission_denied'
  | 'interface_defect'
  | 'not_found'
  | 'conflict'
  | 'node_fault'
  | 'session_expired'
  | 'server_not_ready'
  | 'server_fault'
  | 'network_failure'
  | 'rate_or_size';

/**
 * Total mapping from every generated ErrorCode to its display class (web/design/accessibility.md
 * sections 5.2-5.3). The user-facing wording is in the `errors` intl catalogs (`catalogueMessage`,
 * `catalogueRecovery`, `useErrorText` in `intlText.ts`).
 */
export const ERROR_DISPLAY_CLASS = {
  invalid_request: 'interface_defect',
  invalid_content_type: 'interface_defect',
  validation_failed: 'validation',
  password_policy: 'validation',
  invitation_invalid: 'validation',
  recovery_link_invalid: 'validation',
  pairing_code_invalid: 'validation',
  source_unsupported: 'validation',
  output_unknown: 'validation',
  item_unsupported: 'validation',
  role_unsupported: 'node_fault',
  unauthenticated: 'session_expired',
  access_expired: 'session_expired',
  invalid_credentials: 'validation',
  forbidden: 'permission_denied',
  wrong_password: 'permission_denied',
  origin_rejected: 'interface_defect',
  not_found: 'not_found',
  username_taken: 'validation',
  name_taken: 'validation',
  last_administrator: 'conflict',
  default_group_protected: 'conflict',
  speaker_busy: 'conflict',
  member_required: 'conflict',
  target_playing: 'conflict',
  speaker_not_idle: 'conflict',
  group_empty: 'conflict',
  no_online_member: 'conflict',
  speaker_offline: 'conflict',
  session_not_active: 'conflict',
  stale_incarnation: 'conflict',
  stale_queue_revision: 'conflict',
  wrong_source: 'conflict',
  seek_unavailable: 'conflict',
  control_unavailable: 'conflict',
  stale_track: 'conflict',
  pairing_attempt_expired: 'conflict',
  library_unavailable: 'conflict',
  library_in_use: 'conflict',
  library_read_only: 'conflict',
  speaker_not_in_room: 'conflict',
  speaker_not_pending: 'conflict',
  administrator_recovery: 'conflict',
  speaker_not_adopted: 'node_fault',
  credential_already_claimed: 'node_fault',
  output_unavailable: 'node_fault',
  media_client_version_mismatch: 'node_fault',
  administrator_self_delete: 'conflict',
  storage_full: 'rate_or_size',
  body_too_large: 'rate_or_size',
  rate_limited: 'rate_or_size',
  throttled: 'rate_or_size',
  too_many_streams: 'rate_or_size',
  internal_error: 'server_fault',
  cleanup_failed: 'node_fault',
  node_refused: 'node_fault',
  database_unavailable: 'server_not_ready',
  audio_engine_unavailable: 'server_not_ready',
  spotify_unavailable: 'server_not_ready',
  node_timeout: 'node_fault',
  phone_no_response: 'node_fault',
} as const satisfies Record<ErrorCode, ErrorDisplayClass>;

export type ApiErrorKind = 'catalogue' | 'unknown_http' | 'network';

/** Single field validation error reported inside ErrorDetails.fields. */
export interface FieldProblem {
  readonly field: string;
  readonly problem: string;
}

/** Structured machine-readable details extracted from an error envelope or Retry-After header. */
export interface NormalizedErrorDetails {
  readonly fields?: FieldProblem[];
  readonly speakerIds?: string[];
  readonly sessionId?: string;
  /** Every blocking session of `library_in_use` (App API 1.8.0, D-207). */
  readonly sessionIds?: string[];
  readonly retryAfterSeconds?: number;
  readonly currentIncarnation?: number;
  readonly currentQueueRevision?: number;
}

/** Normalized plain-English error safe for display across the UI. */
export type NormalizedApiError =
  | {
      readonly kind: 'catalogue';
      readonly status: number;
      readonly code: ErrorCode;
      readonly displayClass: ErrorDisplayClass;
      readonly detailsText: string;
      readonly details: NormalizedErrorDetails;
    }
  | {
      readonly kind: 'unknown_http';
      readonly status: number;
      readonly code: string | null;
      readonly displayClass: ErrorDisplayClass;
      readonly detailsText: string | null;
      readonly details: NormalizedErrorDetails;
    }
  | {
      readonly kind: 'network';
      readonly status: null;
      readonly code: null;
      readonly displayClass: 'network_failure';
      readonly detailsText: string;
      readonly details: NormalizedErrorDetails;
    };

/** Result of parsing a raw HTTP error body against the motif error envelope. */
export interface ParsedErrorEnvelope {
  readonly code: string;
  readonly details: NormalizedErrorDetails;
}

/** Input accepted by normalizeHttpError. */
export interface NormalizeHttpErrorInput {
  readonly status: number;
  readonly body?: unknown;
  readonly headers?: Headers | Readonly<Record<string, string | undefined>> | null;
}

const ERROR_CODE_SET: ReadonlySet<string> = new Set(ERROR_CODES);

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** Returns true when value is a member of the generated ErrorCode catalogue. */
export function isErrorCode(value: unknown): value is ErrorCode {
  return typeof value === 'string' && ERROR_CODE_SET.has(value);
}

function parseNonNegativeInt(value: unknown): number | undefined {
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 0) {
    return undefined;
  }
  return value;
}

function parsePositiveInt(value: unknown): number | undefined {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 1) {
    return undefined;
  }
  return Math.floor(value);
}

function parseErrorDetails(rawDetails: unknown): NormalizedErrorDetails {
  if (!isRecord(rawDetails)) {
    return {};
  }

  let fields: FieldProblem[] | undefined;
  if (Array.isArray(rawDetails.fields)) {
    const validFields: FieldProblem[] = [];
    for (const item of rawDetails.fields) {
      if (isRecord(item) && typeof item.field === 'string' && typeof item.problem === 'string') {
        validFields.push({ field: item.field, problem: item.problem });
      }
    }
    if (validFields.length > 0) {
      fields = validFields;
    }
  }

  let speakerIds: string[] | undefined;
  if (Array.isArray(rawDetails.speakerIds)) {
    const validIds = rawDetails.speakerIds.filter(
      (id): id is string => typeof id === 'string' && id.length > 0,
    );
    if (validIds.length > 0) {
      speakerIds = validIds;
    }
  }

  const sessionId =
    typeof rawDetails.sessionId === 'string' && rawDetails.sessionId.length > 0
      ? rawDetails.sessionId
      : undefined;
  const sessionIds = Array.isArray(rawDetails.sessionIds)
    ? rawDetails.sessionIds.filter((id): id is string => typeof id === 'string' && id.length > 0)
    : [];
  const retryAfterSeconds = parsePositiveInt(rawDetails.retryAfterSeconds);
  const currentIncarnation = parseNonNegativeInt(rawDetails.currentIncarnation);
  const currentQueueRevision = parseNonNegativeInt(rawDetails.currentQueueRevision);

  return {
    ...(fields !== undefined ? { fields } : {}),
    ...(speakerIds !== undefined ? { speakerIds } : {}),
    ...(sessionId !== undefined ? { sessionId } : {}),
    ...(sessionIds.length > 0 ? { sessionIds } : {}),
    ...(retryAfterSeconds !== undefined ? { retryAfterSeconds } : {}),
    ...(currentIncarnation !== undefined ? { currentIncarnation } : {}),
    ...(currentQueueRevision !== undefined ? { currentQueueRevision } : {}),
  };
}

/**
 * Parses an HTTP error response body ({ error: { code, message, details? } })
 * safely without throwing on malformed JSON, HTML, or missing fields.
 */
export function parseErrorEnvelope(raw: unknown): ParsedErrorEnvelope | null {
  let payload = raw;
  if (typeof payload === 'string') {
    const trimmed = payload.trim();
    if (trimmed.length === 0) {
      return null;
    }
    try {
      payload = JSON.parse(trimmed) as unknown;
    } catch {
      return null;
    }
  }

  if (!isRecord(payload) || !isRecord(payload.error)) {
    return null;
  }

  const rawCode = payload.error.code;
  if (typeof rawCode !== 'string') {
    return null;
  }

  const code = rawCode.trim();
  if (code.length === 0 || code.length > 128 || !/^[A-Za-z0-9_.:-]+$/.test(code)) {
    return null;
  }

  return {
    code,
    details: parseErrorDetails(payload.error.details),
  };
}

function readHeaderValue(
  headers: Headers | Readonly<Record<string, string | undefined>> | null | undefined,
  headerName: string,
): string | null {
  if (!headers) {
    return null;
  }
  if (headers instanceof Headers) {
    return headers.get(headerName);
  }
  const target = headerName.toLowerCase();
  for (const [key, value] of Object.entries(headers)) {
    if (key.toLowerCase() === target && typeof value === 'string') {
      return value;
    }
  }
  return null;
}

/** Extracts a positive integer delay in seconds from a Retry-After header. */
export function parseRetryAfterHeader(
  headers: Headers | Readonly<Record<string, string | undefined>> | null | undefined,
): number | undefined {
  const raw = readHeaderValue(headers, 'Retry-After');
  if (!raw) {
    return undefined;
  }
  const trimmed = raw.trim();
  if (/^\d+$/.test(trimmed)) {
    const parsed = Number.parseInt(trimmed, 10);
    return parsed >= 1 ? parsed : undefined;
  }
  const parsedDateMs = Date.parse(trimmed);
  if (!Number.isNaN(parsedDateMs)) {
    const deltaSeconds = Math.ceil((parsedDateMs - Date.now()) / 1000);
    return deltaSeconds >= 1 ? deltaSeconds : undefined;
  }
  return undefined;
}

/**
 * Normalizes an HTTP error response into a plain-English NormalizedApiError.
 * Never returns raw server error messages or codes as the primary shown message.
 */
export function normalizeHttpError(input: NormalizeHttpErrorInput): NormalizedApiError {
  const parsed = parseErrorEnvelope(input.body);
  const headerRetryAfter = parseRetryAfterHeader(input.headers);

  const details: NormalizedErrorDetails = {
    ...(parsed?.details ?? {}),
    ...(parsed?.details.retryAfterSeconds === undefined && headerRetryAfter !== undefined
      ? { retryAfterSeconds: headerRetryAfter }
      : {}),
  };

  if (parsed !== null && isErrorCode(parsed.code)) {
    return {
      kind: 'catalogue',
      status: input.status,
      code: parsed.code,
      displayClass: ERROR_DISPLAY_CLASS[parsed.code],
      detailsText: `Code: ${parsed.code}`,
      details,
    };
  }

  return {
    kind: 'unknown_http',
    status: input.status,
    code: parsed?.code ?? null,
    displayClass: input.status >= 500 ? 'server_fault' : 'interface_defect',
    detailsText: parsed ? `Code: ${parsed.code}` : null,
    details,
  };
}

/**
 * Normalizes a browser fetch/network failure into the safe plain-English
 * network failure message without exposing raw Error messages or stack traces.
 */
export function normalizeNetworkError(error?: unknown): NormalizedApiError {
  // Raw Error messages and stack traces are intentionally discarded (IR-SEC-001, M3).
  void error;
  return {
    kind: 'network',
    status: null,
    code: null,
    displayClass: 'network_failure',
    detailsText: 'No answer from the server (network failure).',
    details: {},
  };
}
