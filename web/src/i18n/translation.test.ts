import { describe, expect, it } from 'vitest';
import { translation } from './catalogTypes';

// Verifies: NFR-APP-001. The `@ts-expect-error` cases are checked by `npm run typecheck`.
type filled = { 'x.a': string; 'x.b': string };
type empty = Record<never, string>;

describe('translation() exactness', () => {
  it('accepts exactly the English keys', () => {
    const de = translation<filled>()({ 'x.a': 'a', 'x.b': 'b' });
    expect(Object.keys(de)).toHaveLength(2);
  });

  it('rejects a missing key, an extra key (also with an empty area), a wrong prefix and a spread key', () => {
    // @ts-expect-error missing 'x.b'
    translation<filled>()({ 'x.a': 'a' });
    // @ts-expect-error extra key
    translation<filled>()({ 'x.a': 'a', 'x.b': 'b', 'x.c': 'c' });
    // @ts-expect-error extra key although the English area is empty
    translation<empty>()({ 'x.c': 'c' });
    // @ts-expect-error a wrong prefix is an extra key and leaves 'x.b' missing
    translation<filled>()({ 'x.a': 'a', 'y.b': 'b' });
    const spread = { 'x.c': 'c' };
    // @ts-expect-error extra key through a spread
    translation<filled>()({ 'x.a': 'a', 'x.b': 'b', ...spread });
    expect(true).toBe(true);
  });
});
