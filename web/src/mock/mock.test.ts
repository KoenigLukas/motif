import { describe, expect, it, vi } from 'vitest';
import {
  ERROR_CODES,
  ERROR_CODE_STATUS,
  createMotifApiClient,
  type ErrorCode,
  type MotifApiClientOptions,
  type PlaybackSession,
} from '../api';
import {
  assertContractFetchResponse,
  assertContractResponse,
  prepareContractValidator,
  validateContractResponse,
} from './contractValidator';
import {
  ANNA_USER,
  DEFAULT_SLOW_LOAD_DELAY_MS,
  KITCHEN_PLAYBACK_SESSION,
  LENA_ADMIN,
  MOCK_IDS,
  MOCK_SCENARIO_NAMES,
  SERVER_CONTROL_FINGERPRINT,
  getScenarioConfig,
  isMockScenarioName,
} from './scenarios';
import { allowInvalidRequests } from './uncheckedRequests';
import { createMockControlHandle, normalizeFaultPath, resolveScenarioFromSearch } from './store';
import { mockServerLifecycle } from '../test/mockApp';

const { store, controls } = mockServerLifecycle('user', {
  beforeAll: () => {
    // One-off contract setup (YAML parsing, Ajv compilation) belongs to the file, not to the
    // first test that validates a response; charged to that test it timed out under load.
    prepareContractValidator();
  },
  afterEach: () => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  },
});

const OPERATION_BY_ROUTE: Readonly<Record<string, string>> = {
  'GET /api/v1/health/ready': 'getReadiness',
  'GET /api/v1/me': 'getMe',
  'POST /api/v1/auth/refresh': 'refreshSession',
  'POST /api/v1/auth/logout': 'logout',
  'POST /api/v1/auth/login': 'login',
  'GET /api/v1/playback/sessions': 'listPlaybackSessions',
  'GET /api/v1/pending-speakers': 'listPendingSpeakers',
};

function createContractCheckedClient(options?: Omit<MotifApiClientOptions, 'fetch'>) {
  const checkedFetch = async (request: Request): Promise<Response> => {
    const response = await globalThis.fetch(request);
    const key = `${request.method.toUpperCase()} ${new URL(request.url).pathname}`;
    const operationId = OPERATION_BY_ROUTE[key];
    if (!operationId) {
      throw new Error(`Unexpected unmapped API call in C0 test: ${key}`);
    }
    await assertContractFetchResponse(operationId, response);
    return response;
  };

  return createMotifApiClient({
    ...options,
    fetch: checkedFetch,
  });
}

async function rawApiRequest(
  path: string,
  operationId: string,
  init?: RequestInit,
): Promise<{ readonly response: Response; readonly body: unknown }> {
  const response = await globalThis.fetch(`http://localhost:3000/api/v1${path}`, init);
  const body = await assertContractFetchResponse(operationId, response);
  return { response, body };
}

describe('OpenAPI 3.1 contract response validator', () => {
  // Verifies: CON-APP-003
  it('catches undeclared response fields, invalid ErrorCode values, malformed UUIDs, and status mismatches', () => {
    const extraFieldResult = validateContractResponse({
      operationId: 'getMe',
      status: 200,
      contentType: 'application/json',
      body: {
        ...ANNA_USER,
        undeclaredDriftField: 'should-fail',
      },
    });
    expect(extraFieldResult.valid).toBe(false);
    expect(extraFieldResult.operationId).toBe('getMe');
    expect(extraFieldResult.errors.join(' ')).toMatch(/undeclaredDriftField|additional|unevaluated/i);

    expect(() =>
      assertContractResponse({
        operationId: 'getMe',
        status: 200,
        body: {
          ...ANNA_USER,
          undeclaredDriftField: 'should-fail',
        },
      }),
    ).toThrow(/getMe/);

    const badUuidResult = validateContractResponse({
      operationId: 'getMe',
      status: 200,
      body: {
        ...ANNA_USER,
        id: 'not-a-uuid',
      },
    });
    expect(badUuidResult.valid).toBe(false);
    expect(badUuidResult.operationId).toBe('getMe');
    expect(badUuidResult.errors.join(' ')).toMatch(/uuid/i);

    const invalidErrorCodeResult = validateContractResponse({
      operationId: 'getMe',
      status: 401,
      body: {
        error: {
          code: 'not_in_catalogue',
          message: 'Unknown code',
        },
      },
    });
    expect(invalidErrorCodeResult.valid).toBe(false);
    expect(invalidErrorCodeResult.operationId).toBe('getMe');

    const statusMismatchResult = validateContractResponse({
      operationId: 'getMe',
      status: 401,
      body: {
        error: {
          code: 'forbidden',
          message: 'Wrong status for forbidden',
        },
      },
    });
    expect(statusMismatchResult.valid).toBe(false);
    expect(statusMismatchResult.errors.join(' ')).toMatch(/403/);

    const nonEmpty204Result = validateContractResponse({
      operationId: 'logout',
      status: 204,
      body: { ok: true },
    });
    expect(nonEmpty204Result.valid).toBe(false);
    expect(nonEmpty204Result.operationId).toBe('logout');

    const badStatusResult = validateContractResponse({
      operationId: 'refreshSession',
      status: 200,
      body: {},
    });
    expect(badStatusResult.valid).toBe(false);
    expect(badStatusResult.operationId).toBe('refreshSession');

    const badFingerprintResult = validateContractResponse({
      operationId: 'listPendingSpeakers',
      status: 200,
      body: {
        items: [],
        serverControlFingerprint: 'sha256:not-64-hex',
      },
    });
    expect(badFingerprintResult.valid).toBe(false);
    expect(badFingerprintResult.operationId).toBe('listPendingSpeakers');

    const badReadinessResult = validateContractResponse({
      operationId: 'getReadiness',
      status: 503,
      body: { ready: false, database: 'broken' },
    });
    expect(badReadinessResult.valid).toBe(false);
    expect(badReadinessResult.operationId).toBe('getReadiness');

    const badRetryAfterHeader = validateContractResponse({
      operationId: 'getMe',
      status: 503,
      headers: { 'Retry-After': 'not-a-number' },
      body: {
        error: {
          code: 'database_unavailable',
          message: 'DB down',
          details: { retryAfterSeconds: 5 },
        },
      },
    });
    expect(badRetryAfterHeader.valid).toBe(false);
    expect(badRetryAfterHeader.operationId).toBe('getMe');
  });
});

