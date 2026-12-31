import { describe, expect, it } from 'vitest';
import type { HouseLevel } from './HouseView';
import { firstLevel } from './levels';

const level = (id: string | null, rooms: number): HouseLevel => ({
  id,
  rooms: Array.from({ length: rooms }, (_, index) => ({ id: `${id}-${index}`, x: 0, z: 0, width: 3, depth: 3 })),
  speakers: [],
  ground: { x: 0, z: 0, width: 4, depth: 4 },
  base: 0,
});

describe('the level the house opens with', () => {
  const levels = [level(null, 1), level('cellar', 0), level('ground', 4), level('upstairs', 2)];

  // Verifies: FR-APP-018 (a level with music comes first, else the one with the most rooms)
  it.each([
    ['the most rooms while nothing plays', [], 'ground'],
    ['the one with music, however small', [null], null],
    ['the largest of those with music', [null, 'upstairs'], 'upstairs'],
  ] as const)('is %s', (_name, playing, expected) => {
    expect(firstLevel(levels, ({ id }) => (playing as readonly (string | null)[]).includes(id)).id).toBe(expected);
  });
});
