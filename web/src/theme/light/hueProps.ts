import type { CSSProperties } from 'react';

/** The props of an element with a colour of its own: the style sheet makes --motif-tile and --motif-symbol of them. */
export interface HueProps {
  readonly 'data-hue'?: '';
  readonly style?: CSSProperties;
}

const NONE: HueProps = {};

/** Spread on the element that has the colour (ADR 0142); none for null (gray). Written as litProps does. */
export function hueProps(hue: number | null): HueProps {
  return hue === null ? NONE : { 'data-hue': '', style: { '--motif-hue': hue } as CSSProperties };
}