describe('MSW App API mock handlers and contract conformance', () => {
  // Verifies: FR-AUDIO-021
  it('takes size=small of a library cover with its own ETag and refuses any other size', async () => {
    allowInvalidRequests();
    store.reset('queue-covers');
    const session = await globalThis.fetch(`http://localhost:3000/api/v1/playback/sessions/${MOCK_IDS.patioFileSession}`);
    const { libraryId, itemId } = ((await session.json()) as PlaybackSession).file!.cover!;
    const get = (query: string) => globalThis.fetch(`http://localhost:3000/api/v1/libraries/${libraryId}/covers/${itemId}${query}`);
    const [stored, small] = [await get(''), await get('?size=small')];
    expect([stored.status, small.status]).toEqual([200, 200]);
    expect(small.headers.get('ETag')).not.toBe(stored.headers.get('ETag'));
    for (const query of ['?size=', '?size=large']) {
      expect((await rawApiRequest(`/libraries/${libraryId}/covers/${itemId}${query}`, 'getLibraryCover')).response.status).toBe(400);
    }
  });

  // Verifies: CON-APP-003, IR-SYS-001, IR-SEC-001
  it('validates all C0 handlers and error envelopes against app-api.yaml and common.yaml', async () => {
    allowInvalidRequests();
    // getReadiness: 200 and 503
    const ready200 = await rawApiRequest('/health/ready', 'getReadiness');
    expect(ready200.response.status).toBe(200);
    expect(ready200.body).toEqual({ ready: true, database: 'reachable' });

    store.reset('not-ready');
    const ready503 = await rawApiRequest('/health/ready', 'getReadiness');
    expect(ready503.response.status).toBe(503);
    expect(ready503.body).toEqual({ ready: false, database: 'unreachable' });

    // getMe: 200 user, 200 admin, 401 access_expired, 401 unauthenticated, 503 database_unavailable
    store.reset('user');
    const meUser = await rawApiRequest('/me', 'getMe');
    expect(meUser.response.status).toBe(200);
    expect(meUser.body).toEqual(ANNA_USER);

    store.reset('admin');
    const meAdmin = await rawApiRequest('/me', 'getMe');
    expect(meAdmin.response.status).toBe(200);
    expect(meAdmin.body).toEqual(LENA_ADMIN);

    store.reset('access-expired');
    const meExpired = await rawApiRequest('/me', 'getMe');
    expect(meExpired.response.status).toBe(401);
    expect(meExpired.body).toMatchObject({
      error: { code: 'access_expired' satisfies ErrorCode },
    });

    store.reset('signed-out');
    const meSignedOut = await rawApiRequest('/me', 'getMe');
    expect(meSignedOut.response.status).toBe(401);
    expect(meSignedOut.body).toMatchObject({
      error: { code: 'unauthenticated' satisfies ErrorCode },
    });

    store.reset('database-unavailable');
    const meDbDown = await rawApiRequest('/me', 'getMe');
    expect(meDbDown.response.status).toBe(ERROR_CODE_STATUS.database_unavailable);
    expect(meDbDown.response.headers.get('Retry-After')).toBe('5');
    expect(meDbDown.body).toMatchObject({
      error: {
        code: 'database_unavailable' satisfies ErrorCode,
        details: { retryAfterSeconds: 5 },
      },
    });

    // refreshSession: 204 and 401
    store.reset('access-expired');
    const refreshOk = await rawApiRequest('/auth/refresh', 'refreshSession', { method: 'POST' });
    expect(refreshOk.response.status).toBe(204);
    expect(refreshOk.body).toBeUndefined();
    const meAfterRefresh = await rawApiRequest('/me', 'getMe');
    expect(meAfterRefresh.response.status).toBe(200);

    store.reset('refresh-fails');
    const refreshFail = await rawApiRequest('/auth/refresh', 'refreshSession', { method: 'POST' });
    expect(refreshFail.response.status).toBe(401);
    expect(refreshFail.body).toMatchObject({
      error: { code: 'unauthenticated' satisfies ErrorCode },
    });

    // logout: 204 and 401
    store.reset('user');
    const logoutOk = await rawApiRequest('/auth/logout', 'logout', { method: 'POST' });
    expect(logoutOk.response.status).toBe(204);
    expect(logoutOk.body).toBeUndefined();

    const logoutAgain = await rawApiRequest('/auth/logout', 'logout', { method: 'POST' });
    expect(logoutAgain.response.status).toBe(401);
    expect(logoutAgain.body).toMatchObject({
      error: { code: 'unauthenticated' satisfies ErrorCode },
    });

    // login: 400 invalid_content_type, 400 invalid_request, 400 validation_failed, 401 invalid_credentials, 200 Me
    store.reset('signed-out');
    const loginWrongContentType = await rawApiRequest('/auth/login', 'login', {
      method: 'POST',
      headers: { 'Content-Type': 'text/plain' },
      body: 'username=anna&password=secret',
    });
    expect(loginWrongContentType.response.status).toBe(400);
    expect(loginWrongContentType.body).toMatchObject({
      error: { code: 'invalid_content_type' satisfies ErrorCode },
    });

    const loginMalformedJson = await rawApiRequest('/auth/login', 'login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{not-json',
    });
    expect(loginMalformedJson.response.status).toBe(400);
    expect(loginMalformedJson.body).toMatchObject({
      error: { code: 'invalid_request' satisfies ErrorCode },
    });

    const loginValidationFailed = await rawApiRequest('/auth/login', 'login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: '', password: '' }),
    });
    expect(loginValidationFailed.response.status).toBe(400);
    expect(loginValidationFailed.body).toEqual({
      error: {
        code: 'validation_failed',
        message: expect.any(String),
        details: {
          fields: [
            { field: '/username', problem: 'required' },
            { field: '/password', problem: 'required' },
          ],
        },
      },
    });

    const loginUnknownUser = await rawApiRequest('/auth/login', 'login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: 'unknown', password: 'secret' }),
    });
    expect(loginUnknownUser.response.status).toBe(401);
    expect(loginUnknownUser.body).toMatchObject({
      error: { code: 'invalid_credentials' satisfies ErrorCode },
    });

    const loginWrongPass = await rawApiRequest('/auth/login', 'login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: 'anna', password: 'wrong' }),
    });
    expect(loginWrongPass.response.status).toBe(401);
    expect(loginWrongPass.body).toMatchObject({
      error: { code: 'invalid_credentials' satisfies ErrorCode },
    });

    const loginAnna = await rawApiRequest('/auth/login', 'login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: 'ANNA', password: 'valid-password' }),
    });
    expect(loginAnna.response.status).toBe(200);
    expect(loginAnna.body).toEqual(ANNA_USER);

    const loginLena = await rawApiRequest('/auth/login', 'login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: 'lena', password: 'valid-password' }),
    });
    expect(loginLena.response.status).toBe(200);
    expect(loginLena.body).toEqual(LENA_ADMIN);

    // listPlaybackSessions: 200 user, admin, multi-session, empty, admin-empty
    store.reset('user');
    const sessionsUser = await rawApiRequest('/playback/sessions', 'listPlaybackSessions');
    expect(sessionsUser.response.status).toBe(200);
    expect(sessionsUser.body).toEqual({
      items: [
        {
          ...KITCHEN_PLAYBACK_SESSION,
          controls: ['pause', 'resume', 'next', 'previous'],
          // Use on the room is not Use on its speaker (D-268).
          canControl: true,
          members: KITCHEN_PLAYBACK_SESSION.members.map((member) => ({ ...member, canSetVolume: false })),
        },
      ],
    });

    store.reset('waiting-bluetooth');
    const sessionsWaiting = await rawApiRequest('/playback/sessions', 'listPlaybackSessions');
    expect(sessionsWaiting.body).toMatchObject({
      items: [{
        id: KITCHEN_PLAYBACK_SESSION.id,
        sourceStatus: 'waiting',
        sourceDeadlineAt: '2026-11-19T12:02:00Z',
        members: [{ status: 'playing' }],
      }],
    });

    store.reset('admin');
    const sessionsAdmin = await rawApiRequest('/playback/sessions', 'listPlaybackSessions');
    expect(sessionsAdmin.response.status).toBe(200);
    expect((sessionsAdmin.body as { items: unknown[] }).items).toHaveLength(2);

    store.reset('empty');
    const sessionsEmpty = await rawApiRequest('/playback/sessions', 'listPlaybackSessions');
    expect(sessionsEmpty.response.status).toBe(200);
    expect(sessionsEmpty.body).toEqual({ items: [] });

    // listPendingSpeakers: 200 admin, 200 admin-empty, 403 standard user
    store.reset('admin');
    const pendingAdmin = await rawApiRequest('/pending-speakers', 'listPendingSpeakers');
    expect(pendingAdmin.response.status).toBe(200);
    expect(pendingAdmin.body).toMatchObject({
      serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    });
    expect((pendingAdmin.body as { items: unknown[] }).items).toHaveLength(2);

    store.reset('admin-empty');
    const pendingAdminEmpty = await rawApiRequest('/pending-speakers', 'listPendingSpeakers');
    expect(pendingAdminEmpty.response.status).toBe(200);
    expect(pendingAdminEmpty.body).toEqual({
      items: [],
      serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
    });

    store.reset('user');
    const pendingForbidden = await rawApiRequest('/pending-speakers', 'listPendingSpeakers');
    expect(pendingForbidden.response.status).toBe(403);
    expect(pendingForbidden.body).toMatchObject({
      error: { code: 'forbidden' satisfies ErrorCode },
    });
  });

  // Verifies: IR-SEC-001, IR-SEC-003
  it('enforces single ErrorResponse envelope and normative HTTP status mapping for injected error codes', async () => {
    const injections: ReadonlyArray<{
      readonly path: string;
      readonly operationId: string;
      readonly code: ErrorCode;
    }> = [
      { path: '/pending-speakers', operationId: 'listPendingSpeakers', code: 'forbidden' },
      { path: '/me', operationId: 'getMe', code: 'internal_error' },
      { path: '/me', operationId: 'getMe', code: 'rate_limited' },
      { path: '/me', operationId: 'getMe', code: 'database_unavailable' },
    ];
    for (const item of injections) {
      expect(ERROR_CODES).toContain(item.code);
      store.setFault(item.path, { kind: 'error', code: item.code, once: true });
      const { response, body } = await rawApiRequest(item.path, item.operationId);
      expect(response.status).toBe(ERROR_CODE_STATUS[item.code]);
      expect(body).toMatchObject({
        error: {
          code: item.code,
          message: expect.any(String),
        },
      });
    }
  });

  // Verifies: FR-SPKR-009, FR-PERM-003, FR-PERM-007 (D-206); positions under the room, and each source's own flags
  it('sets and clears positions on a room plan with the 400, 403, 404 and 409 answers, and flags each right source', async () => {
    store.reset('room-plan');
    const { atticRoom, kitchenRoom, patioRoom, atticRadioSpeaker, atticLampSpeaker, deckSpeaker, kitchenSpeaker } = MOCK_IDS;
    const at = (roomId: string, speakerId: string) => `/rooms/${roomId}/plan/positions/${speakerId}`;
    const put = (roomId: string, speakerId: string, point: { x: number; y: number }) =>
      rawApiRequest(at(roomId, speakerId), 'setRoomSpeakerPosition', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(point),
      });
    const placed = await put(atticRoom, atticRadioSpeaker, { x: 100, y: 50 });
    expect(placed.response.status).toBe(200);
    expect(placed.body).toEqual({ x: 100, y: 50 });
    expect((await put(atticRoom, atticRadioSpeaker, { x: 700, y: 0 })).body).toMatchObject({
      error: { code: 'validation_failed', details: { fields: [{ field: '/x', problem: 'out_of_range' }] } },
    });
    // Deck stands in the Patio: another device moved it, so the Attic plan refuses it.
    const elsewhere = await put(atticRoom, deckSpeaker, { x: 1, y: 1 });
    expect(elsewhere.response.status).toBe(409);
    expect(elsewhere.body).toMatchObject({ error: { code: 'speaker_not_in_room' } });
    expect((await put(kitchenRoom, kitchenSpeaker, { x: 1, y: 1 })).response.status).toBe(403);
    expect((await put(patioRoom, deckSpeaker, { x: 1, y: 1 })).response.status).toBe(404);
    // BUG-041: the server checks the plan last, so a speaker from another room is 409 even where no plan exists.
    expect((await put(patioRoom, atticRadioSpeaker, { x: 1, y: 1 })).body).toMatchObject({ error: { code: 'speaker_not_in_room' } });
    const cleared = await rawApiRequest(at(atticRoom, atticLampSpeaker), 'clearRoomSpeakerPosition', { method: 'DELETE' });
    expect(cleared.response.status).toBe(204);
    expect(store.getRoomPlan(atticRoom)?.positions.has(atticLampSpeaker)).toBe(false);
    const clearElsewhere = await rawApiRequest(at(atticRoom, deckSpeaker), 'clearRoomSpeakerPosition', { method: 'DELETE' });
    expect(clearElsewhere.response.status).toBe(409);

    const rights = await rawApiRequest(`/users/${MOCK_IDS.annaUser}/rights`, 'getUserRights');
    const speakers = (rights.body as { effective: { speakers: { itemId: string; via: unknown[] }[] } }).effective.speakers;
    expect(speakers.find((entry) => entry.itemId === atticLampSpeaker)?.via).toEqual([
      { source: 'direct', use: true, manage: true },
      { source: 'room', id: atticRoom, use: true, manage: false },
    ]);
  });

  // Verifies: FR-AUDIO-005 (BUG-087: applied to the running session under an unchanged master; refused while offline)
  it('applies a saved volume to the running session and refuses it for an offline speaker', async () => {
    store.reset('speaker-groups-admin');
    const { gardenSession, atticLampSpeaker } = MOCK_IDS;
    const session = store.getPlaybackSessions().find((entry) => entry.id === gardenSession);
    const member = session?.members.find((entry) => entry.speaker.id === atticLampSpeaker);
    expect(member).toBeDefined();
    const save = (savedVolume: number) =>
      rawApiRequest(`/speakers/${atticLampSpeaker}`, 'updateSpeaker', {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ savedVolume }),
      });
    expect((await save(20)).body).toMatchObject({
      savedVolume: 20,
      playback: { sessionVolume: { individualVolume: 20, outputVolume: 10 } },
    });
    expect(member).toMatchObject({ individualVolume: 20, outputVolume: 10 });
    expect(session?.masterVolume).toBe(50);

    store.setSpeakerOnline(atticLampSpeaker, false);
    const refused = await save(70);
    expect(refused.response.status).toBe(409);
    expect(refused.body).toMatchObject({ error: { code: 'speaker_offline', details: { speakerIds: [atticLampSpeaker] } } });
    expect(store.findSpeaker(atticLampSpeaker)?.savedVolume).toBe(20);
  });

  // Verifies: DR-ROOM-001, DR-GRP-001 (D-236: omitted keeps the symbol, null clears it, an unknown value is refused, a non-string is a malformed body)
  it('stores the symbol of rooms and speaker groups with the contract rules', async () => {
    allowInvalidRequests();
    store.reset('admin');
    const send = (path: string, operationId: string, method: string, body: unknown) =>
      rawApiRequest(path, operationId, {
        method,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
    const created = await send('/rooms', 'createRoom', 'POST', { name: 'Cellar', symbol: 'stairs_down' });
    expect(created.response.status).toBe(201);
    const roomPath = `/rooms/${(created.body as { id: string }).id}`;
    expect(created.body).toMatchObject({ symbol: 'stairs_down' });
    expect((await send(roomPath, 'updateRoom', 'PATCH', { name: 'Wine cellar' })).body).toMatchObject({ symbol: 'stairs_down' });
    expect((await send(roomPath, 'updateRoom', 'PATCH', { symbol: null })).body).toMatchObject({ symbol: null });
    expect((await send('/rooms', 'createRoom', 'POST', { name: 'Plain' })).body).toMatchObject({ symbol: null });
    const groupPath = `/speaker-groups/${MOCK_IDS.eveningSpeakerGroup}`;
    expect((await send(groupPath, 'updateSpeakerGroup', 'PATCH', { symbol: 'music' })).body).toMatchObject({ symbol: 'music' });
    expect((await rawApiRequest(groupPath, 'getSpeakerGroup')).body).toMatchObject({ symbol: 'music' });
    for (const [path, operationId, method] of [
      ['/rooms', 'createRoom', 'POST'],
      [roomPath, 'updateRoom', 'PATCH'],
      ['/speaker-groups', 'createSpeakerGroup', 'POST'],
      [groupPath, 'updateSpeakerGroup', 'PATCH'],
    ] as const) {
      const refused = await send(path, operationId, method, { name: 'Rocket room', symbol: 'rocket' });
      expect(refused.response.status, path).toBe(400);
      expect(refused.body, path).toMatchObject({
        error: { code: 'validation_failed', details: { fields: [{ field: '/symbol', problem: 'unknown_value' }] } },
      });
      // A non-string symbol fails the server's strict decoder before any rule (requestError).
      const malformed = await send(path, operationId, method, { name: '', symbol: 42 });
      expect(malformed.response.status, path).toBe(400);
      expect(malformed.body, path).toMatchObject({ error: { code: 'invalid_request' } });
    }
    expect((await rawApiRequest(groupPath, 'getSpeakerGroup')).body).toMatchObject({ symbol: 'music' });
  });
});

