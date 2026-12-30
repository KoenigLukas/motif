import { describe, expect, it, vi } from 'vitest';
import { uploadLibraryFile } from './upload';
import { FakeXhr, errorBody, makeFile } from './uploadTestSupport';

function setup() {
  const requests: FakeXhr[] = [];
  const createRequest = () => {
    const xhr = new FakeXhr();
    requests.push(xhr);
    return xhr.asXhr();
  };
  return { requests, createRequest };
}

const STORED = { itemId: 'item-1', name: 'Moon.flac', role: 'audio' };

describe('uploadLibraryFile', () => {
  // Verifies: FR-AUDIO-018
  it('posts the raw file with the query, the content type and the progress callback', async () => {
    const { requests, createRequest } = setup();
    const file = makeFile('Moon & Sun.flac', 100);
    const onProgress = vi.fn();
    const promise = uploadLibraryFile('lib 1', 'folder-1', file, { createRequest, onProgress });
    const xhr = requests[0]!;
    expect(xhr.method).toBe('POST');
    expect(xhr.url).toBe('/api/v1/libraries/lib%201/files?folderId=folder-1&name=Moon+%26+Sun.flac');
    expect(xhr.headers['Content-Type']).toBe('application/octet-stream');
    expect(xhr.withCredentials).toBe(true);
    expect(xhr.sent).toBe(file);
    xhr.progress(40, 100);
    xhr.respond(201, STORED);
    expect(await promise).toEqual({ ok: true, data: STORED, status: 201 });
    expect(onProgress).toHaveBeenCalledWith(40, 100);
  });

  // Verifies: FR-AUDIO-018
  it('omits folderId for the library root', async () => {
    const { requests, createRequest } = setup();
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), { createRequest });
    expect(requests[0]!.url).toBe('/api/v1/libraries/lib/files?name=a.wav');
    requests[0]!.respond(201, STORED);
    await promise;
  });

  // Verifies: FR-AUDIO-018
  it('aborts the request when the signal fires and reports it as aborted', async () => {
    const { requests, createRequest } = setup();
    const controller = new AbortController();
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), { createRequest, signal: controller.signal });
    controller.abort();
    const result = await promise;
    expect(requests[0]!.aborted).toBe(true);
    expect(result.ok).toBe(false);
    expect(!result.ok && result.aborted).toBe(true);
  });

  it('does not send when the signal is already aborted', async () => {
    const { requests, createRequest } = setup();
    const controller = new AbortController();
    controller.abort();
    const result = await uploadLibraryFile('lib', undefined, makeFile('a.wav'), { createRequest, signal: controller.signal });
    expect(requests).toHaveLength(0);
    expect(!result.ok && result.aborted).toBe(true);
  });

  // Verifies: FR-AUDIO-018
  it.each([
    [409, 'name_taken'],
    [400, 'item_unsupported'],
    [413, 'body_too_large'],
    [507, 'storage_full'],
    [409, 'library_read_only'],
    [409, 'library_unavailable'],
    [403, 'forbidden'],
  ])('answers %i %s as a typed catalogue error', async (status, code) => {
    const { requests, createRequest } = setup();
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), { createRequest });
    requests[0]!.respond(status, errorBody(code));
    const result = await promise;
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.aborted).toBe(false);
      expect(result.error).toMatchObject({ kind: 'catalogue', status, code });
    }
  });

  it('reads Retry-After of a 429 into the error details', async () => {
    const { requests, createRequest } = setup();
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), { createRequest });
    requests[0]!.respond(429, errorBody('rate_limited'), { 'Retry-After': '8' });
    const result = await promise;
    expect(!result.ok && result.error.details.retryAfterSeconds).toBe(8);
  });

  it('reports a network failure as the network error', async () => {
    const { requests, createRequest } = setup();
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), { createRequest });
    requests[0]!.fail();
    const result = await promise;
    expect(!result.ok && result.error.kind).toBe('network');
  });

  // Verifies: FR-APP-017
  it('renews the session once on 401 access_expired and sends the file again', async () => {
    const { requests, createRequest } = setup();
    const fetchFn = vi.fn(() => Promise.resolve(new Response(null, { status: 204 })));
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), { createRequest, fetch: fetchFn as unknown as typeof fetch });
    requests[0]!.respond(401, errorBody('access_expired'));
    await vi.waitFor(() => expect(requests).toHaveLength(2));
    expect(fetchFn).toHaveBeenCalledTimes(1);
    expect(fetchFn.mock.calls[0]).toEqual(['/api/v1/auth/refresh', expect.objectContaining({ method: 'POST' })]);
    requests[1]!.respond(201, STORED);
    expect((await promise).ok).toBe(true);
  });

  // Verifies: FR-AUTH-004, FR-APP-017
  it('sends one refresh when two uploads get access_expired together, and re-sends both', async () => {
    const { requests, createRequest } = setup();
    let release: (response: Response) => void = () => undefined;
    const fetchFn = vi.fn(() => new Promise<Response>((resolve) => (release = resolve)));
    const options = { createRequest, fetch: fetchFn as unknown as typeof fetch };
    const first = uploadLibraryFile('lib', undefined, makeFile('a.wav'), options);
    const second = uploadLibraryFile('lib', undefined, makeFile('b.wav'), options);
    requests[0]!.respond(401, errorBody('access_expired'));
    requests[1]!.respond(401, errorBody('access_expired'));
    await vi.waitFor(() => expect(fetchFn).toHaveBeenCalledTimes(1));
    release(new Response(null, { status: 204 }));
    await vi.waitFor(() => expect(requests).toHaveLength(4));
    expect(fetchFn).toHaveBeenCalledTimes(1);
    requests[2]!.respond(201, STORED);
    requests[3]!.respond(201, STORED);
    expect((await first).ok && (await second).ok).toBe(true);
  });

  // Verifies: FR-AUTH-004
  it('renews through the given shared refresh instead of its own request', async () => {
    const { requests, createRequest } = setup();
    const refresh = vi.fn(() => Promise.resolve(true));
    const fetchFn = vi.fn();
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), {
      createRequest,
      refresh,
      fetch: fetchFn as unknown as typeof fetch,
    });
    requests[0]!.respond(401, errorBody('access_expired'));
    await vi.waitFor(() => expect(requests).toHaveLength(2));
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(fetchFn).not.toHaveBeenCalled();
    requests[1]!.respond(201, STORED);
    expect((await promise).ok).toBe(true);
  });

  it('ends the session when the renewal fails, and does not renew twice', async () => {
    const { requests, createRequest } = setup();
    const onSessionEnded = vi.fn();
    const fetchFn = vi.fn(() => Promise.resolve(new Response(null, { status: 401 })));
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), {
      createRequest,
      onSessionEnded,
      fetch: fetchFn as unknown as typeof fetch,
    });
    requests[0]!.respond(401, errorBody('access_expired'));
    const result = await promise;
    expect(requests).toHaveLength(1);
    expect(onSessionEnded).toHaveBeenCalledWith('refresh_failed');
    expect(!result.ok && result.error).toMatchObject({ code: 'access_expired' });
  });

  it('reports unauthenticated as a session end without renewing', async () => {
    const { requests, createRequest } = setup();
    const onSessionEnded = vi.fn();
    const fetchFn = vi.fn();
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), {
      createRequest,
      onSessionEnded,
      fetch: fetchFn as unknown as typeof fetch,
    });
    requests[0]!.respond(401, errorBody('unauthenticated'));
    await promise;
    expect(fetchFn).not.toHaveBeenCalled();
    expect(onSessionEnded).toHaveBeenCalledWith('unauthenticated');
  });

  // Verifies: FR-AUTH-004, FR-APP-017
  it('sends the file again when another tab renewed the session under way', async () => {
    const { requests, createRequest } = setup();
    const onSessionEnded = vi.fn();
    const wasRenewedSince = vi.fn(() => Promise.resolve(true));
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), { createRequest, onSessionEnded, wasRenewedSince });
    requests[0]!.respond(401, errorBody('unauthenticated'));
    await vi.waitFor(() => expect(requests).toHaveLength(2));
    requests[1]!.respond(201, STORED);
    expect((await promise).ok).toBe(true);
    expect(onSessionEnded).not.toHaveBeenCalled();
  });

  // Verifies: FR-AUTH-004, FR-APP-017 (BUG-168)
  it('keeps the session when another tab renews it for too long', async () => {
    const { requests, createRequest } = setup();
    const onSessionEnded = vi.fn();
    const wasRenewedSince = () => Promise.reject(new DOMException('Too long', 'TimeoutError'));
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), { createRequest, onSessionEnded, wasRenewedSince });
    requests[0]!.respond(401, errorBody('unauthenticated'));
    const result = await promise;
    expect(!result.ok && result.error.kind).toBe('network');
    expect(onSessionEnded).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-017
  it('leaves the end of the session to the shared renewal and fails like a lost connection', async () => {
    const { requests, createRequest } = setup();
    const onSessionEnded = vi.fn();
    const promise = uploadLibraryFile('lib', undefined, makeFile('a.wav'), { createRequest, onSessionEnded, refresh: () => Promise.resolve(false) });
    requests[0]!.respond(401, errorBody('access_expired'));
    const result = await promise;
    expect(!result.ok && result.error.kind).toBe('network');
    expect(onSessionEnded).not.toHaveBeenCalled();
  });
});
