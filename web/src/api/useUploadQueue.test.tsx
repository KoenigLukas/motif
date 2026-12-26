import { act, renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { UploadResult } from './upload';
import type { UploadSender } from './uploadQueue';
import { makeFile } from './uploadTestSupport';
import { useUploadQueue } from './useUploadQueue';

describe('useUploadQueue', () => {
  // Verifies: FR-AUDIO-018, FR-APP-017
  it('exposes the items, hasActive and cancelAll to the page', () => {
    const pending: ((result: UploadResult) => void)[] = [];
    const upload: UploadSender = () => new Promise((resolve) => pending.push(resolve));
    const { result } = renderHook(() => useUploadQueue({ upload }));
    expect(result.current.hasActive).toBe(false);
    act(() => {
      result.current.add([makeFile('a.flac')], { libraryId: 'lib' });
    });
    expect(result.current.items).toHaveLength(1);
    expect(result.current.hasActive).toBe(true);
    act(() => {
      result.current.cancelAll();
    });
    expect(result.current.hasActive).toBe(false);
    expect(result.current.items[0]?.state.kind).toBe('cancelled');
  });
});