describe('createMotifApiClient + createMockServer integration flows', () => {
  // Verifies: FR-APP-004
  it('silently refreshes access-expired and succeeds on retry without ending session', async () => {
    store.reset('access-expired');
    const onSessionEnded = vi.fn();
    const api = createContractCheckedClient({ onSessionEnded });

    const meRes = await api.getMe();
    expect(meRes).toEqual({ ok: true, data: ANNA_USER, status: 200 });
    expect(onSessionEnded).not.toHaveBeenCalled();
    expect(store.getState().authState).toBe('authenticated');
  });

  // Verifies: FR-APP-004
  it('ends session via onSessionEnded(refresh_failed) when refresh-fails scenario rejects refresh', async () => {
    store.reset('refresh-fails');
    const onSessionEnded = vi.fn();
    const api = createContractCheckedClient({ onSessionEnded });

    const meRes = await api.getMe();
    expect(meRes.ok).toBe(false);
    if (!meRes.ok) {
      expect(meRes.error.code).toBe('unauthenticated');
      expect(meRes.error.detailsText).toBe('Code: unauthenticated');
    }
    expect(onSessionEnded).toHaveBeenCalledTimes(1);
    expect(onSessionEnded).toHaveBeenCalledWith('refresh_failed');
  });

  // Verifies: FR-OPS-008
  it('handles not-ready 503 recovery when store becomes ready and database-unavailable Retry-After 5', async () => {
    store.reset('not-ready');
    const onDatabaseUnavailable = vi.fn();
    const api = createContractCheckedClient({ onDatabaseUnavailable });

    const notReadyRes = await api.getReadiness();
    expect(notReadyRes).toEqual({
      ok: true,
      data: { ready: false, database: 'unreachable' },
      status: 503,
    });
    expect(onDatabaseUnavailable).not.toHaveBeenCalled();

    store.setReady(true);
    const readyRes = await api.getReadiness();
    expect(readyRes).toEqual({
      ok: true,
      data: { ready: true, database: 'reachable' },
      status: 200,
    });
    const meAfterReady = await api.getMe();
    expect(meAfterReady).toEqual({ ok: true, data: ANNA_USER, status: 200 });

    store.reset('database-unavailable');
    const readinessWhileFaulted = await api.getReadiness();
    expect(readinessWhileFaulted).toEqual({
      ok: true,
      data: { ready: true, database: 'reachable' },
      status: 200,
    });

    const dbDownMe = await api.getMe();
    expect(dbDownMe.ok).toBe(false);
    if (!dbDownMe.ok) {
      expect(dbDownMe.error.code).toBe('database_unavailable');
      expect(dbDownMe.error.details.retryAfterSeconds).toBe(5);
    }
    expect(onDatabaseUnavailable).toHaveBeenCalledTimes(1);
    expect(onDatabaseUnavailable).toHaveBeenCalledWith(5);
  });

  // Verifies: FR-APP-013
  it('supports offline-signout network failure and online sign-out state transition', async () => {
    store.reset('offline-signout');
    const onSessionEnded = vi.fn();
    const api = createContractCheckedClient({ onSessionEnded });

    const offlineLogout = await api.logout();
    expect(offlineLogout.ok).toBe(false);
    if (!offlineLogout.ok) {
      expect(offlineLogout.error.kind).toBe('network');
      expect(offlineLogout.error.displayClass).toBe('network_failure');
    }

    store.setLogoutBehavior('succeed');
    const onlineLogout = await api.logout();
    expect(onlineLogout).toEqual({ ok: true, data: undefined, status: 204 });

    const postLogoutMe = await api.getMe();
    expect(postLogoutMe.ok).toBe(false);
    expect(onSessionEnded).toHaveBeenCalledWith('unauthenticated');
  });

  // Verifies: FR-APP-003
  it('returns 403 forbidden and notifies onForbidden for standard user calling listPendingSpeakers', async () => {
    store.reset('forbidden');
    const onForbidden = vi.fn();
    const api = createContractCheckedClient({ onForbidden });

    const pendingRes = await api.listPendingSpeakers();
    expect(pendingRes.ok).toBe(false);
    if (!pendingRes.ok) {
      expect(pendingRes.error.status).toBe(403);
      expect(pendingRes.error.code).toBe('forbidden');
    }
    expect(onForbidden).toHaveBeenCalledTimes(1);
    expect(onForbidden).toHaveBeenCalledWith('/pending-speakers');
  });

  // Verifies: CON-APP-003
  it('exercises network-error, multi-session, admin-empty, and slow-load delay/abort scenarios', async () => {
    store.reset('network-error');
    const api = createContractCheckedClient();

    expect((await api.getMe()).ok).toBe(true);
    const netErrSessions = await api.listPlaybackSessions();
    expect(netErrSessions.ok).toBe(false);
    if (!netErrSessions.ok) {
      expect(netErrSessions.error.kind).toBe('network');
    }

    store.reset('multi-session');
    const multiSessions = await api.listPlaybackSessions();
    expect(multiSessions.ok).toBe(true);
    if (multiSessions.ok) {
      expect(multiSessions.data.items).toHaveLength(2);
    }

    store.reset('admin-empty');
    const adminEmptyPending = await api.listPendingSpeakers();
    expect(adminEmptyPending).toEqual({
      ok: true,
      data: {
        items: [],
        serverControlFingerprint: SERVER_CONTROL_FINGERPRINT,
      },
      status: 200,
    });

    store.reset('slow-load');
    expect(store.getState().delayMs).toBe(DEFAULT_SLOW_LOAD_DELAY_MS);
    vi.useFakeTimers();
    let settled = false;
    const delayedPromise = api.listPlaybackSessions().then((res) => {
      settled = true;
      return res;
    });
    await vi.advanceTimersByTimeAsync(11_000);
    expect(settled).toBe(false);
    await vi.advanceTimersByTimeAsync(1_500);
    const delayedRes = await delayedPromise;
    expect(settled).toBe(true);
    expect(delayedRes.ok).toBe(true);

    vi.useRealTimers();
    store.setDelayMs(12_000);
    const controller = new AbortController();
    const abortedPromise = api.listPlaybackSessions({ signal: controller.signal });
    controller.abort();
    const abortedRes = await abortedPromise;
    expect(abortedRes.ok).toBe(false);
    if (!abortedRes.ok) {
      expect(abortedRes.error.kind).toBe('network');
    }
  });

  // Verifies: NFR-APP-002 (a waiting state can be shown for the rooms and room plan reads and changes)
  it('delays every room and room plan route and stops on an abort before changing anything', async () => {
    store.reset('admin');
    const id = '0190aaaa-bbbb-7ccc-8ddd-eeeeeeeeeeee';
    const plan = `/rooms/${id}/plan`;
    const routes: [string, string, object?][] = [
      ['GET', '/rooms'],
      ['POST', '/rooms', { name: 'Delayed room' }],
      ['GET', `/rooms/${id}`],
      ['PATCH', `/rooms/${id}`, { name: 'Other' }],
      ['DELETE', `/rooms/${id}`],
      ['POST', `/rooms/${id}/members`, { addSpeakerIds: [id] }],
      ['GET', plan],
      ['PUT', plan, { width: 400, height: 300 }],
      ['DELETE', plan],
      ['PUT', `${plan}/positions/${id}`, { x: 1, y: 1 }],
      ['DELETE', `${plan}/positions/${id}`],
    ];
    const send = (method: string, path: string, body?: object, signal?: AbortSignal) =>
      globalThis.fetch(`http://localhost:3000/api/v1${path}`, {
        method,
        signal,
        headers: body ? { 'Content-Type': 'application/json' } : undefined,
        body: body ? JSON.stringify(body) : undefined,
      });

    vi.useFakeTimers();
    store.setDelayMs(5_000);
    let settled = 0;
    const answers = routes.map(([method, path, body]) =>
      send(method, path, body).then((response) => {
        settled += 1;
        return response.status;
      }),
    );
    await vi.advanceTimersByTimeAsync(4_000);
    expect(settled).toBe(0);
    await vi.advanceTimersByTimeAsync(1_500);
    expect(await Promise.all(answers)).toHaveLength(routes.length);

    const before = store.rooms.length;
    const controller = new AbortController();
    const aborted = send('POST', '/rooms', { name: 'Abandoned room' }, controller.signal).catch(() => 'aborted');
    await vi.advanceTimersByTimeAsync(100);
    controller.abort();
    await vi.advanceTimersByTimeAsync(6_000);
    expect(await aborted).toBe('aborted');
    expect(store.rooms).toHaveLength(before);
  });
});

