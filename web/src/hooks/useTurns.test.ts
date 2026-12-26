import { renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { useTurns } from './useTurns';

describe('useTurns', () => {
  // Verifies: FR-APP-006 (a press during another request is neither lost nor sent beside it)
  it('starts each task after the one before it, also after a failed one', async () => {
    const { result } = renderHook(() => useTurns());
    const log: string[] = [];
    let release!: () => void;
    const first = result.current(async () => {
      log.push('first');
      await new Promise<void>((resolve) => (release = resolve));
      throw new Error('refused');
    });
    const second = result.current(() => Promise.resolve(log.push('second')));
    expect(log).toEqual(['first']);
    release();
    await expect(first).rejects.toThrow('refused');
    await second;
    expect(log).toEqual(['first', 'second']);
  });
});
