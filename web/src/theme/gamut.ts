// OKLCH and the sRGB gamut (ADR 0124): a colour outside sRGB would be clipped by the browser, so its
// lightness and its contrast would no longer be what the formula says. Pure functions, no DOM.

const DEG = Math.PI / 180;

/** OKLCH to linear sRGB (Björn Ottosson's matrices). */
export function oklchToLinearSrgb(L: number, C: number, H: number): [number, number, number] {
  const h = H * DEG;
  const a = C * Math.cos(h);
  const b = C * Math.sin(h);
  const l_ = L + 0.3963377774 * a + 0.2158037573 * b;
  const m_ = L - 0.1055613458 * a - 0.0638541728 * b;
  const s_ = L - 0.0894841775 * a - 1.291485548 * b;
  const l = l_ * l_ * l_;
  const m = m_ * m_ * m_;
  const s = s_ * s_ * s_;
  return [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ];
}

function inGamut(L: number, C: number, H: number): boolean {
  const [r, g, b] = oklchToLinearSrgb(L, C, H);
  const lo = -1e-6;
  const hi = 1 + 1e-6;
  return r >= lo && r <= hi && g >= lo && g <= hi && b >= lo && b <= hi;
}

const cmaxCache = new Map<string, number>();

/** The largest OKLCH chroma inside sRGB at lightness L and hue H (binary search, 24 steps, cached). */
export function maxSrgbChroma(L: number, H: number): number {
  const key = `${L}|${H}`;
  const hit = cmaxCache.get(key);
  if (hit !== undefined) return hit;
  let lo = 0;
  let hi = 0.4;
  for (let i = 0; i < 24; i++) {
    const mid = (lo + hi) / 2;
    if (inGamut(L, mid, H)) lo = mid;
    else hi = mid;
  }
  cmaxCache.set(key, lo);
  return lo;
}
