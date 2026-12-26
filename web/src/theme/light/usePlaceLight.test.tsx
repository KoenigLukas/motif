import { act, render, renderHook, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { coverLight } from './coverLight';
import { COVER_ASK_AGAIN_MS, COVER_RETRY_MS } from './coverSampler';
import { hueProps } from './hueProps';
import { litProps } from './litProps';
import { placeColourLight, placeHue } from './placeColour';
import { usePlaceLight, useSessionLight } from './usePlaceLight';

type Settle = (pixels: number[] | null) => Promise<void>;

/** The covers being read, by URL. The app's sampler lives as long as the page, so each test has its own URLs. */
const reads = vi.hoisted(() => new Map<string, { resolve: (pixels: number[]) => void; reject: (e: Error) => void }>());
vi.mock('./readCover', () => ({
  readCoverPixels: (url: string) =>
    new Promise((resolve, reject) => {
      reads.set(url, { resolve, reject });
    }),
}));

const settle =
  (url: string): Settle =>
  async (pixels) => {
    await act(async () => {
      await Promise.resolve();
      const read = reads.get(url);
      if (pixels) read?.resolve(pixels);
      else read?.reject(new Error('404'));
      await new Promise((done) => setTimeout(done, 0));
    });
  };

const RED = [200, 30, 30, 255];
const BLUE = [30, 60, 200, 255];
const GREEN = [30, 160, 60, 255];
const QUIET = { light: null, source: null };

afterEach(() => {
  reads.clear();
});

describe('usePlaceLight', () => {
  // Verifies: FR-APP-016
  it('lights two places by their own covers at once and leaves a quiet one clear', async () => {
    const { result } = renderHook(() => [
      usePlaceLight('kitchen', { coverUrl: '/two/red' }),
      usePlaceLight('bath', { coverUrl: '/two/blue' }),
      usePlaceLight('study', null),
    ]);
    expect(result.current).toEqual([QUIET, QUIET, QUIET]);
    await settle('/two/red')(RED);
    await settle('/two/blue')(BLUE);
    expect(result.current).toEqual([
      { light: coverLight(RED), source: 'cover' },
      { light: coverLight(BLUE), source: 'cover' },
      QUIET,
    ]);
  });

  // Verifies: FR-APP-016
  it('wears the own colour of the place without a cover or when the cover cannot be read', async () => {
    const own = { light: placeColourLight('kitchen', []), source: 'place' };
    const { result } = renderHook(() => [
      usePlaceLight('kitchen', { coverUrl: null }),
      usePlaceLight('kitchen', { coverUrl: '/gone' }),
    ]);
    expect(result.current).toEqual([own, QUIET]);
    await settle('/gone')(null);
    expect(result.current).toEqual([own, own]);
  });

  // Verifies: FR-APP-016
  it('keeps the light of the place while its next cover loads, and drops it when the music ends', async () => {
    const { result, rerender } = renderHook(
      ({ id, url }: { id: string; url: string | null }) => usePlaceLight(id, url === null ? null : { coverUrl: url }),
      { initialProps: { id: 'kitchen', url: '/next/red' as string | null } },
    );
    await settle('/next/red')(RED);
    const red = { light: coverLight(RED), source: 'cover' };
    rerender({ id: 'kitchen', url: '/next/blue' });
    expect(result.current).toEqual(red);
    // Another place does not inherit it.
    rerender({ id: 'bath', url: '/next/blue' });
    expect(result.current).toEqual(QUIET);
    await settle('/next/blue')(BLUE);
    expect(result.current).toEqual({ light: coverLight(BLUE), source: 'cover' });
    rerender({ id: 'bath', url: null });
    expect(result.current).toEqual(QUIET);
  });

  // Verifies: FR-APP-016
  it('never keeps the light of an old song or another place, however late the covers are read', async () => {
    const { result, rerender } = renderHook(
      ({ patio, kitchen }: { patio: string; kitchen: string }) => [
        usePlaceLight('patio', { coverUrl: patio }),
        usePlaceLight('kitchen', { coverUrl: kitchen }),
      ],
      { initialProps: { patio: '/late/red', kitchen: '/late/blue' } },
    );
    // Both change their song before any cover is read; the reads then end in the opposite order.
    rerender({ patio: '/late/green', kitchen: '/late/red' });
    await settle('/late/green')(GREEN);
    await settle('/late/blue')(BLUE);
    const green = { light: coverLight(GREEN), source: 'cover' };
    expect(result.current).toEqual([green, QUIET]);
    await settle('/late/red')(RED);
    expect(result.current).toEqual([green, { light: coverLight(RED), source: 'cover' }]);
  });
});

describe('A cover that could not be read', () => {
  // Verifies: FR-APP-016
  it('lights the place once the server answers again, without a new song', async () => {
    vi.useFakeTimers();
    try {
      const { result } = renderHook(() => usePlaceLight('kitchen', { coverUrl: '/wifi/red' }));
      const answer = (pixels: number[] | null) =>
        act(async () => {
          const read = reads.get('/wifi/red');
          reads.delete('/wifi/red');
          if (pixels) read?.resolve(pixels);
          else read?.reject(new Error('offline'));
          await vi.advanceTimersByTimeAsync(0);
        });
      await answer(null);
      await act(() => vi.advanceTimersByTimeAsync(COVER_RETRY_MS));
      await answer(null);
      expect(result.current.source).toBe('place');
      await act(() => vi.advanceTimersByTimeAsync(COVER_ASK_AGAIN_MS));
      await answer(RED);
      expect(result.current).toEqual({ light: coverLight(RED), source: 'cover' });
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('useSessionLight', () => {
  // Verifies: FR-APP-016
  it('holds the light while the surface turns to a playback whose cover still loads', async () => {
    const session = (id: string) => ({ origin: { kind: 'room' as const, id } });
    const { result, rerender } = renderHook(
      ({ id, url }: { id: string | null; url: string | null }) => useSessionLight(id === null ? null : session(id), url),
      { initialProps: { id: 'kitchen' as string | null, url: '/turn/red' as string | null } },
    );
    await settle('/turn/red')(RED);
    rerender({ id: 'bath', url: '/turn/blue' });
    expect(result.current).toEqual({ light: coverLight(RED), source: 'cover' });
    rerender({ id: 'bath', url: null });
    expect(result.current).toEqual({ light: placeColourLight('bath', []), source: 'place' });
    rerender({ id: null, url: null });
    expect(result.current).toEqual(QUIET);
  });
});

describe('placeColourLight', () => {
  // Verifies: FR-APP-016
  it('gives the first five places colours that lie far apart, and a new place changes none of them', () => {
    const ids = ['a', 'b', 'c', 'd', 'e'];
    const hues = ids.map((id) => placeHue(id, ids));
    const sorted = [...hues].sort((a, b) => a - b);
    const gaps = sorted.map((hue, i) => ((sorted[(i + 1) % 5]! - hue + 360) % 360));
    expect(Math.min(...gaps)).toBeGreaterThanOrEqual(45);
    expect(ids.map((id) => placeHue(id, [...ids, 'f']))).toEqual(hues);
  });

  // Verifies: NFR-APP-002
  it('gives ten listed places ten colours, whatever the order of the list', () => {
    const ids = Array.from({ length: 10 }, (_, i) => `place-${i}`);
    const lights = ids.map((id) => placeColourLight(id, ids));
    expect(new Set(lights.map((light) => light.ground)).size).toBe(10);
    expect(ids.map((id) => placeColourLight(id, [...ids].reverse()))).toEqual(lights);
    expect(placeColourLight('a-speaker', ids)).toBe(placeColourLight('a-speaker', []));
  });
});

describe('hueProps', () => {
  // Verifies: FR-APP-016
  it('marks what has a colour of its own with its hue and leaves the rest gray', () => {
    expect(hueProps(145)).toEqual({ 'data-hue': '', style: { '--motif-hue': 145 } });
    expect(hueProps(null)).toEqual({});
  });
});

describe('litProps', () => {
  // Verifies: NFR-APP-002
  it('marks a lit element with its colour and leaves a quiet one alone', () => {
    const light = placeColourLight('kitchen', []);
    render(
      <>
        <div data-testid="lit" {...litProps(light)} />
        <div data-testid="clear" {...litProps(null)} />
      </>,
    );
    const lit = screen.getByTestId('lit');
    expect(lit.hasAttribute('data-lit')).toBe(true);
    expect(lit.style.getPropertyValue('--motif-ground')).toBe(light.ground);
    expect(screen.getByTestId('clear').hasAttribute('data-lit')).toBe(false);
  });
});
