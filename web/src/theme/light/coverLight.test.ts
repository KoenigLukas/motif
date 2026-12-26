import { describe, expect, it } from 'vitest';
import type { Light } from '../bounds';
import { coverLight } from './coverLight';

type Rgba = readonly [number, number, number, number?];

/** Pixels of a cover from its colours and how many pixels each covers. */
function cover(...areas: readonly (readonly [Rgba, number])[]): number[] {
  return areas.flatMap(([[r, g, b, a = 255], count]) => Array.from({ length: count }, () => [r, g, b, a]).flat());
}

const parts = (value: string | undefined): { c: number; h: number } => {
  const [, c, h] = /^oklch\(\S+ (\S+) (\S+)\)$/.exec(value ?? '') ?? [];
  return { c: Number(c), h: Number(h) };
};

/** Circular distance between two hues, 0 to 180. */
function hueDistance(a: number, b: number): number {
  const d = Math.abs(a - b) % 360;
  return d > 180 ? 360 - d : d;
}

function expectHue(light: Light | null, ground: number): void {
  expect(hueDistance(parts(light?.ground).h, ground)).toBeLessThan(4);
}

const NAVY: Rgba = [15, 61, 86];
const GOLD: Rgba = [242, 193, 78];
const ORANGE: Rgba = [247, 129, 84];
const MIST: Rgba = [232, 241, 242];
const CLARET: Rgba = [90, 15, 31];
const SILVER_HUE = 250;

describe('coverLight', () => {
  // Verifies: NFR-APP-002
  it.each([
    // The lab's own numbers for these colours (LAB.light of "Low Tide Radio").
    ['colourful', cover([NAVY, 560], [GOLD, 200], [ORANGE, 160], [MIST, 104]), 237.3],
    ['two-colour', cover([CLARET, 700], [GOLD, 324]), 14.4],
    ['single-colour', cover([CLARET, 1024]), 14.4],
    ['mostly grey with one colour', cover([[24, 24, 24], 800], [CLARET, 224]), 14.4],
    ['black and white', cover([[4, 0, 0], 400], [[250, 250, 250], 300], [[120, 124, 119], 324]), SILVER_HUE],
    ['transparent-edged', cover([[255, 0, 255, 0], 600], [[0, 255, 0, 90], 100], [CLARET, 324]), 14.4],
  ])('reads the colour of a %s cover', (_name, pixels, ground) => {
    const light = coverLight(pixels);
    expectHue(light, ground);
    expect(coverLight(pixels)).toEqual(light);
  });

  // Verifies: NFR-APP-002
  it('keeps silver at the lowest chroma and gives no light when nothing is visible', () => {
    const light = coverLight(cover([[90, 90, 90], 1024]));
    expect(parts(light?.ground).c).toBeLessThanOrEqual(0.055);
    expect(coverLight(cover([[200, 30, 30, 0], 1024]))).toBeNull();
  });

  // Verifies: NFR-APP-002
  it('does not let a speck of another colour decide', () => {
    expectHue(coverLight(cover([NAVY, 1019], [ORANGE, 5])), 237.3);
  });
});
