import { act, renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { UploadResult } from './upload';
import type { UploadSender } from './uploadQueue';
import { makeFile } from './uploadTestSupport';
import { useUploadItems, useUploadQueue, useUploadsActive } from './useUploadQueue';

describe('useUploadQueue', () => {
  // Verifies: FR-AUDIO-018, FR-APP-017
  it('exposes the items, hasActive and cancelAll to the page', () => {
    const pending: ((result: UploadResult) => void)[] = [];
    const upload: UploadSender = () => new Promise((resolve) => pending.push(resolve));
    const { result } = renderHook(() => {
      const queue = useUploadQueue({ upload });
      return { queue, items: useUploadItems(queue), hasActive: useUploadsActive(queue) };
    });
    expect(result.current.hasActive).toBe(false);
    act(() => {
      result.current.queue.add([makeFile('a.flac')], { libraryId: 'lib' });
    });
    expect(result.current.items).toHaveLength(1);
    expect(result.current.hasActive).toBe(true);
    act(() => {
      result.current.queue.cancelAll();
    });
    expect(result.current.hasActive).toBe(false);
    expect(result.current.items[0]?.state.kind).toBe('cancelled');
  });

  // Verifies: FR-AUDIO-018
  it('draws the page around the list only when uploading begins and ends', () => {
    let progress: ((loaded: number, total: number) => void) | undefined;
    let answer: ((result: UploadResult) => void) | undefined;
    const upload: UploadSender = (_target, _file, options) => {
      progress = options.onProgress;
      return new Promise((resolve) => (answer = resolve));
    };
    let pageDraws = 0;
    const { result } = renderHook(() => {
      pageDraws += 1;
      const queue = useUploadQueue({ upload });
      return { queue, isActive: useUploadsActive(queue) };
    });
    const list = renderHook(() => useUploadItems(result.current.queue));
    act(() => {
      result.current.queue.add([makeFile('a.flac')], { libraryId: 'lib' });
    });
    const drawnAtStart = pageDraws;
    for (const loaded of [10, 40, 90]) act(() => progress?.(loaded, 100));
    expect(list.result.current[0]?.state).toEqual({ kind: 'uploading', percent: 90 });
    expect(pageDraws).toBe(drawnAtStart);
    act(() => result.current.queue.cancelAll());
    answer?.({ ok: false, error: { kind: 'network' } as never, aborted: true });
    expect(result.current.isActive).toBe(false);
  });
});
