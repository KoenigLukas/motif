import {
  normalizeHttpError,
  normalizeNetworkError,
  type NormalizedApiError,
} from '../errors/catalogue';
import { API_BASE_PATH } from './base';
import type { SessionEndReason } from './client';
import type { LibraryUpload } from './schemas';

/** A file to upload: a Blob with a name (a `File`, or any Blob given a name). */
export type UploadFile = Blob & { readonly name: string };

/** Outcome of one upload: the stored file, or a typed error. `aborted` marks a caller's abort. */
export type UploadResult =
  | { readonly ok: true; readonly data: LibraryUpload; readonly status: number }
  | { readonly ok: false; readonly error: NormalizedApiError; readonly aborted: boolean };

export interface UploadOptions {
  /** Called with the bytes sent so far and the total, as the browser reports them. */
  readonly onProgress?: (loaded: number, total: number) => void;
  readonly signal?: AbortSignal;
  /** Defaults to `/api/v1`, as the App API client. */
  readonly baseUrl?: string;
  /** Called when the session is over (`unauthenticated`, or the renewal after `access_expired` failed). */
  readonly onSessionEnded?: (reason: SessionEndReason) => void;
  /**
   * Renews the session after `access_expired`; pass the App API client's single-flight refresh
   * (`api.refreshSingleFlight`) so a refresh in flight is joined. It reports the end of the session itself.
   * Without it, concurrent uploads still share one refresh among themselves.
   */
  readonly refresh?: (sentAt: number) => Promise<boolean>;
  /** Whether the session was renewed since, in any tab (`api.wasRenewedSince`): an `unauthenticated` is then sent once more. */
  readonly wasRenewedSince?: (sentAt: number) => Promise<boolean>;
  /** Test seam: creates the request object. */
  readonly createRequest?: () => XMLHttpRequest;
  /** Test seam: the fetch used for the session renewal. */
  readonly fetch?: typeof fetch;
}

interface RawAnswer {
  readonly status: number;
  readonly body: string;
  readonly headers: Record<string, string>;
}

function parseHeaders(raw: string): Record<string, string> {
  const headers: Record<string, string> = {};
  for (const line of raw.trim().split(/[\r\n]+/)) {
    const at = line.indexOf(':');
    if (at > 0) {
      headers[line.slice(0, at).trim().toLowerCase()] = line.slice(at + 1).trim();
    }
  }
  return headers;
}

type SendOutcome = { readonly kind: 'answer'; readonly answer: RawAnswer } | { readonly kind: 'aborted' } | { readonly kind: 'network' };

function send(url: string, file: UploadFile, options: UploadOptions): Promise<SendOutcome> {
  return new Promise((resolve) => {
    const { signal } = options;
    if (signal?.aborted) {
      resolve({ kind: 'aborted' });
      return;
    }
    const xhr = options.createRequest ? options.createRequest() : new XMLHttpRequest();
    let settled = false;
    const finish = (outcome: SendOutcome): void => {
      if (!settled) {
        settled = true;
        signal?.removeEventListener('abort', onAbort);
        resolve(outcome);
      }
    };
    const onAbort = (): void => {
      xhr.abort();
      finish({ kind: 'aborted' });
    };
    signal?.addEventListener('abort', onAbort);

    xhr.open('POST', url);
    xhr.withCredentials = true;
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    xhr.setRequestHeader('Accept', 'application/json');
    xhr.upload.onprogress = (event: ProgressEvent) => {
      if (event.lengthComputable) {
        options.onProgress?.(event.loaded, event.total);
      }
    };
    xhr.onload = () =>
      finish({
        kind: 'answer',
        answer: { status: xhr.status, body: xhr.responseText, headers: parseHeaders(xhr.getAllResponseHeaders()) },
      });
    xhr.onerror = () => finish({ kind: 'network' });
    xhr.ontimeout = () => finish({ kind: 'network' });
    xhr.onabort = () => finish({ kind: 'aborted' });
    xhr.send(file);
  });
}

function parseBody(text: string): unknown {
  if (text.length === 0) {
    return undefined;
  }
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return text;
  }
}

