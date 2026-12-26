// The light of each cover, read once per URL and kept for the life of the page (ADR 0124).
import type { Light } from '../bounds';
import { coverLight } from './coverLight';
import { readCoverPixels } from './readCover';

/** RGBA pixels of the image behind a URL; rejects when it cannot be loaded or read. */
export type CoverReader = (url: string) => Promise<ArrayLike<number>>;

export interface CoverSampler {
  /** The light of a cover; null when it has none (it could not be read), undefined while unknown. */
  readonly peek: (url: string) => Light | null | undefined;
  /** Reads the cover unless it is known or being read. */
  readonly load: (url: string) => void;
  /** Calls `listener` whenever the light of a cover changes; returns the unsubscribe function. */
  readonly subscribe: (listener: () => void) => () => void;
}

/** Covers remembered at once; the one used longest ago leaves first. */
export const COVER_LIMIT = 300;
/** A read that takes longer counts as no cover until it ends: a place never waits in the light of its last song. */
export const COVER_PATIENCE_MS = 5_000;
/** A cover that could not be read is tried once more after this time, and again when a place asks for it later. */
export const COVER_RETRY_MS = 5_000;
/** A place that stays on the screen asks again for its unread cover this often: a wall tablet recovers by itself. */
export const COVER_ASK_AGAIN_MS = 60_000;

export function createCoverSampler(read: CoverReader, limit = COVER_LIMIT): CoverSampler {
  const known = new Map<string, Light | null>();
  /** Covers being read, or waiting for their second try. */
  const busy = new Set<string>();
  const listeners = new Set<() => void>();

  const remember = (url: string, light: Light | null): void => {
    known.delete(url);
    known.set(url, light);
    for (const oldest of known.keys()) {
      if (known.size <= limit) break;
      known.delete(oldest);
    }
  };
  const settle = (url: string, light: Light | null): void => {
    const news = known.get(url) !== light;
    remember(url, light);
    if (news) for (const listener of listeners) listener();
  };

  const sample = async (url: string, retry: boolean): Promise<void> => {
    const patience = setTimeout(() => settle(url, null), COVER_PATIENCE_MS);
    try {
      settle(url, coverLight(await read(url)));
      busy.delete(url);
    } catch {
      // Not an image, gone, a connection that failed, or a browser that refuses the read: as without a cover.
      settle(url, null);
      if (retry) setTimeout(() => void sample(url, false), COVER_RETRY_MS);
      else busy.delete(url);
    } finally {
      clearTimeout(patience);
    }
  };

  return {
    peek: (url) => known.get(url),
    load: (url) => {
      const light = known.get(url);
      if (light) remember(url, light);
      else if (!busy.has(url)) {
        busy.add(url);
        void sample(url, light === undefined);
      }
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

/** The sampler of the app. */
export const coverSampler = createCoverSampler((url) => readCoverPixels(url));
