import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createMotifApiClient, type Me, type PendingSpeakerList, type PlaybackSessionList } from './index';

function jsonResponse(status: number, body: unknown, headers?: Record<string, string>): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      'Content-Type': 'application/json',
      ...headers,
    },
  });
}

function errorResponse(
  status: number,
  code: string,
  message = 'Server message',
  details?: Record<string, unknown>,
  headers?: Record<string, string>,
): Response {
  return jsonResponse(
    status,
    {
      error: {
        code,
        message,
        ...(details ? { details } : {}),
      },
    },
    headers,
  );
}

const SAMPLE_ME: Me = {
  id: '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a01',
  username: 'anna',
  avatar: null,
  isAdmin: false,
  createdAt: '2026-11-19T12:00:00Z',
  sessionCount: 1,
};

const SAMPLE_SESSIONS: PlaybackSessionList = {
  items: [],
};

const SAMPLE_PENDING: PendingSpeakerList = {
  items: [],
  serverControlFingerprint: 'sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08',
};

// A renewal counts for every request of its own millisecond, also for the first one of the next test.
beforeEach(() => {
  const before = Date.now();
  while (Date.now() === before);
});

describe('createMotifApiClient', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  // Verifies: CON-APP-001
  it('sends same-origin /api/v1 requests with credentials: same-origin and normalizes network errors', async () => {
    const requests: Request[] = [];
    const fetchMock = vi.fn(async (req: Request) => {
      requests.push(req);
      if (new URL(req.url).pathname === '/api/v1/me') {
        return jsonResponse(200, SAMPLE_ME);
      }
      if (new URL(req.url).pathname === '/api/v1/auth/logout') {
        return new Response(null, { status: 204 });
      }
      throw new TypeError('connect ECONNREFUSED 127.0.0.1:8443');
    });

    const api = createMotifApiClient({ fetch: fetchMock });

    const meRes = await api.getMe();
    expect(meRes).toEqual({ ok: true, data: SAMPLE_ME, status: 200 });

    const logoutRes = await api.logout();
    expect(logoutRes).toEqual({ ok: true, data: undefined, status: 204 });

    const sessionsRes = await api.listPlaybackSessions();
    expect(sessionsRes.ok).toBe(false);
    if (!sessionsRes.ok) {
      expect(sessionsRes.error).toEqual({
        kind: 'network',
        status: null,
        code: null,
        displayClass: 'network_failure',
        detailsText: 'No answer from the server (network failure).',
        details: {},
      });
    }

    expect(requests).toHaveLength(3);
    for (const req of requests) {
      expect(req.credentials).toBe('same-origin');
      expect(req.headers.get('Accept')).toBe('application/json');
      expect(new URL(req.url).pathname.startsWith('/api/v1/')).toBe(true);
    }
    // GET and bodyless POST must not send unnecessary Content-Type.
    expect(requests[0]?.headers.get('Content-Type')).toBeNull();
    expect(requests[1]?.headers.get('Content-Type')).toBeNull();
  });

  // Verifies: FR-APP-004
  // Verifies: FR-AUTH-004 (client side: exchanges the refresh credential once and replays)
  it('silently refreshes on 401 access_expired and replays a POST request body once', async () => {
    const onSessionEnded = vi.fn();
    let refreshed = false;
    const seenCalls: Array<{ path: string; method: string; body: string; contentType: string | null; credentials: RequestCredentials }> = [];

    const fetchMock = vi.fn(async (req: Request) => {
      const path = new URL(req.url).pathname;
      const body = await req.text();
      seenCalls.push({
        path,
        method: req.method,
        body,
        contentType: req.headers.get('Content-Type'),
        credentials: req.credentials,
      });

      if (path === '/api/v1/auth/refresh') {
        refreshed = true;
        return new Response(null, { status: 204 });
      }

      if (path === '/api/v1/rooms') {
        if (!refreshed) {
          return errorResponse(401, 'access_expired', 'Access expired');
        }
        return jsonResponse(201, {
          id: '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a99',
          name: 'Kitchen',
          description: null,
          members: [],
          hasPlan: false,
          playback: { state: 'idle' },
          rights: { use: true, manage: true },
        });
      }

      return errorResponse(404, 'not_found', 'Not found');
    });

    const api = createMotifApiClient({
      fetch: fetchMock,
      onSessionEnded,
    });

    const res = await api.client.POST('/rooms', {
      body: { name: 'Kitchen' },
    });

    expect(res.response.status).toBe(201);
    expect(res.data?.name).toBe('Kitchen');
    expect(onSessionEnded).not.toHaveBeenCalled();

    expect(seenCalls).toEqual([
      {
        path: '/api/v1/rooms',
        method: 'POST',
        body: JSON.stringify({ name: 'Kitchen' }),
        contentType: 'application/json',
        credentials: 'same-origin',
      },
      {
        path: '/api/v1/auth/refresh',
        method: 'POST',
        body: '',
        contentType: null,
        credentials: 'same-origin',
      },
      {
        path: '/api/v1/rooms',
        method: 'POST',
        body: JSON.stringify({ name: 'Kitchen' }),
        contentType: 'application/json',
        credentials: 'same-origin',
      },
    ]);
  });

  // Verifies: FR-APP-004
  it('deduplicates concurrent 401 access_expired refreshes into one POST /api/v1/auth/refresh', async () => {
    const onSessionEnded = vi.fn();
    let refreshCount = 0;
    let refreshed = false;

    const fetchMock = vi.fn(async (req: Request) => {
      const path = new URL(req.url).pathname;
      if (path === '/api/v1/auth/refresh') {
        refreshCount += 1;
        await new Promise((resolve) => setTimeout(resolve, 10));
        refreshed = true;
        return new Response(null, { status: 204 });
      }
      if (!refreshed) {
        return errorResponse(401, 'access_expired', 'Access expired');
      }
      if (path === '/api/v1/me') {
        return jsonResponse(200, SAMPLE_ME);
      }
      if (path === '/api/v1/playback/sessions') {
        return jsonResponse(200, SAMPLE_SESSIONS);
      }
      if (path === '/api/v1/pending-speakers') {
        return jsonResponse(200, SAMPLE_PENDING);
      }
      return errorResponse(404, 'not_found', 'Not found');
    });

    const api = createMotifApiClient({
      fetch: fetchMock,
      onSessionEnded,
    });

    const [meRes, sessionsRes, pendingRes] = await Promise.all([
      api.getMe(),
      api.listPlaybackSessions(),
      api.listPendingSpeakers(),
    ]);

    expect(refreshCount).toBe(1);
    expect(onSessionEnded).not.toHaveBeenCalled();
    expect(meRes).toEqual({ ok: true, data: SAMPLE_ME, status: 200 });
    expect(sessionsRes).toEqual({ ok: true, data: SAMPLE_SESSIONS, status: 200 });
    expect(pendingRes).toEqual({ ok: true, data: SAMPLE_PENDING, status: 200 });
  });

  // Verifies: FR-APP-004
  // Verifies: FR-AUTH-004 (client side: a refused refresh ends the session)
  it('calls onSessionEnded(refresh_failed) when refresh fails or when the replayed call still returns 401', async () => {
    const onSessionEndedFail = vi.fn();
    let refreshCalls = 0;

    const fetchRefreshFail = vi.fn(async (req: Request) => {
      const path = new URL(req.url).pathname;
      if (path === '/api/v1/auth/refresh') {
        refreshCalls += 1;
        return errorResponse(401, 'unauthenticated', 'Rotated token reused');
      }
      return errorResponse(401, 'access_expired', 'Expired');
    });

    const apiFail = createMotifApiClient({
      fetch: fetchRefreshFail,
      onSessionEnded: onSessionEndedFail,
    });

    const [r1, r2] = await Promise.all([apiFail.getMe(), apiFail.listPlaybackSessions()]);
    expect(refreshCalls).toBe(1);
    expect(onSessionEndedFail).toHaveBeenCalledTimes(1);
    expect(onSessionEndedFail).toHaveBeenCalledWith('refresh_failed');
    expect(r1.ok).toBe(false);
    expect(r2.ok).toBe(false);
    if (!r1.ok) {
      expect(r1.error.code).toBe('unauthenticated');
      expect(r1.error.detailsText).toBe('Code: unauthenticated');
    }

    // Refresh succeeds with 204, but retried request still returns 401: no infinite loop.
    const onSessionEndedRetry401 = vi.fn();
    let meCalls = 0;
    const fetchRetry401 = vi.fn(async (req: Request) => {
      const path = new URL(req.url).pathname;
      if (path === '/api/v1/auth/refresh') {
        return new Response(null, { status: 204 });
      }
      meCalls += 1;
      return errorResponse(401, 'access_expired', 'Still expired');
    });

    const apiRetry401 = createMotifApiClient({
      fetch: fetchRetry401,
      onSessionEnded: onSessionEndedRetry401,
    });

    const retryResult = await apiRetry401.getMe();
    expect(meCalls).toBe(2);
    expect(onSessionEndedRetry401).toHaveBeenCalledTimes(1);
    expect(onSessionEndedRetry401).toHaveBeenCalledWith('refresh_failed');
    expect(retryResult.ok).toBe(false);
  });

  // Verifies: FR-APP-004
  it('calls onSessionEnded(unauthenticated) on 401 unauthenticated and ignores 401 invalid_credentials on auth endpoints', async () => {
    const onSessionEnded = vi.fn();
    let refreshAttempted = false;

    const fetchMock = vi.fn(async (req: Request) => {
      const path = new URL(req.url).pathname;
      if (path === '/api/v1/auth/refresh') {
        refreshAttempted = true;
        return new Response(null, { status: 204 });
      }
      if (path === '/api/v1/auth/login' || path === '/api/v1/auth/recover/reset-code') {
        return errorResponse(401, 'invalid_credentials', 'Invalid credentials');
      }
      return errorResponse(401, 'unauthenticated', 'No session');
    });

    const api = createMotifApiClient({
      fetch: fetchMock,
      onSessionEnded,
    });

    const loginRes = await api.client.POST('/auth/login', {
      body: { username: 'anna', password: 'wrong-password' },
    });
    expect(loginRes.response.status).toBe(401);
    expect(onSessionEnded).not.toHaveBeenCalled();

    const recoverRes = await api.client.POST('/auth/recover/reset-code', {
      body: { username: 'anna', resetCode: 'BADCODE12345', newPassword: 'new-password-1' },
    });
    expect(recoverRes.response.status).toBe(401);
    expect(onSessionEnded).not.toHaveBeenCalled();

    const meRes = await api.getMe();
    expect(meRes.ok).toBe(false);
    expect(refreshAttempted).toBe(false);
    expect(onSessionEnded).toHaveBeenCalledTimes(1);
    expect(onSessionEnded).toHaveBeenCalledWith('unauthenticated');
  });

  // Verifies: FR-APP-004, CON-APP-001
  it('never reads or writes credentials to localStorage, sessionStorage, or document.cookie', async () => {
    const localGetSpy = vi.spyOn(Storage.prototype, 'getItem');
    const localSetSpy = vi.spyOn(Storage.prototype, 'setItem');
    const localRemoveSpy = vi.spyOn(Storage.prototype, 'removeItem');
    const cookieGetter = vi.spyOn(document, 'cookie', 'get');
    const cookieSetter = vi.spyOn(document, 'cookie', 'set');

    const fetchMock = vi.fn(async (req: Request) => {
      const path = new URL(req.url).pathname;
      if (path === '/api/v1/auth/refresh') {
        return new Response(null, { status: 204 });
      }
      if (path === '/api/v1/me' && fetchMock.mock.calls.length === 1) {
        return errorResponse(401, 'access_expired', 'Expired');
      }
      return jsonResponse(200, SAMPLE_ME);
    });

    const api = createMotifApiClient({ fetch: fetchMock });
    const res = await api.getMe();
    expect(res.ok).toBe(true);

    // The one thing kept is when the session was renewed.
    for (const [key] of localGetSpy.mock.calls) expect(key).toBe('motif.session.renewed.v1');
    for (const call of localSetSpy.mock.calls) expect(call).toEqual(['motif.session.renewed.v1', expect.stringMatching(/^\d+$/)]);
    expect(localRemoveSpy).not.toHaveBeenCalled();
    expect(cookieGetter).not.toHaveBeenCalled();
    expect(cookieSetter).not.toHaveBeenCalled();
  });

  // Verifies: FR-OPS-008
  it('notifies onDatabaseUnavailable for 503 database_unavailable and returns structured Readiness from getReadiness', async () => {
    const onDatabaseUnavailable = vi.fn();

    const fetchMock = vi.fn(async (req: Request) => {
      const path = new URL(req.url).pathname;
      if (path === '/api/v1/health/ready') {
        return jsonResponse(503, { ready: false, database: 'unreachable' });
      }
      if (path === '/api/v1/me') {
        return errorResponse(503, 'database_unavailable', 'DB starting', {
          retryAfterSeconds: 4,
        });
      }
      if (path === '/api/v1/playback/sessions') {
        return errorResponse(503, 'database_unavailable', 'DB starting', undefined, {
          'Retry-After': '9',
        });
      }
      return jsonResponse(200, SAMPLE_PENDING);
    });

    const api = createMotifApiClient({
      fetch: fetchMock,
      onDatabaseUnavailable,
    });

    const readyRes = await api.getReadiness();
    expect(readyRes).toEqual({
      ok: true,
      data: { ready: false, database: 'unreachable' },
      status: 503,
    });
    expect(onDatabaseUnavailable).not.toHaveBeenCalled();

    const meRes = await api.getMe();
    expect(meRes.ok).toBe(false);
    if (!meRes.ok) {
      expect(meRes.error.code).toBe('database_unavailable');
      expect(meRes.error.details.retryAfterSeconds).toBe(4);
    }
    expect(onDatabaseUnavailable).toHaveBeenNthCalledWith(1, 4);

    const sessionsRes = await api.listPlaybackSessions();
    expect(sessionsRes.ok).toBe(false);
    if (!sessionsRes.ok) {
      expect(sessionsRes.error.code).toBe('database_unavailable');
      expect(sessionsRes.error.details.retryAfterSeconds).toBe(9);
    }
    expect(onDatabaseUnavailable).toHaveBeenNthCalledWith(2, 9);
  });

  // Verifies: FR-APP-003
  it('notifies onForbidden on 403 forbidden without firing on 403 origin_rejected', async () => {
    const onForbidden = vi.fn();

    const fetchMock = vi.fn(async (req: Request) => {
      const path = new URL(req.url).pathname;
      if (path === '/api/v1/pending-speakers') {
        return errorResponse(403, 'forbidden', 'Admin right required');
      }
      return errorResponse(403, 'origin_rejected', 'Origin mismatch');
    });

    const api = createMotifApiClient({
      fetch: fetchMock,
      onForbidden,
    });

    const pendingRes = await api.listPendingSpeakers();
    expect(pendingRes.ok).toBe(false);
    if (!pendingRes.ok) {
      expect(pendingRes.error).toEqual({
        kind: 'catalogue',
        status: 403,
        code: 'forbidden',
        displayClass: 'permission_denied',
        detailsText: 'Code: forbidden',
        details: {},
      });
    }
    expect(onForbidden).toHaveBeenCalledTimes(1);
    expect(onForbidden).toHaveBeenCalledWith('/pending-speakers');

    const logoutRes = await api.logout();
    expect(logoutRes.ok).toBe(false);
    if (!logoutRes.ok) {
      expect(logoutRes.error.code).toBe('origin_rejected');
      expect(logoutRes.error.displayClass).toBe('interface_defect');
    }
    expect(onForbidden).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-OPS-008, FR-APP-004, CON-SYS-001
  it('handles 200 readiness, network readiness failure, direct refreshSession, and non-empty C0 lists', async () => {
    const onSessionEnded = vi.fn();
    const onDatabaseUnavailable = vi.fn();
    const sampleSession: PlaybackSessionList['items'][number] = {
      id: '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a10',
      canControl: true,
      incarnation: 2,
      origin: { kind: 'room', id: '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a11' },
      originName: 'Kitchen',
      source: { kind: 'bluetooth', displayName: "Anna's phone" },
      lifecycle: 'active',
      sourceStatus: 'connected',
      sourceDeadlineAt: null,
      masterVolume: 50,
      members: [],
      skippedSpeakerIds: [],
      startedBy: null,
      startedAt: '2026-11-19T12:00:00Z',
    };
    const samplePending: PendingSpeakerList['items'][number] = {
      id: '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a12',
      placeholderName: 'pi-kitchen',
      nodeIdentity: 'sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08',
      address: '192.168.1.42',
      firstSeenAt: '2026-11-19T12:00:00Z',
      pairingCodeExpiresAt: '2026-11-19T12:10:00Z',
    };

    let readyAttempt = 0;
    let refreshAttempt = 0;

    const fetchMock = vi.fn(async (req: Request) => {
      const path = new URL(req.url).pathname;
      if (path === '/api/v1/health/ready') {
        readyAttempt += 1;
        if (readyAttempt === 1) {
          return jsonResponse(200, { ready: true, database: 'reachable' });
        }
        throw new TypeError('network down');
      }
      if (path === '/api/v1/auth/refresh') {
        refreshAttempt += 1;
        if (refreshAttempt === 1) {
          return new Response(null, { status: 204 });
        }
        if (refreshAttempt === 2) {
          return errorResponse(401, 'unauthenticated', 'Session gone');
        }
        throw new TypeError('refresh network drop');
      }
      if (path === '/api/v1/playback/sessions') {
        return jsonResponse(200, { items: [sampleSession] });
      }
      if (path === '/api/v1/pending-speakers') {
        return jsonResponse(200, {
          items: [samplePending],
          serverControlFingerprint: SAMPLE_PENDING.serverControlFingerprint,
        });
      }
      if (path === '/api/v1/me') {
        return errorResponse(401, 'access_expired', 'Expired');
      }
      return errorResponse(404, 'not_found', 'Not found');
    });

    const api = createMotifApiClient({
      fetch: fetchMock,
      onSessionEnded,
      onDatabaseUnavailable,
    });

    const readyOk = await api.getReadiness();
    expect(readyOk).toEqual({
      ok: true,
      data: { ready: true, database: 'reachable' },
      status: 200,
    });

    const readyNetErr = await api.getReadiness();
    expect(readyNetErr.ok).toBe(false);
    if (!readyNetErr.ok) {
      expect(readyNetErr.error.kind).toBe('network');
    }
    expect(onDatabaseUnavailable).not.toHaveBeenCalled();

    const sessions = await api.listPlaybackSessions();
    expect(sessions).toEqual({ ok: true, data: { items: [sampleSession] }, status: 200 });

    const pending = await api.listPendingSpeakers();
    expect(pending).toEqual({
      ok: true,
      data: {
        items: [samplePending],
        serverControlFingerprint: SAMPLE_PENDING.serverControlFingerprint,
      },
      status: 200,
    });

    const directRefreshOk = await api.refreshSession();
    expect(directRefreshOk).toEqual({ ok: true, data: undefined, status: 204 });

    const directRefresh401 = await api.refreshSession();
    expect(directRefresh401.ok).toBe(false);
    expect(onSessionEnded).toHaveBeenCalledTimes(1);
    expect(onSessionEnded).toHaveBeenCalledWith('unauthenticated');

    // FR-APP-004: without an answer to the silent refresh the session may live on, so it stays (ADR 0173).
    const meDuringRefreshNetErr = await api.getMe();
    expect(meDuringRefreshNetErr.ok).toBe(false);
    if (!meDuringRefreshNetErr.ok) {
      expect(meDuringRefreshNetErr.error.kind).toBe('network');
    }
    expect(onSessionEnded).toHaveBeenCalledTimes(1);
  });
});

function sseResponse(chunks: readonly string[]): Response {
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) {
        controller.enqueue(encoder.encode(chunk));
      }
      controller.close();
    },
  });
  return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

