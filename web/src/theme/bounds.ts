// The colour a playing surface is lit by (ADR 0124, ADR 0139), and the bounds that keep every colour
// derived from it readable. src/styles derives the rest with relative oklch().
import { maxSrgbChroma } from './gamut';

/** A colour in OKLCH: lightness 0..1, chroma, hue in degrees. */
export interface Oklch {
  l: number;
  c: number;
  h: number;
}

/** The value of --motif-ground. */
export interface Light {
  ground: string;
}

/** The fixed lightness and the chroma range of the ground: a grey cover still shows, a loud one stays calm. */
export const LIGHT_BOUNDS = { l: 0.5, min: 0.055, max: 0.105 } as const;

/**
 * [lightness, share of the chroma] a ground must fit into sRGB at. sRGB holds little green and turquoise at
 * these ends, so those hues stay as calm as the others instead of glowing.
 */
const HELD = [[0.25, 0.75], [0.85, 0.8]] as const;

/** The light of a surface from any colour: lightness fixed, chroma bounded inside sRGB. */
export function boundLight({ c, h }: Oklch): Light {
  const { l, min, max } = LIGHT_BOUNDS;
  const held = HELD.map(([lightness, share]) => maxSrgbChroma(lightness, h) / share);
  const chroma = Math.min(Math.max(c, min), max, 0.98 * maxSrgbChroma(l, h), ...held);
  return { ground: `oklch(${l} ${chroma.toFixed(3)} ${h.toFixed(1)})` };
}
