import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { COVER_PATIENCE_MS, COVER_RETRY_MS, createCoverSampler } from './coverSampler';
import { readCoverPixels } from './readCover';

const RED = [200, 30, 30, 255];

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('createCoverSampler', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());
  const pass = (ms = 0) => vi.advanceTimersByTimeAsync(ms);

  // Verifies: NFR-APP-002
  it('shares a running load, reads a cover once and tells its listeners', async () => {
    const read = vi.fn(() => Promise.resolve(RED));
    const sampler = createCoverSampler(read);
    const listener = vi.fn();
    const unsubscribe = sampler.subscribe(listener);

    expect(sampler.peek('/a')).toBeUndefined();
    sampler.load('/a');
    sampler.load('/a');
    await pass();
    sampler.load('/a');
    await pass(COVER_PATIENCE_MS + COVER_RETRY_MS);

    expect(sampler.peek('/a')).toBeTruthy();
    expect(read).toHaveBeenCalledTimes(1);
    expect(listener).toHaveBeenCalledTimes(1);
    unsubscribe();
    sampler.load('/b');
    await pass();
    expect(listener).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-APP-016
  it.each([
    ['rejects', () => Promise.reject(new Error('404'))],
    [
      'throws',
      () => {
        throw new Error('blocked');
      },
    ],
  ])('counts as no cover when the reader %s, tries once more, then only when asked again', async (_name, fail) => {
    const read = vi.fn<() => Promise<number[]>>(fail);
    const sampler = createCoverSampler(read);
    sampler.load('/a');
    await pass();
    expect(sampler.peek('/a')).toBeNull();
    sampler.load('/a');
    expect(read).toHaveBeenCalledTimes(1);
    await pass(10 * COVER_RETRY_MS);
    expect(read).toHaveBeenCalledTimes(2);

    // A failure is not for ever: the connection is back, and the place asks again.
    read.mockResolvedValue(RED);
    sampler.load('/a');
    expect(sampler.peek('/a')).toBeNull();
    await pass();
    expect(sampler.peek('/a')).toBeTruthy();
  });

  // Verifies: FR-APP-016
  it('counts a read that hangs as no cover until it ends', async () => {
    let end: (pixels: number[]) => void = () => {};
    const sampler = createCoverSampler(() => new Promise((resolve) => (end = resolve)));
    sampler.load('/slow');
    await pass(COVER_PATIENCE_MS - 1);
    expect(sampler.peek('/slow')).toBeUndefined();
    await pass(1);
    expect(sampler.peek('/slow')).toBeNull();
    end(RED);
    await pass();
    expect(sampler.peek('/slow')).toBeTruthy();
  });

  // Verifies: NFR-APP-002
  it('forgets the cover used longest ago beyond its limit', async () => {
    const sampler = createCoverSampler(() => Promise.resolve(RED), 2);
    for (const url of ['/a', '/b', '/a', '/c']) {
      sampler.load(url);
      await pass();
    }
    expect(sampler.peek('/a')).toBeTruthy();
    expect(sampler.peek('/b')).toBeUndefined();
    expect(sampler.peek('/c')).toBeTruthy();
  });
});

describe('readCoverPixels', () => {
  // Verifies: NFR-APP-002
  it('requests the cover as CoverImage does and draws it small', async () => {
    const images: HTMLImageElement[] = [];
    vi.stubGlobal(
      'Image',
      class {
        constructor() {
          images.push(this as unknown as HTMLImageElement);
        }
        decode = () => Promise.resolve();
      },
    );
    const drawImage = vi.fn();
    const data = new Uint8ClampedArray(RED);
    const context = { drawImage, getImageData: () => ({ data }) } as unknown as CanvasRenderingContext2D;
    const getContext = vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(context as never);

    await expect(readCoverPixels('/cover')).resolves.toBe(data);
    expect(images[0]?.src).toBe('/cover');
    expect(images[0]?.crossOrigin).toBeUndefined();
    expect(drawImage).toHaveBeenCalledWith(images[0], 0, 0, 32, 32);

    getContext.mockReturnValue(null);
    await expect(readCoverPixels('/cover')).rejects.toThrow();
  });
});
