// The own colour of a room, speaker group or speaker (ADR 0142): its picture, and the light of its music
// without a cover. And its own figure of five notes (ADR 0144).
import { boundLight, LIGHT_BOUNDS, type Light } from '../bounds';
import { fnv1a, hueOf, HUES, shareOut } from '../hue';

/** The hues far apart, each with the one that takes its place when it is given a second time. */
const FAMILIES = ['0', '1', '2', '3', '4'] as const;

const LIGHTS = new Map<number, Light>(
  HUES.map((h) => [h, boundLight({ l: LIGHT_BOUNDS.l, c: LIGHT_BOUNDS.max, h })]),
);

/**
 * The hue of a place, by its ID and never its name. Listed rooms and speaker groups share the ten hues out
 * evenly, the five that lie far apart first; any other ID, such as a speaker's, takes the hue of its hash.
 */
export function placeHue(id: string, listed: readonly string[]): number {
  const families = shareOut(listed, FAMILIES);
  const family = families.get(id);
  if (family === undefined) return hueOf(id);
  const before = [...families].filter(([other, own]) => own === family && other < id).length;
  return HUES[Number(family) + (before % 2) * FAMILIES.length] as number;
}

/** The light of a place's own hue. */
export function placeColourLight(id: string, listed: readonly string[]): Light {
  return LIGHTS.get(placeHue(id, listed)) as Light;
}

/** Five notes, each at one of the heights 0 (low) to 4 (high). */
export type Figure = readonly [number, number, number, number, number];

/** The twelve figures of places. `0 4 1 4 0` is not among them: it is the figure of the product's icon. */
export const FIGURES: readonly Figure[] = [
  [0, 3, 4, 2, 3],
  [4, 1, 3, 0, 2],
  [2, 0, 2, 4, 2],
  [4, 2, 0, 2, 4],
  [0, 2, 4, 2, 0],
  [4, 4, 2, 0, 0],
  [0, 0, 2, 4, 4],
  [4, 0, 3, 0, 4],
  [2, 4, 2, 0, 2],
  [0, 4, 4, 1, 1],
  [1, 1, 4, 1, 1],
  [0, 4, 4, 4, 0],
];

const FIGURE_KEYS = FIGURES.map((_, index) => String(index));

/**
 * The figure of a place, by its ID and never its name (ADR 0144). Up to twelve listed rooms and speaker
 * groups all differ; any other ID, such as a speaker's, takes the figure of its hash.
 */
export function placeFigure(id: string, listed: readonly string[]): Figure {
  const own = shareOut(listed, FIGURE_KEYS).get(id);
  return FIGURES[own === undefined ? fnv1a(id) % FIGURES.length : Number(own)] as Figure;
}
