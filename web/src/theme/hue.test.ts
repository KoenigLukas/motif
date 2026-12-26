import { describe, expect, it } from 'vitest';
import { fnv1a, shareOut } from './hue';

const FAMILY = ['a', 'b', 'c', 'd'] as const;

// Deterministic pseudo-random UUID-like IDs (no Math.random, so a failure reproduces).
function ids(count: number, seed: number): string[] {
  let x = seed >>> 0;
  const next = (): string => {
    x = (Math.imul(x, 1664525) + 1013904223) >>> 0;
    return x.toString(16).padStart(8, '0');
  };
  return Array.from({ length: count }, () => `${next()}-${next().slice(0, 4)}-4${next().slice(0, 3)}-${next()}${next()}`);
}

describe('hash', () => {
  it('is FNV-1a 32-bit over UTF-16 code units', () => {
    // Verifies: NFR-APP-002
    expect(fnv1a('')).toBe(0x811c9dc5);
    expect(fnv1a('a')).toBe(0xe40c292c); // published FNV-1a test vector
    expect(fnv1a('foobar')).toBe(0xbf9cf968);
    // Code units, not UTF-8 bytes: "ü" is one unit (0xfc).
    expect(fnv1a('ü')).toBe(Math.imul(0x811c9dc5 ^ 0xfc, 0x01000193) >>> 0);
  });
});

describe('shareOut', () => {
  // Verifies: FR-APP-016
  it('is deterministic and ignores duplicates and the order of the list', () => {
    const list = ids(6, 7);
    const shared = shareOut(list, FAMILY);
    expect(shared.size).toBe(6);
    expect(shareOut([...list, list[0] as string].reverse(), FAMILY)).toEqual(shared);
  });

  // Verifies: FR-APP-016
  it('gives up to four IDs four different members and keeps the counts within one above', () => {
    for (let seed = 1; seed <= 20; seed++) {
      expect(new Set(shareOut(ids(4, seed), FAMILY).values()).size).toBe(4);
    }
    for (let n = 5; n <= 8; n++) {
      const all = [...shareOut(ids(n, n * 17), FAMILY).values()];
      const counts = FAMILY.map((member) => all.filter((one) => one === member).length);
      expect(Math.max(...counts) - Math.min(...counts)).toBeLessThanOrEqual(1);
    }
  });

  // Verifies: FR-APP-016
  it('leaves earlier ones unchanged when a later-sorting ID is added', () => {
    const base = ids(5, 99).sort();
    const after = shareOut([...base, 'zzzzzzzz-0000-4000-0000-000000000000'], FAMILY);
    for (const [id, member] of shareOut(base, FAMILY)) expect(after.get(id)).toBe(member);
  });
});