describe('MockStore scenarios and controls', () => {
  // Verifies: FR-PLAY-007 (Song of a phone)
  it('sets, changes and clears the song of a phone without raising the incarnation', async () => {
    store.reset('playback');
    const read = async () => {
      const { body } = await rawApiRequest(`/playback/sessions/${MOCK_IDS.kitchenSession}`, 'getPlaybackSession');
      return body as PlaybackSession;
    };
    const { incarnation } = await read();
    const songs = [{ title: 'Glass Harbour', artist: 'Mock Duo' }, { title: 'Paper Moons' }, { artist: 'Mock Duo' }];
    for (const song of songs) {
      controls.setBluetoothTrack(MOCK_IDS.kitchenSession, song);
      expect(await read()).toMatchObject({ incarnation, bluetoothTrack: song });
    }
    expect((await read()).bluetoothTrack).toEqual({ artist: 'Mock Duo' });
    controls.setBluetoothTrack(MOCK_IDS.kitchenSession, {});
    expect(await read()).not.toHaveProperty('bluetoothTrack');

    controls.setBluetoothTrack(MOCK_IDS.kitchenSession, { title: 'Paper Moons' });
    controls.setSessionState(MOCK_IDS.kitchenSession, { sourceStatus: 'reconnect_wait' });
    expect(await read()).not.toHaveProperty('bluetoothTrack');
    expect(() => controls.setBluetoothTrack(MOCK_IDS.kitchenSession, { title: 'Paper Moons' })).toThrow(RangeError);

    // A session that is stopping names no song, although its phone is still connected.
    controls.setSessionState(MOCK_IDS.kitchenSession, { sourceStatus: 'connected' });
    controls.setBluetoothTrack(MOCK_IDS.kitchenSession, { title: 'Paper Moons' });
    controls.setSessionState(MOCK_IDS.kitchenSession, { lifecycle: 'stopping' });
    const stopping = await read();
    expect(stopping).toMatchObject({ lifecycle: 'stopping', sourceStatus: 'connected' });
    expect(stopping).not.toHaveProperty('bluetoothTrack');
    expect(() => controls.setBluetoothTrack(MOCK_IDS.kitchenSession, { title: 'Paper Moons' })).toThrow(RangeError);
    store.reset('playback');
  });

  it('exposes distinct scenario presets and validates store helpers', () => {
    expect(new Set(MOCK_SCENARIO_NAMES).size).toBe(MOCK_SCENARIO_NAMES.length);
    for (const name of MOCK_SCENARIO_NAMES) {
      expect(isMockScenarioName(name)).toBe(true);
      const cfg = getScenarioConfig(name);
      expect(cfg.currentUser).toBeDefined();
    }
    expect(isMockScenarioName('unknown-scenario')).toBe(false);

    expect(normalizeFaultPath('/api/v1/playback/sessions/')).toBe('/playback/sessions');
    expect(normalizeFaultPath('me')).toBe('/me');
    expect(normalizeFaultPath('*')).toBe('*');

    expect(() => store.setDelayMs(-1)).toThrow(RangeError);
    expect(() => store.setDelayMs(Number.NaN)).toThrow(RangeError);

    store.reset('admin');
    expect(store.getScenario()).toBe('admin');
    store.setUser(ANNA_USER);
    store.setRefreshBehavior('fail_unauthenticated');
    store.setFault('/me', { kind: 'network', once: true });
    expect(store.getState().faults['/me']).toEqual({ kind: 'network', once: true });
    store.setFault('/me', null);
    expect(store.getState().faults['/me']).toBeUndefined();
    store.reset();
    expect(store.getState().currentUser).toEqual(LENA_ADMIN);

    expect(resolveScenarioFromSearch('?mockScenario=admin')).toBe('admin');
    expect(resolveScenarioFromSearch('?mockScenario=not-a-scenario')).toBe('user');
    expect(resolveScenarioFromSearch('')).toBe('user');

    const controls = createMockControlHandle(store);
    controls.setScenario('empty');
    expect(controls.getScenario()).toBe('empty');
    controls.setReady(false);
    controls.setAuthState('access_expired');
    controls.setLogoutBehavior('network_error');
    controls.setDelayMs(250);
    expect(controls.getState()).toMatchObject({
      scenario: 'empty',
      ready: false,
      authState: 'access_expired',
      logoutBehavior: 'network_error',
      delayMs: 250,
    });
    controls.reset();
    expect(controls.getState()).toMatchObject({
      scenario: 'empty',
      ready: true,
      authState: 'authenticated',
      logoutBehavior: 'succeed',
      delayMs: 0,
    });
  });
});
