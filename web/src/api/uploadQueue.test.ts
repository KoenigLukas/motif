import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { normalizeHttpError } from '../errors/catalogue';
import type { UploadResult } from './upload';
import { UploadQueue, isRetryable, isValidUploadName, type UploadSender } from './uploadQueue';
import { errorBody, makeFile } from './uploadTestSupport';

interface Call {
  name: string;
  signal: AbortSignal;
  onProgress: (loaded: number, total: number) => void;
  resolve: (result: UploadResult) => void;
}

function harness(concurrency?: number) {
  const calls: Call[] = [];
  const upload: UploadSender = (_target, file, options) =>
    new Promise<UploadResult>((resolve) => {
      calls.push({
        name: (file as { name: string }).name,
        signal: options.signal as AbortSignal,
        onProgress: options.onProgress as Call['onProgress'],
        resolve,
      });
    });
  const onUploaded = vi.fn();
  const onFailed = vi.fn();
  const queue = new UploadQueue({ upload, onUploaded, onFailed, ...(concurrency ? { concurrency } : {}) });
  return { queue, calls, onUploaded, onFailed };
}

const target = { libraryId: 'lib', folderId: 'f1', folderName: 'Live' };
const stored = (name: string): UploadResult => ({ ok: true, status: 201, data: { itemId: `id-${name}`, name, role: 'audio' } });
const failed = (status: number, code: string, headers?: Record<string, string>): UploadResult => ({
  ok: false,
  aborted: false,
  error: normalizeHttpError({ status, body: errorBody(code), headers }),
});
const kinds = (queue: UploadQueue) => queue.getSnapshot().map((item) => item.state.kind);
const flush = () => Promise.resolve().then(() => Promise.resolve());

