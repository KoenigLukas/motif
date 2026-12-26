// Hues and colours by identity (ADR 0124): the same ID gives the same colour on every device, and a
// rename never changes it. Pure functions: no DOM.

/**
 * The ten hues of the house (ADR 0142), clearly different and without a yellow. The first five lie far
 * apart, the second five between them.
 */
export const HUES = [5, 50, 145, 215, 290, 325, 25, 170, 250, 190] as const;

/** FNV-1a 32-bit over the UTF-16 code units of `s` (as String.charCodeAt), unsigned. */
export function fnv1a(s: string): number {
  let h = 0x811c9dc5;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h >>> 0;
}

/** The hue of anything that is drawn by its name or ID alone: a folder, a record. */
export function hueOf(key: string): number {
  return HUES[fnv1a(key) % HUES.length] as number;
}

/**
 * Shares `family` out over the IDs: walk the unique IDs in ascending order; each takes the member used
 * least so far, ties broken in the order fnv1a(id) % n, +1, +2, ... (mod n). Up to n IDs all differ,
 * above n the counts differ by at most one, and an ID that sorts last never changes an earlier one.
 */
export function shareOut<F extends string>(ids: readonly string[], family: readonly F[]): Map<string, F> {
  const sorted = [...new Set(ids)].sort();
  const n = family.length;
  const counts = new Array<number>(n).fill(0);
  const out = new Map<string, F>();
  for (const id of sorted) {
    const start = fnv1a(id) % n;
    let pick = start;
    for (let k = 1; k < n; k++) {
      const slot = (start + k) % n;
      if ((counts[slot] as number) < (counts[pick] as number)) pick = slot;
    }
    counts[pick] = (counts[pick] as number) + 1;
    out.set(id, family[pick] as F);
  }
  return out;
}
