import { describe, expect, it } from 'vitest';

// Untyped specifiers, so the app's tsconfig (browser types only) needs no @types/node.
const NODE_FS: string = 'node:fs';
const { readFileSync, readdirSync } = (await import(/* @vite-ignore */ NODE_FS)) as {
  readFileSync(path: string, encoding: 'utf-8'): string;
  readdirSync(path: string, options: { recursive: true }): string[];
};
const SRC = `${(import.meta as { dirname?: string }).dirname}/..`;

describe('design tokens', () => {
  // Verifies: FR-APP-016
  it('defines every --motif-* name that the app reads without a fallback', () => {
    const files = readdirSync(SRC, { recursive: true })
      .filter((name) => /\.(css|tsx?)$/.test(name) && !/\.test\.tsx?$/.test(name))
      .map((name) => ({ name, text: readFileSync(`${SRC}/${name}`, 'utf-8').replace(/\/\*[\s\S]*?\*\//g, '') }));
    const defined = new Set(
      files.flatMap(({ text }) => [
        ...[...text.matchAll(/(--motif-[\w-]+)\s*:/g)].map((found) => found[1]!),
        ...[...text.matchAll(/@property\s+(--motif-[\w-]+)/g)].map((found) => found[1]!),
      ]),
    );
    const missing = files.flatMap(({ name, text }) =>
      [...text.matchAll(/var\(\s*(--motif-[\w-]+)\s*\)/g)]
        .map((found) => found[1]!)
        .filter((token) => !defined.has(token))
        .map((token) => `${token} in ${name}`),
    );
    expect(missing).toEqual([]);
  });
});