describe('UploadQueue', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  // Verifies: FR-AUDIO-018, NFR-APP-002
  it('runs two uploads at a time and starts the next when one finishes', async () => {
    const { queue, calls, onUploaded } = harness();
    queue.add([makeFile('a.flac'), makeFile('b.flac'), makeFile('c.flac')], target);
    expect(kinds(queue)).toEqual(['uploading', 'uploading', 'waiting']);
    expect(calls).toHaveLength(2);
    expect(queue.hasActive()).toBe(true);
    calls[0]!.resolve(stored('a.flac'));
    await flush();
    expect(kinds(queue)).toEqual(['done', 'uploading', 'uploading']);
    expect(calls.map((call) => call.name)).toEqual(['a.flac', 'b.flac', 'c.flac']);
    expect(onUploaded).toHaveBeenCalledWith(expect.objectContaining({ name: 'a.flac' }), expect.objectContaining({ itemId: 'id-a.flac' }));
  });

  // Verifies: FR-AUDIO-018
  it('cancels one file: aborts the request and starts the next', () => {
    const { queue, calls } = harness();
    const ids = queue.add([makeFile('a.flac'), makeFile('b.flac'), makeFile('c.flac')], target);
    queue.cancel(ids[0]!);
    expect(calls[0]!.signal.aborted).toBe(true);
    expect(kinds(queue)).toEqual(['cancelled', 'uploading', 'uploading']);
    queue.cancel(ids[2]!);
    expect(kinds(queue)).toEqual(['cancelled', 'uploading', 'cancelled']);
  });

  it('cancels all: aborts running uploads and drops waiting ones', () => {
    const { queue, calls } = harness();
    queue.add([makeFile('a.flac'), makeFile('b.flac'), makeFile('c.flac')], target);
    queue.cancelAll();
    expect(calls.slice(0, 2).every((call) => call.signal.aborted)).toBe(true);
    expect(kinds(queue)).toEqual(['cancelled', 'cancelled', 'cancelled']);
    expect(queue.hasActive()).toBe(false);
    expect(calls).toHaveLength(2);
  });

  it('ignores the late answer of a cancelled upload', async () => {
    const { queue, calls, onUploaded } = harness();
    const ids = queue.add([makeFile('a.flac')], target);
    queue.cancel(ids[0]!);
    calls[0]!.resolve(stored('a.flac'));
    await flush();
    expect(kinds(queue)).toEqual(['cancelled']);
    expect(onUploaded).not.toHaveBeenCalled();
  });

  // Design E6.
  // Verifies: FR-AUDIO-018
  it('waits Retry-After seconds after a 429 and sends again once', async () => {
    const { queue, calls } = harness();
    queue.add([makeFile('a.flac')], target);
    calls[0]!.resolve(failed(429, 'rate_limited', { 'Retry-After': '3' }));
    await flush();
    expect(queue.getSnapshot()[0]!.state).toEqual({ kind: 'rateWait', seconds: 3 });
    vi.advanceTimersByTime(1000);
    expect(queue.getSnapshot()[0]!.state).toEqual({ kind: 'rateWait', seconds: 2 });
    vi.advanceTimersByTime(2000);
    expect(calls).toHaveLength(2);
    expect(kinds(queue)).toEqual(['uploading']);
    calls[1]!.resolve(stored('a.flac'));
    await flush();
    expect(kinds(queue)).toEqual(['done']);
  });

  // Design E4.
  // Verifies: FR-AUDIO-018
  it('stops a file in its 429 pause after 507 and clears its timer', async () => {
    const { queue, calls } = harness();
    const ids = queue.add([makeFile('a.flac'), makeFile('b.flac')], target);
    calls[0]!.resolve(failed(429, 'rate_limited', { 'Retry-After': '3' }));
    await flush();
    expect(kinds(queue)).toEqual(['rateWait', 'uploading']);
    calls[1]!.resolve(failed(507, 'storage_full'));
    await flush();
    expect(kinds(queue)).toEqual(['stopped', 'failed']);
    vi.advanceTimersByTime(5000);
    expect(calls).toHaveLength(2); // the pause timer did not send it again
    expect(isRetryable(queue.getSnapshot()[0]!.state)).toBe(true);
    queue.retry(ids[0]!);
    expect(kinds(queue)).toEqual(['uploading', 'failed']);
  });

  // Design E4.
  // Verifies: FR-AUDIO-018
  it('stops the waiting files after 507 and sends them again on Retry', async () => {
    const { queue, calls } = harness();
    const ids = queue.add([makeFile('a.flac'), makeFile('b.flac'), makeFile('c.flac'), makeFile('d.flac')], target);
    calls[0]!.resolve(failed(507, 'storage_full'));
    await flush();
    // b is still running; c and d never started.
    expect(kinds(queue)).toEqual(['failed', 'uploading', 'stopped', 'stopped']);
    expect(calls).toHaveLength(2);
    calls[1]!.resolve(stored('b.flac'));
    await flush();
    expect(calls).toHaveLength(2);
    queue.retry(ids[2]!);
    expect(kinds(queue)).toEqual(['failed', 'done', 'uploading', 'stopped']);
  });

  // Design E8.
  // Verifies: FR-AUDIO-018
  it('does not send a name that fails the client check and lists folders as errors', () => {
    const { queue, calls } = harness();
    queue.add([makeFile('.hidden.flac'), makeFile('a/b.flac'), makeFile('ok.flac'), makeFile(`${'x'.repeat(200)}.flac`)], target);
    queue.addFolders(['Album'], target);
    expect(kinds(queue)).toEqual(['failed', 'failed', 'uploading', 'failed', 'failed']);
    expect(queue.getSnapshot()[0]!.state).toMatchObject({ failure: { kind: 'invalidName', reason: 'characters' } });
    expect(queue.getSnapshot()[3]!.state).toMatchObject({ failure: { kind: 'invalidName', reason: 'tooLong' } });
    expect(calls.map((call) => call.name)).toEqual(['ok.flac']);
    expect(queue.getSnapshot()[4]!.state).toMatchObject({ failure: { kind: 'folder' } });
  });

  // Verifies: FR-AUDIO-018 (BUG-028)
  it('does not send a file whose whole path is over 192 bytes', () => {
    const { queue, calls } = harness();
    const deep = { ...target, path: ['a'.repeat(100), 'b'.repeat(80)] };
    queue.add([makeFile('c'.repeat(11) + '.flac'), makeFile('ok.flac')], deep);
    expect(kinds(queue)).toEqual(['failed', 'uploading']);
    expect(queue.getSnapshot()[0]!.state).toMatchObject({ failure: { kind: 'invalidName', reason: 'tooLong' } });
    expect(calls.map((call) => call.name)).toEqual(['ok.flac']);
  });
});

describe('isValidUploadName', () => {
  it.each([
    ['Moon.flac', true],
    ['', false],
    ['.hidden', false],
    ['a/b', false],
    ['a\\b', false],
    ['bad\u0007name', false],
    ['é'.repeat(97), false],
    ['é'.repeat(96), true],
  ])('%j -> %s', (name, valid) => {
    expect(isValidUploadName(name)).toBe(valid);
  });
});