async function readAll(stream: ReadableStream<Uint8Array>): Promise<string> {
  return new Response(stream).text();
}

describe('streamEvents', () => {
  // Verifies: CON-APP-002 (stream request: Accept, same-origin credentials, Last-Event-ID only when set)
  it('requests /events as text/event-stream and sends Last-Event-ID only when set', async () => {
    const requests: Request[] = [];
    const api = createMotifApiClient({
      fetch: async (req) => {
        requests.push(req);
        return sseResponse([': hello\n\n', 'id: 1\ndata: {"type":"resync"}\n\n']);
      },
    });

    const first = await api.streamEvents();
    expect(first.ok).toBe(true);
    if (first.ok) {
      expect(first.status).toBe(200);
      expect(await readAll(first.data)).toBe(': hello\n\nid: 1\ndata: {"type":"resync"}\n\n');
    }
    const controller = new AbortController();
    await api.streamEvents({ lastEventId: '41', signal: controller.signal });

    expect(requests).toHaveLength(2);
    expect(new URL(requests[0]!.url).pathname).toBe('/api/v1/events');
    expect(requests[0]!.method).toBe('GET');
    expect(requests[0]!.headers.get('Accept')).toBe('text/event-stream');
    expect(requests[0]!.credentials).toBe('same-origin');
    expect(requests[0]!.headers.has('Last-Event-ID')).toBe(false);
    expect(requests[1]!.headers.get('Last-Event-ID')).toBe('41');
    controller.abort();
    expect(requests[1]!.signal.aborted).toBe(true);
  });

  // Verifies: FR-APP-004 (Silent renewal: one shared refreshSession, then one retry of the stream, LU-8)
  it('renews a 401 access_expired answer through the shared refresh and retries the stream once', async () => {
    const onSessionEnded = vi.fn();
    const onAccessExpired = vi.fn();
    const paths: string[] = [];
    const lastEventIds: Array<string | null> = [];
    let refreshed = false;
    const api = createMotifApiClient({
      onSessionEnded,
      fetch: async (req) => {
        const path = new URL(req.url).pathname;
        paths.push(path);
        if (path === '/api/v1/auth/refresh') {
          refreshed = true;
          return new Response(null, { status: 204 });
        }
        lastEventIds.push(req.headers.get('Last-Event-ID'));
        if (!refreshed) {
          return errorResponse(401, 'access_expired');
        }
        return sseResponse(['id: 8\ndata: {"type":"resync"}\n\n']);
      },
    });

    const result = await api.streamEvents({ lastEventId: '7', onAccessExpired });
    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(await readAll(result.data)).toContain('id: 8');
    }
    expect(paths).toEqual(['/api/v1/events', '/api/v1/auth/refresh', '/api/v1/events']);
    expect(lastEventIds).toEqual(['7', '7']);
    expect(onAccessExpired).toHaveBeenCalledTimes(1);
    expect(onSessionEnded).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-002 (Exception: when the session ends, all sections are replaced by the sign-in screen, LU-9)
  it('ends the session on 401 unauthenticated and on a refused refresh', async () => {
    const onSessionEnded = vi.fn();
    let mode: 'unauthenticated' | 'refresh_refused' = 'unauthenticated';
    const api = createMotifApiClient({
      onSessionEnded,
      fetch: async (req) => {
        const path = new URL(req.url).pathname;
        if (path === '/api/v1/auth/refresh') {
          return errorResponse(401, 'unauthenticated');
        }
        return errorResponse(401, mode === 'unauthenticated' ? 'unauthenticated' : 'access_expired');
      },
    });

    const first = await api.streamEvents();
    expect(first.ok).toBe(false);
    if (!first.ok) {
      expect(first.error.code).toBe('unauthenticated');
    }
    expect(onSessionEnded).toHaveBeenLastCalledWith('unauthenticated');

    mode = 'refresh_refused';
    const onAccessExpired = vi.fn();
    const second = await api.streamEvents({ onAccessExpired });
    expect(second.ok).toBe(false);
    if (!second.ok) {
      expect(second.error.status).toBe(401);
    }
    expect(onAccessExpired).toHaveBeenCalledTimes(1);
    expect(onSessionEnded).toHaveBeenLastCalledWith('refresh_failed');
  });

  // Verifies: NFR-SEC-001 (Authenticated session limit: 429 too_many_streams with Retry-After readable)
  // Verifies: FR-OPS-008 (LU-11: 503 database_unavailable reaches the readiness gate)
  it('returns 429 with retryAfterSeconds and reports 503 database_unavailable to the readiness gate', async () => {
    const onDatabaseUnavailable = vi.fn();
    let next: Response = errorResponse(429, 'too_many_streams', 'Too many', undefined, {
      'Retry-After': '30',
    });
    const api = createMotifApiClient({
      onDatabaseUnavailable,
      fetch: async () => next,
    });

    const refused = await api.streamEvents();
    expect(refused.ok).toBe(false);
    if (!refused.ok) {
      expect(refused.error.status).toBe(429);
      expect(refused.error.code).toBe('too_many_streams');
      expect(refused.error.details.retryAfterSeconds).toBe(30);
    }

    next = errorResponse(503, 'database_unavailable', 'Down', { retryAfterSeconds: 5 });
    const gate = await api.streamEvents();
    expect(gate.ok).toBe(false);
    if (!gate.ok) {
      expect(gate.error.code).toBe('database_unavailable');
    }
    expect(onDatabaseUnavailable).toHaveBeenCalledWith(5);
  });

  it('returns a network error when the request fails, and an empty stream for a 200 without body', async () => {
    let fail = true;
    const api = createMotifApiClient({
      fetch: async () => {
        if (fail) {
          throw new TypeError('Failed to fetch');
        }
        return new Response(null, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
      },
    });
    const failed = await api.streamEvents();
    expect(failed.ok).toBe(false);
    if (!failed.ok) {
      expect(failed.error.kind).toBe('network');
    }
    fail = false;
    const empty = await api.streamEvents();
    expect(empty.ok).toBe(true);
    if (empty.ok) {
      expect(await readAll(empty.data)).toBe('');
    }
  });
});

describe('several tabs renew one session', () => {
  /** The server's rule of FR-AUTH-004 for one browser: the cookies are shared, and a used credential ends the session. */
  function browser() {
    let generation = 0;
    let isExpired = true;
    let isOver = false;
    const refreshes: number[] = [];
    const held: (() => void)[] = [];
    const tab = (delay: { readonly answers?: boolean } = {}) =>
      vi.fn(async (req: Request) => {
        const sent = generation;
        const isRefresh = new URL(req.url).pathname === '/api/v1/auth/refresh';
        if (delay.answers && !isRefresh && refreshes.length === 0) await new Promise<void>((resolve) => held.push(resolve));
        else await Promise.resolve();
        if (isRefresh) {
          refreshes.push(sent);
          if (sent !== generation) isOver = true;
          if (isOver) return errorResponse(401, 'unauthenticated', 'Used before');
          await Promise.resolve();
          generation += 1;
          isExpired = false;
          return new Response(null, { status: 204 });
        }
        if (isOver || sent !== generation) return errorResponse(401, 'unauthenticated', 'No session');
        return isExpired ? errorResponse(401, 'access_expired', 'Expired') : jsonResponse(200, SAMPLE_ME);
      });
    return { tab, refreshes, letGo: () => held.splice(0).forEach((resolve) => resolve()) };
  }

  /** The browser's locks, which the test environment lacks: one holder at a time, in order. */
  function giveLocks(): void {
    let last: Promise<unknown> = Promise.resolve();
    vi.stubGlobal(
      'navigator',
      Object.create(navigator, {
        locks: {
          value: {
            request: (_name: string, _options: unknown, task: () => Promise<unknown>) => {
              const run = last.then(task);
              last = run.catch(() => undefined);
              return run;
            },
          },
        },
      }) as Navigator,
    );
  }

  beforeEach(giveLocks);
  afterEach(() => {
    vi.unstubAllGlobals();
    window.localStorage.clear();
  });

  // Verifies: FR-AUTH-004, FR-APP-004
  it('renews once for all tabs whose credential ran out at the same time', async () => {
    const { tab, refreshes } = browser();
    const onSessionEnded = vi.fn();
    const tabs = [0, 1, 2].map(() => createMotifApiClient({ fetch: tab(), onSessionEnded }));
    const answers = await Promise.all(tabs.map((api) => api.getMe()));
    expect(answers.map(({ ok }) => ok)).toEqual([true, true, true]);
    expect(refreshes).toEqual([0]);
    expect(onSessionEnded).not.toHaveBeenCalled();
  });

  // Verifies: FR-AUTH-004, FR-APP-004
  it('sends a request again whose credential another tab replaced under way', async () => {
    const { tab, letGo } = browser();
    const onSessionEnded = vi.fn();
    const slow = createMotifApiClient({ fetch: tab({ answers: true }), onSessionEnded }).getMe();
    await new Promise((resolve) => setTimeout(resolve, 5));
    expect((await createMotifApiClient({ fetch: tab(), onSessionEnded }).getMe()).ok).toBe(true);
    letGo();
    expect((await slow).ok).toBe(true);
    expect(onSessionEnded).not.toHaveBeenCalled();
  });

  // Verifies: FR-AUTH-004, FR-APP-004 (BUG-168: a second renewal would send the credential the first one has used)
  it('fails a request but keeps the session while the renewal of another tab takes too long', async () => {
    // The lock is held, and the wait for it is over at once.
    const waits = vi.fn((_name: string, options: { readonly signal: AbortSignal }) =>
      Promise.reject(options.signal.reason as Error),
    );
    vi.stubGlobal('navigator', Object.create(navigator, { locks: { value: { request: waits } } }) as Navigator);
    vi.spyOn(AbortSignal, 'timeout').mockReturnValue(AbortSignal.abort(new DOMException('Too long', 'TimeoutError')));
    const { tab, refreshes } = browser();
    const onSessionEnded = vi.fn();
    const api = createMotifApiClient({ fetch: tab(), onSessionEnded });
    window.localStorage.setItem('motif.session.renewing.v1', String(Date.now() - 20_000));
    const refused = await api.getMe();
    expect(refused.ok ? null : refused.error.kind).toBe('network');
    expect(refreshes).toEqual([]);
    await expect(api.wasRenewedSince(Date.now())).rejects.toThrow('Too long');
    expect(onSessionEnded).not.toHaveBeenCalled();

    // A tab that sleeps since then holds nobody up.
    window.localStorage.setItem('motif.session.renewing.v1', String(Date.now() - 131_000));
    expect((await api.getMe()).ok).toBe(true);
    expect(refreshes).toEqual([0]);
    expect(window.localStorage.getItem('motif.session.renewing.v1')).toBeNull();
    vi.restoreAllMocks();
  });

  // Verifies: FR-APP-004
  it.each([
    ['the connection is lost', () => Promise.reject(new TypeError('Failed to fetch'))],
    ['the server is busy', () => Promise.resolve(errorResponse(429, 'rate_limited', 'Later'))],
    ['the server fails', () => Promise.resolve(errorResponse(500, 'internal_error', 'Broken'))],
  ])('keeps the session when %s at the renewal', async (_what, renewal) => {
    const onSessionEnded = vi.fn();
    const api = createMotifApiClient({
      fetch: (req: Request) =>
        new URL(req.url).pathname === '/api/v1/auth/refresh' ? renewal() : Promise.resolve(errorResponse(401, 'access_expired', 'Expired')),
      onSessionEnded,
    });
    expect((await api.getMe()).ok).toBe(false);
    expect(onSessionEnded).not.toHaveBeenCalled();
  });
});

describe('refreshSingleFlight', () => {
  // Verifies: FR-AUTH-004
  it('joins a refresh already in flight and sends one request for all callers', async () => {
    let release: (response: Response) => void = () => undefined;
    const refreshes: string[] = [];
    const fetchMock = vi.fn((req: Request) => {
      if (req.url.endsWith('/auth/refresh')) {
        refreshes.push(req.url);
        return new Promise<Response>((resolve) => (release = resolve));
      }
      return Promise.resolve(errorResponse(401, 'access_expired'));
    });
    const api = createMotifApiClient({ fetch: fetchMock });
    // A call of the client that got access_expired starts the refresh; the upload joins it.
    const apiCall = api.getMe();
    await vi.waitFor(() => expect(refreshes).toHaveLength(1));
    const joined = api.refreshSingleFlight();
    const again = api.refreshSingleFlight();
    release(new Response(null, { status: 204 }));
    expect(await joined).toBe(true);
    expect(await again).toBe(true);
    await apiCall;
    expect(refreshes).toHaveLength(1);
  });

  // Verifies: FR-AUTH-004
  it('answers false when the refresh fails', async () => {
    const onSessionEnded = vi.fn();
    const api = createMotifApiClient({
      fetch: () => Promise.resolve(errorResponse(401, 'unauthenticated')),
      onSessionEnded,
    });
    expect(await api.refreshSingleFlight()).toBe(false);
    expect(onSessionEnded).toHaveBeenCalledWith('refresh_failed');
  });
});