function isLibraryUpload(value: unknown): value is LibraryUpload {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const record = value as Record<string, unknown>;
  return typeof record.itemId === 'string' && typeof record.name === 'string' && (record.role === 'audio' || record.role === 'cover');
}

function failure(error: NormalizedApiError, aborted = false): UploadResult {
  return { ok: false, error, aborted };
}

let ownRefresh: Promise<boolean> | null = null;

/**
 * The fallback renewal when no shared `refresh` is given: one refresh at a time among uploads
 * (concurrent callers join it), because the server rotates the refresh token without grace.
 */
function renewSession(baseUrl: string, fetchFn: typeof fetch): Promise<boolean> {
  if (ownRefresh !== null) {
    return ownRefresh;
  }
  ownRefresh = (async () => {
    try {
      const response = await fetchFn(`${baseUrl}/auth/refresh`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { Accept: 'application/json' },
      });
      return response.ok;
    } catch {
      return false;
    }
  })().finally(() => {
    ownRefresh = null;
  });
  return ownRefresh;
}

/**
 * Uploads one file with `uploadLibraryFile` (FR-AUDIO-018, ADR 0063): POST of the raw bytes as
 * `application/octet-stream` to `/libraries/{libraryId}/files?folderId=&name=`. XMLHttpRequest
 * gives the upload progress that fetch lacks. The browser sets `Content-Length` and, like the App
 * API client, sends the same-origin session cookies; the server's origin check needs no extra
 * header. A `401 access_expired` renews the session once and sends the file again (the retry
 * re-reads the Blob, so it costs a second pass over the bytes). Errors have the shape of the
 * client's: a catalogue error, an unknown HTTP error or the network failure.
 */
export async function uploadLibraryFile(
  libraryId: string,
  folderId: string | undefined,
  file: UploadFile,
  options: UploadOptions = {},
): Promise<UploadResult> {
  const baseUrl = (options.baseUrl ?? API_BASE_PATH).replace(/\/+$/, '');
  const query = new URLSearchParams();
  if (folderId !== undefined && folderId !== '') {
    query.set('folderId', folderId);
  }
  query.set('name', file.name);
  const url = `${baseUrl}/libraries/${encodeURIComponent(libraryId)}/files?${query.toString()}`;

  let renewed = false;
  for (;;) {
    const sentAt = Date.now();
    const outcome = await send(url, file, options);
    if (outcome.kind === 'aborted') {
      return failure(normalizeNetworkError(), true);
    }
    if (outcome.kind === 'network') {
      return failure(normalizeNetworkError());
    }
    const { answer } = outcome;
    const body = parseBody(answer.body);
    if (answer.status >= 200 && answer.status < 300) {
      if (isLibraryUpload(body)) {
        return { ok: true, data: body, status: answer.status };
      }
      return failure(normalizeHttpError({ status: 500, body, headers: answer.headers }));
    }
    const error = normalizeHttpError({ status: answer.status, body, headers: answer.headers });
    if (answer.status === 401) {
      if (error.code === 'access_expired' && !renewed) {
        renewed = true;
        const ok = options.refresh
          ? await options.refresh(sentAt).catch(() => false)
          : await renewSession(baseUrl, options.fetch ?? globalThis.fetch.bind(globalThis));
        if (ok) {
          options.onProgress?.(0, file.size);
          continue;
        }
        // The session may well live on: only the renewal itself knows.
        if (options.refresh) return failure(normalizeNetworkError());
        options.onSessionEnded?.('refresh_failed');
      } else if (error.code === 'unauthenticated') {
        const isStale = renewed ? false : await options.wasRenewedSince?.(sentAt).catch(() => null);
        // Another tab renews for too long: nothing is known of the session.
        if (isStale === null) return failure(normalizeNetworkError());
        if (isStale) {
          renewed = true;
          options.onProgress?.(0, file.size);
          continue;
        }
        options.onSessionEnded?.('unauthenticated');
      } else if (error.code === 'access_expired') {
        options.onSessionEnded?.('refresh_failed');
      }
    }
    return failure(error);
  }
}
