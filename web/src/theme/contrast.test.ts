// The contrast sweep of ADR 0124 and ADR 0139. A cover can have any colour, so no list of fixed pairs proves
// that text is readable. This test reads the formulas from src/styles/glass.css and tokens.css themselves,
// lays the surfaces over the page as the browser does, and holds every pair to WCAG 2.2 AA: once for the
// gray page, and once for a surface that plays, with every hue and the ends of the chroma range of
// boundLight in --motif-ground.
//
// The shades of the built-in avatars (ADR 0140) are read from Avatar.module.css and swept over every hue.
//
// Verifies: NFR-APP-002, FR-APP-016
import { describe, expect, it } from 'vitest';
import { LIGHT_BOUNDS, boundLight } from './bounds';
import { oklchToLinearSrgb } from './gamut';
import { HUES } from './hue';

// Untyped specifier, so the app's tsconfig (browser types only) needs no @types/node.
const NODE_FS: string = 'node:fs';
const { readFileSync } = (await import(/* @vite-ignore */ NODE_FS)) as {
  readFileSync(path: string, encoding: 'utf-8'): string;
};
const HERE = (import.meta as { dirname?: string }).dirname;
if (!HERE) throw new Error('import.meta.dirname is not set: run this test under Vitest on Node');
const read = (name: string): string => readFileSync(`${HERE}/../styles/${name}`, 'utf-8');

// ---------- The declarations of the real style sheets ----------
type Decls = Record<string, string>;

