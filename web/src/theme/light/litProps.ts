import type { CSSProperties } from 'react';
import type { Light } from '../bounds';

/** The props of a lit surface: the style sheet tints it with them (ADR 0139). */
export interface LitProps {
  readonly 'data-lit'?: '';
  readonly style?: CSSProperties;
}

const CLEAR: LitProps = {};

/**
 * Spread on the element that is lit; none for null (a gray card). React writes the custom property
 * through the CSSOM, which the production CSP allows (ADR 0048).
 */
export function litProps(light: Light | null): LitProps {
  if (!light) return CLEAR;
  return {
    'data-lit': '',
    style: { '--motif-ground': light.ground } as CSSProperties,
  };
}
