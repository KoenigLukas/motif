import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useCoverReread, type CoverReading } from './useCoverReread';

const pass = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));

function show(read: () => Promise<CoverReading>, key: string | null = 'folder') {
  return renderHook(({ at, incomplete }) => useCoverReread(at, incomplete, read), { initialProps: { at: key, incomplete: true } });
}

function setVisibility(state: 'visible' | 'hidden') {
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(state);
  act(() => void document.dispatchEvent(new Event('visibilitychange')));
}

describe('useCoverReread', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  // Verifies: FR-AUDIO-021 (the missing covers are read again, more slowly, and 30 dry readings end it)
  it('reads after 1, 2, 4, 8 and 10 seconds and stops after 30 readings without a new cover', async () => {
    const read = vi.fn(async (): Promise<CoverReading> => 'none');
    const { result } = show(read);
    for (const [index, seconds] of [1, 2, 4, 8, 10].entries()) {
      await pass(seconds * 1000 - 1);
      expect(read).toHaveBeenCalledTimes(index);
      await pass(1);
      expect(read).toHaveBeenCalledTimes(index + 1);
    }
    await pass(24 * 10_000);
    expect(read).toHaveBeenCalledTimes(29);
    await pass(60_000);
    expect(read).toHaveBeenCalledTimes(30);
    // Another read of the folder still misses covers: it starts again.
    act(() => result.current());
    await pass(1000);
    expect(read).toHaveBeenCalledTimes(31);
  });

  // Verifies: FR-AUDIO-021 (the delay follows what the reading brought)
  it.each<[string, CoverReading, number]>([
    ['a new cover starts the delays again', 'covers', 1000],
    ['a failed reading is followed by one after the longest delay', 'failed', 10_000],
    ['a reading that did not count keeps the delay', 'busy', 2000],
  ])('%s', async (_, second, delay) => {
    const readings: CoverReading[] = ['none', second, 'none'];
    const read = vi.fn(async () => readings.shift() ?? 'done');
    show(read);
    await pass(1000 + 2000);
    expect(read).toHaveBeenCalledTimes(2);
    await pass(delay - 1);
    expect(read).toHaveBeenCalledTimes(2);
    await pass(1);
    expect(read).toHaveBeenCalledTimes(3);
  });

  // Verifies: FR-AUDIO-021 (a complete answer ends it)
  it('stops once a reading says it is done', async () => {
    const read = vi.fn(async (): Promise<CoverReading> => 'done');
    show(read);
    await pass(60_000);
    expect(read).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-AUDIO-021 (only for the folder that is open, and while its covers are missing)
  it.each([
    ['the flag is gone', { at: 'folder', incomplete: false }],
    ['no folder is open', { at: null, incomplete: true }],
  ])('reads nothing when %s', async (_, next) => {
    const read = vi.fn(async (): Promise<CoverReading> => 'none');
    const { rerender } = show(read);
    rerender(next);
    await pass(60_000);
    expect(read).not.toHaveBeenCalled();
  });

  // Verifies: FR-AUDIO-021 (a hidden page does not read)
  it('waits while the page is hidden and goes on when it is visible again', async () => {
    const read = vi.fn(async (): Promise<CoverReading> => 'none');
    show(read);
    setVisibility('hidden');
    await pass(60_000);
    expect(read).not.toHaveBeenCalled();
    setVisibility('visible');
    await pass(1000);
    expect(read).toHaveBeenCalledTimes(1);
  });
});
