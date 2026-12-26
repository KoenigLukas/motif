import { describe, expect, it } from 'vitest';
import { fnv1a } from '../hue';
import { FIGURES, placeFigure } from './placeColour';

const places = (count: number, name: string) => Array.from({ length: count }, (_, i) => `${name}-${i}`);

describe('placeFigure', () => {
  // Verifies: FR-APP-016
  it('gives up to twelve listed places twelve figures, whatever the order of the list', () => {
    for (const name of ['room', 'group', '7f3a']) {
      const listed = places(12, name);
      const figures = listed.map((id) => placeFigure(id, listed));
      expect(new Set(figures).size).toBe(12);
      expect(listed.map((id) => placeFigure(id, [...listed].reverse()))).toEqual(figures);
    }
  });

  // Verifies: FR-APP-016
  it('gives an ID outside the lists, such as a speaker, the figure of its hash', () => {
    for (const id of places(20, 'speaker')) {
      expect(placeFigure(id, places(5, 'room'))).toBe(FIGURES[fnv1a(id) % 12]);
    }
  });

  // Verifies: FR-APP-016
  it('keeps the figure of the icon for the product', () => {
    const all = FIGURES.map(String);
    expect(new Set(all).size).toBe(12);
    expect(all).not.toContain('0,4,1,4,0');
  });
});