/** Custom properties by selector (at-rules in front), later blocks of the same selector on top. */
function parseBlocks(css: string): Map<string, Decls> {
  const blocks = new Map<string, Decls>();
  const path: string[] = [];
  let text = '';
  const close = (): void => {
    const found = blocks.get(path.join(' > ')) ?? {};
    const property = /^\s*(--[\w-]+)\s*:\s*([\s\S]+)$/.exec(text);
    if (property) found[property[1]!] = property[2]!.replace(/\s+/g, ' ').trim();
    blocks.set(path.join(' > '), found);
    text = '';
  };
  for (const ch of css.replace(/\/\*[\s\S]*?\*\//g, '')) {
    if (ch === '{') {
      path.push(text.replace(/\s+/g, ' ').trim());
      text = '';
    } else if (ch === ';') close();
    else if (ch === '}') {
      close();
      path.pop();
    } else text += ch;
  }
  return blocks;
}

const blocks = parseBlocks(`${read('glass.css')}\n${read('tokens.css')}`);
const block = (key: string): Decls => {
  const found = blocks.get(key);
  if (!found) throw new Error(`the style sheets have no block ${key}`);
  return found;
};
const LIT = ':root, [data-lit]';
const DARK = ":root[data-theme='dark'], :root[data-theme='dark'] [data-lit]";
const DARK_LIT = ":root[data-theme='dark'] [data-lit]";
const DARK_SYSTEM =
  "@media (prefers-color-scheme: dark) > :root:not([data-theme='light']), :root:not([data-theme='light']) [data-lit]";
const DARK_SYSTEM_LIT = "@media (prefers-color-scheme: dark) > :root:not([data-theme='light']) [data-lit]";
const MORE = '@media (prefers-contrast: more) > :root:root:root';
const page: Decls = { ...block(':root'), ...block(LIT) };
const more: Decls = { ...block(MORE), ...block(`${MORE}, :root:root:root [data-lit]`) };
const solid = block('@media (prefers-reduced-transparency: reduce) > :root:root:root');

/** One look: what the page computes, and what a surface that plays computes on top of it. */
interface Look {
  page: Decls;
  lit: Decls;
}
const light: Look = { page, lit: { ...page, ...block('[data-lit]') } };
const dark: Look = {
  page: { ...page, ...block(DARK) },
  lit: { ...light.lit, ...block(DARK), ...block(DARK_LIT) },
};
const plus = (look: Look, extra: Decls): Look => ({ page: { ...look.page, ...extra }, lit: { ...look.lit, ...extra } });
const THEMES: Record<string, Look> = {
  light,
  dark,
  'light, solid': plus(light, solid),
  'dark, solid': plus(dark, solid),
  'light, more contrast': plus(light, more),
  'dark, more contrast': plus(dark, more),
};

// ---------- The small part of CSS colour the sheets use ----------
/** Encoded sRGB and alpha, as the browser composites them. */
type Rgba = readonly [number, number, number, number];
/** A colour before it is painted: OKLCH and alpha. */
interface Color {
  l: number;
  c: number;
  h: number;
  a: number;
}

const encode = (x: number): number => {
  const v = Math.min(Math.max(x, 0), 1);
  return v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055;
};
const decode = (x: number): number => (x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4);
const luminance = (c: Rgba): number => 0.2126 * decode(c[0]) + 0.7152 * decode(c[1]) + 0.0722 * decode(c[2]);
const paint = ({ l, c, h, a }: Color): Rgba => {
  const [r, g, b] = oklchToLinearSrgb(l, c, h);
  return [encode(r), encode(g), encode(b), a];
};
const over = (top: Rgba, under: Rgba): Rgba => {
  const mix = (i: 0 | 1 | 2): number => top[i] * top[3] + under[i] * (1 - top[3]);
  return [mix(0), mix(1), mix(2), 1];
};
function fromRgb(r: number, g: number, b: number, a: number): Color {
  const [x, y, z] = [decode(r), decode(g), decode(b)];
  const l = Math.cbrt(0.4122214708 * x + 0.5363325363 * y + 0.0514459929 * z);
  const m = Math.cbrt(0.2119034982 * x + 0.6806995451 * y + 0.1073969566 * z);
  const s = Math.cbrt(0.0883024619 * x + 0.2817188376 * y + 0.6299787005 * z);
  const p = 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s;
  const q = 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s;
  return {
    l: 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s,
    c: Math.hypot(p, q),
    h: (Math.atan2(q, p) * 180) / Math.PI,
    a,
  };
}

/** Splits at the top level: `a, b(c, d)` at "," gives two parts. */
function split(text: string, at: string): string[] {
  const parts: string[] = [];
  let depth = 0;
  let from = 0;
  for (let i = 0; i < text.length; i++) {
    if (text[i] === '(') depth++;
    else if (text[i] === ')') depth--;
    else if (text[i] === at && depth === 0) {
      parts.push(text.slice(from, i));
      from = i + 1;
    }
  }
  return [...parts, text.slice(from)].map((part) => part.trim()).filter(Boolean);
}
const inside = (text: string): string => text.slice(text.indexOf('(') + 1, text.lastIndexOf(')'));

/** A token's value as a function of the ground: parsed once, evaluated for every light. */
type Value = (ground: Color) => Color;

function compiler(theme: Decls): (expression: string) => Value {
  const known = new Map<string, Value>();
  const expand = (text: string): string =>
    text.replace(/var\((--[\w-]+)\)/g, (_, name: string) => {
      const value = theme[name];
      if (value === undefined) throw new Error(`undefined token ${name}`);
      return expand(value);
    });
  /** A component: a number, l, c, h, max(), or calc() of a sum of products. */
  const component = (text: string): ((from: Color) => number) => {
    if (/^(calc|max)\(/.test(text)) {
      if (text.startsWith('max')) {
        const parts = split(inside(text), ',').map(component);
        return (from) => Math.max(...parts.map((part) => part(from)));
      }
      const terms = split(inside(text), '+').map((term) => split(term, '*').map((part) => component(/^\(/.test(part) ? `calc${part}` : part)));
      return (from) => terms.reduce((sum, factors) => sum + factors.reduce((product, part) => product * part(from), 1), 0);
    }
    if (text === 'l' || text === 'c' || text === 'h') return (from) => from[text];
    const n = Number(text);
    if (Number.isNaN(n)) throw new Error(`unknown component ${text}`);
    return () => n;
  };
  const compile = (expression: string): Value => {
    const text = expression.trim();
    if (text === 'var(--motif-ground)') return (ground) => ground;
    const hit = known.get(text);
    if (hit) return hit;
    let value: Value;
    const name = /^var\((--[\w-]+)\)$/.exec(text)?.[1];
    if (name) {
      if (theme[name] === undefined) throw new Error(`undefined token ${name}`);
      value = compile(theme[name]);
    } else if (text.startsWith('oklch(')) {
      const [channels = '', alpha = '1'] = split(inside(text), '/');
      const parts = split(channels, ' ');
      const source: Value = parts[0] === 'from' ? compile(parts[1]!) : () => ({ l: 0, c: 0, h: 0, a: 1 });
      const [l, c, h] = parts.slice(-3).map((part) => component(expand(part)));
      const a = component(expand(alpha));
      value = (ground) => {
        const from = source(ground);
        return { l: l!(from), c: c!(from), h: h!(from), a: a(from) };
      };
    } else if (text.startsWith('oklab(from ')) {
      // Only the lightness changes: `a b` are kept, so hue and chroma are too.
      const [channels = '', alpha = '1'] = split(inside(text), '/');
      const [, from = '', l = '', ...rest] = split(channels, ' ');
      if (rest.join(' ') !== 'a b') throw new Error(`unknown colour ${text}`);
      const [source, lightness, a] = [compile(from), component(expand(l)), component(expand(alpha))];
      value = (ground) => {
        const color = source(ground);
        return { ...color, l: lightness(color), a: a(color) };
      };
    } else if (/^#[0-9a-f]{6}$/.test(text)) {
      const [r, g, b] = [1, 3, 5].map((at) => parseInt(text.slice(at, at + 2), 16) / 255);
      const color = fromRgb(r!, g!, b!, 1);
      value = () => color;
    } else if (text.startsWith('rgb(')) {
      const [r, g, b, a = 1] = inside(text).split(/[\s/]+/).map(Number);
      const color = fromRgb(r! / 255, g! / 255, b! / 255, a);
      value = () => color;
    } else if (text.startsWith('color-mix(in oklab,')) {
      const [, first = '', second = ''] = split(inside(text), ',');
      const [, top = '', share = '0'] = /^(.*) ([\d.]+)%$/.exec(first) ?? [];
      const [one, two, t] = [compile(top), compile(second), Number(share) / 100];
      value = (ground) => mixOklab(one(ground), two(ground), t);
    } else throw new Error(`unknown colour ${text}`);
    known.set(text, value);
    return value;
  };
  return compile;
}

/** color-mix() of two opaque colours. */
function mixOklab(one: Color, two: Color, t: number): Color {
  const rad = Math.PI / 180;
  const at = (f: (c: Color) => number): number => f(one) * t + f(two) * (1 - t);
  const p = at((c) => c.c * Math.cos(c.h * rad));
  const q = at((c) => c.c * Math.sin(c.h * rad));
  return { l: at((c) => c.l), c: Math.hypot(p, q), h: Math.atan2(q, p) / rad, a: 1 };
}

// ---------- Every light a cover can give ----------
/** The gray of what is not lit: the registered initial value of --motif-ground. */
const GRAY: Color = { l: 0.5, c: 0, h: 0, a: 1 };
const GROUNDS: Color[] = [];
for (let h = 0; h < 360; h += 2) {
  // Outside the range on both sides, so the bounds themselves are what is swept.
  for (const c of [0, (LIGHT_BOUNDS.min + LIGHT_BOUNDS.max) / 2, 1]) {
    const [l, chroma, hue] = /^oklch\((\S+) (\S+) (\S+)\)$/.exec(boundLight({ l: 0.5, c, h }).ground)!.slice(1).map(Number);
    GROUNDS.push({ l: l!, c: chroma!, h: hue!, a: 1 });
  }
}

// ---------- What stands on what ----------
/** Layers from the top down; the page is below them. */
const PAGE: Record<string, readonly string[]> = {
  'the page': [],
  'a card': ['sheet'],
};
const LIT_PANES: Record<string, readonly string[]> = {
  'the light corner of a playing pane': ['lamp'],
  'a playing pane': ['pane'],
  'the far corner of a playing pane': ['deep'],
  'a gray card on a playing pane': ['sheet'],
};
/** Bars, menus and dialogs lie over the page: also over a white or a black cover. */
const OVERLAYS: Record<string, readonly string[]> = {
  'a bar': ['dense'],
  'the light corner of the bar': ['dense-lit'],
  'a menu or dialog': ['float'],
  // CoverTile.module.css: the menu button, on a cover of any colour. White and black are the ends of all of them.
  'a button on a cover': ['disc'],
  'a touched button on a cover': ['base'],
};
const MARKS: Record<string, readonly string[]> = {
  '': [],
  'a quiet mark on ': ['fill'],
  'a raised mark on ': ['fill-2'],
  'a touched raised mark on ': ['fill-3'],
  'a groove in ': ['hole'],
  'a text field in ': ['well'],
};
const NO_SLIDER = new Set(['the page', 'the light corner of the bar']);
/** The glyphs of a control and a state need 3:1, writing 4.5:1. */
const TEXT = 4.5;
const SHAPE = 3;

type Worst = Map<string, { ratio: number; need: number; hue: number }>;

const FOREGROUNDS: readonly (readonly [name: string, token: string, need: number])[] = [
  ['text', 'color-text', TEXT],
  ['quiet text', 'color-text-muted', TEXT],
  ['accent text', 'color-accent', TEXT],
  ['a link', 'color-link', TEXT],
  ['success', 'color-success', TEXT],
  ['warning', 'color-warning', TEXT],
  ['danger', 'color-danger', TEXT],
  ['the focus ring', 'color-focus-ring', SHAPE],
  ['the edge of a control', 'color-border-strong', SHAPE],
  ['the ring of what is chosen', 'chosen', SHAPE],
  ['the light end of the main action', 'gem-top', SHAPE],
  ['the dark end of the main action', 'gem-end', SHAPE],
  ['the filled part of a volume slider', 'lit', SHAPE],
  ['the lamp of what sounds', 'signal-on', SHAPE],
];
/** Pairs that belong together, wherever they stand. */
const PAIRS: readonly (readonly [name: string, front: string, back: string, need: number])[] = [
  ['the label on the light end of the main action', 'on-accent', 'gem-top', TEXT],
  ['the label on the dark end of the main action', 'on-accent', 'gem-end', TEXT],
  ['the label on the accent', 'color-accent-text', 'color-accent', TEXT],
  ['the label on the touched accent', 'color-accent-text', 'color-accent-hover', TEXT],
  ['the label on danger', 'color-danger-on', 'color-danger', TEXT],
  ['the success notice', 'color-success-text', 'color-success-bg', TEXT],
  ['the success symbol of its notice', 'color-success', 'color-success-bg', SHAPE],
  ['the warning notice', 'color-warning-text', 'color-warning-bg', TEXT],
  ['the warning symbol of its notice', 'color-warning', 'color-warning-bg', SHAPE],
  ['the danger notice', 'color-danger-text', 'color-danger-bg', TEXT],
  ['the danger symbol of its notice', 'color-danger', 'color-danger-bg', SHAPE],
  ['the focus ring on its halo', 'color-focus-ring', 'color-focus-halo', SHAPE],
];

/** The worst ratio of every pair over the given grounds, for one set of declarations. */
function sweep(theme: Decls, panes: Record<string, readonly string[]>, grounds: readonly Color[]): Worst {
  const compile = compiler(theme);
  const token = (name: string): Value => compile(`var(--motif-${name})`);
  // The page is one gray, lighter by the glow at its top.
  const wall = compile('var(--motif-wall)')(GRAY);
  const walls = [paint(wall), paint({ ...wall, l: wall.l + Number(theme['--motif-glow']) })];
  const anything: Rgba[] = [...walls, [1, 1, 1, 1], [0, 0, 0, 1]];

  const surfaces = [
    ...Object.entries(panes).map(([name, layers]) => ({ name, layers, under: walls })),
    ...Object.entries(OVERLAYS).map(([name, layers]) => ({ name, layers, under: anything })),
  ].flatMap(({ name, layers, under }) =>
    // Sliders lie on panes, on the middle of the bar and in dialogs.
    Object.entries(MARKS).filter(([, marks]) => marks[0] !== 'hole' || !NO_SLIDER.has(name)).map(([mark, marks]) => ({
      name: `${mark}${name}`,
      on: name,
      mark: marks[0] ?? '',
      layers: [...marks, ...layers].map(token),
      under,
    })),
  );

  const worst: Worst = new Map();
  const note = (name: string, a: number, b: number, need: number, hue: number): void => {
    const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    const found = worst.get(name);
    if (!found || ratio < found.ratio) worst.set(name, { ratio, need, hue });
  };
  const fronts = FOREGROUNDS.map(([name, id, need]) => ({ name, id, need, value: token(id) }));
  const pairs = PAIRS.map(([name, front, back, need]) => ({ name, front: token(front), back: token(back), need }));

  for (const ground of grounds) {
    const drawn = fronts.map((front) => ({ ...front, y: luminance(paint(front.value(ground))) }));
    for (const surface of surfaces) {
      const layers = surface.layers.map((value) => paint(value(ground)));
      for (const under of surface.under) {
        const y = luminance(layers.reduceRight((below, color) => over(color, below), under));
        for (const front of drawn) {
          const need = needed(front.id, front.need, surface.mark, surface.on);
          if (need !== null) note(`${front.name} on ${surface.name}`, front.y, y, need, ground.h);
        }
      }
    }
    for (const { name, front, back, need } of pairs) {
      note(name, luminance(paint(front(ground))), luminance(paint(back(ground))), need, ground.h);
    }
  }
  return worst;
}

/** The contrast a foreground needs on a mark on a surface, or null where the two never meet. */
function needed(id: string, need: number, mark: string, surface: string): number | null {
  // The dots of the menu, nothing else.
  if (surface.endsWith('on a cover')) return mark === '' && id === 'color-text' ? SHAPE : null;
  // A groove holds the filled part of a slider only.
  if (mark === 'hole') return ['gem-top', 'gem-end', 'lit'].includes(id) ? need : null;
  // Only a button is raised and touched, and no field or box lies in one.
  if (mark === 'fill-3' && id === 'color-border-strong') return null;
  return need;
}

describe('contrast of the gray page and of a surface lit by any cover (ADR 0139)', () => {
  // Verifies: NFR-APP-002, FR-APP-016
  it.each(Object.keys(THEMES))('holds WCAG 2.2 AA on every surface and hue: %s', (theme) => {
    const { page: still, lit } = THEMES[theme]!;
    const misses = [...sweep(still, PAGE, [GRAY]), ...sweep(lit, LIT_PANES, GROUNDS)]
      .filter(([, pair]) => !(pair.ratio >= pair.need))
      .map(([name, pair]) => `${name}: ${pair.ratio.toFixed(2)}:1 at hue ${pair.hue} (needs ${pair.need}:1)`);
    expect(misses).toEqual([]);
  });

  // Verifies: FR-APP-016
  it('gives the chosen dark theme and the dark system theme the same values', () => {
    expect(block(DARK_SYSTEM)).toEqual(block(DARK));
    expect(block(DARK_SYSTEM_LIT)).toEqual(block(DARK_LIT));
  });

  // Verifies: NFR-APP-002
  it.each(['light', 'dark'])('draws a built-in avatar at 3:1 on its ground in every hue: %s', (theme) => {
    const art = parseBlocks(read('../components/Avatar.module.css')).get('.avatar .art')!;
    const misses: string[] = [];
    for (let hue = 0; hue < 360; hue += 2) {
      const compile = compiler({ ...THEMES[theme]!.page, ...art, '--face-hue': String(hue) });
      const y = (shade: string): number => luminance(paint(compile(`var(--face-${shade})`)(GRAY)));
      // The figure on its ground, and the eyes and muzzle on the figure.
      for (const back of ['ground', 'pale']) {
        const ratio = (y(back) + 0.05) / (y('deep') + 0.05);
        if (!(ratio >= SHAPE)) misses.push(`${back}: ${ratio.toFixed(2)}:1 at hue ${hue}`);
      }
    }
    expect(misses).toEqual([]);
  });

  // Verifies: NFR-APP-002, FR-APP-016
  it.each(Object.keys(THEMES))('draws the symbol and the name on the colour of a place in every hue: %s', (theme) => {
    const folder = [...read('../components/CoverTile.module.css').matchAll(/oklch\(from var\(--motif-tile\).*\)(?=,?$)/gm)].map(([end]) => end);
    expect(folder).toHaveLength(2);
    const misses: string[] = [];
    for (let hue = 0; hue < 360; hue += 2) {
      const compile = compiler({ ...THEMES[theme]!.page, ...block('[data-hue]'), '--motif-hue': String(hue) });
      const y = (colour: string): number => luminance(paint(compile(colour)(GRAY)));
      const tile = 'var(--motif-tile)';
      for (const [front, back, need] of [
        ...[tile, ...folder].map((ground) => ['var(--motif-symbol)', ground, SHAPE] as const),
        ['var(--motif-ink)', tile, TEXT] as const,
      ]) {
        const [a, b] = [y(front), y(back)];
        const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
        if (!(ratio >= need)) misses.push(`${front} on ${back}: ${ratio.toFixed(2)}:1 at hue ${hue}`);
      }
    }
    expect(misses).toEqual([]);
  });

  // Verifies: NFR-APP-002, FR-APP-016
  it.each(Object.keys(THEMES))('draws the front hills at 3:1 on the tile of every place, quiet and playing: %s', (theme) => {
    // The ball and the hills behind are decoration (ADR 0144).
    const misses: string[] = [];
    for (const [state, look] of Object.entries(THEMES[theme]!)) {
      for (const hue of HUES) {
        const compile = compiler({ ...look, ...block('[data-hue]'), '--motif-hue': String(hue) });
        const y = (name: string): number => luminance(paint(compile(`var(--motif-${name})`)(GRAY)));
        const [a, b] = [y('hill'), y('tile')];
        const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
        if (!(ratio >= SHAPE)) misses.push(`${state}: ${ratio.toFixed(2)}:1 at hue ${hue}`);
      }
    }
    expect(misses).toEqual([]);
  });
});
