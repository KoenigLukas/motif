// The colour of a cover (ADR 0124): its pixels are grouped into a few colours with their area,
// then scored as the style lab does with the ground of its four fixed ones (LAB.light in
// web/design/prototypes/style-lab/engine.js). Pure and deterministic: no DOM.
import { boundLight, type Light, type Oklch } from '../bounds';

/** A colour of the cover and the share of the visible pixels it covers. */
interface Patch extends Oklch {
  share: number;
}

interface Group {
  L: number;
  a: number;
  b: number;
  n: number;
}

/** The lab's weight of a colour, by its place in the order of area. */
const GROUND_LEAD = [1, 0.45, 0.4, 0.3];
/** Below this share a colour fades out of the choice, so an edge or a speck never decides. */
const GROUND_SHARE = 0.1;
const MIN_SHARE = 0.01;

/** Below this chroma, or this spread between the sRGB channels, a colour is grey and its hue is noise. */
const GREY_CHROMA = 0.02;
const GREY_SPREAD = 10;
/** Colours nearer than this in OKLab (lightness counts half) are one. */
const SAME_COLOUR = 0.08;

/** Black and white music: the calmest light the bounds allow, on a cool silver hue. */
const SILVER: Oklch = { l: 0, c: 0, h: 250 };

const linear = (value: number): number => {
  const v = value / 255;
  return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
};

/** sRGB (0 to 255) to OKLab, the inverse of oklchToLinearSrgb in ../gamut. */
function srgbToOklab(red: number, green: number, blue: number): [number, number, number] {
  const r = linear(red);
  const g = linear(green);
  const b = linear(blue);
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  return [
    0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s,
    1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s,
    0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s,
  ];
}

/** The colours of the visible pixels, largest area first. */
function patches(pixels: ArrayLike<number>): Patch[] {
  // Like pixels first (16 steps per channel), so the grouping below runs over few entries.
  const bins = new Map<number, Group>();
  let visible = 0;
  for (let i = 0; i + 3 < pixels.length; i += 4) {
    if ((pixels[i + 3] as number) < 128) continue;
    const r = pixels[i] as number;
    const g = pixels[i + 1] as number;
    const b = pixels[i + 2] as number;
    const grey = Math.max(r, g, b) - Math.min(r, g, b) < GREY_SPREAD;
    const [L, labA, labB] = srgbToOklab(r, g, b);
    const key = ((r >> 4) << 8) | ((g >> 4) << 4) | (b >> 4);
    const bin = bins.get(key) ?? { L: 0, a: 0, b: 0, n: 0 };
    bin.L += L;
    bin.a += grey ? 0 : labA;
    bin.b += grey ? 0 : labB;
    bin.n += 1;
    bins.set(key, bin);
    visible += 1;
  }

  const groups: Group[] = [];
  const ordered = [...bins].sort(([keyA, a], [keyB, b]) => b.n - a.n || keyA - keyB);
  for (const [, bin] of ordered) {
    const near = groups.find(
      (group) =>
        Math.hypot(
          (group.L / group.n - bin.L / bin.n) / 2,
          group.a / group.n - bin.a / bin.n,
          group.b / group.n - bin.b / bin.n,
        ) < SAME_COLOUR,
    );
    if (near) {
      near.L += bin.L;
      near.a += bin.a;
      near.b += bin.b;
      near.n += bin.n;
    } else {
      groups.push({ ...bin });
    }
  }

  return groups
    .sort((a, b) => b.n - a.n)
    .map(({ L, a, b, n }) => ({
      l: L / n,
      c: Math.hypot(a, b) / n,
      h: ((Math.atan2(b, a) * 180) / Math.PI + 360) % 360,
      share: n / visible,
    }))
    .filter((patch) => patch.share >= MIN_SHARE);
}

const lead = (weights: readonly number[], rank: number): number => weights[Math.min(rank, weights.length - 1)] as number;

function best<T>(list: readonly T[], score: (item: T) => number): T | undefined {
  let winner: T | undefined;
  let top = -Infinity;
  for (const item of list) {
    const value = score(item);
    if (value > top) {
      winner = item;
      top = value;
    }
  }
  return winner;
}

/**
 * The light of a cover from its RGBA pixels (drawn small, about 32 by 32): the largest area that has
 * a colour. A black-and-white cover gives silver. Null when no pixel is visible.
 */
export function coverLight(pixels: ArrayLike<number>): Light | null {
  const all = patches(pixels).map((patch, rank) => ({ ...patch, rank }));
  if (all.length === 0) return null;
  const coloured = all.filter((patch) => patch.c >= GREY_CHROMA);
  const ground = best(
    coloured,
    (patch) => Math.min(patch.c, 0.07) * lead(GROUND_LEAD, patch.rank) * Math.min(1, patch.share / GROUND_SHARE),
  );
  if (!ground) return boundLight(SILVER);
  return boundLight(ground);
}
