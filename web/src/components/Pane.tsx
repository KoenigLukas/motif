import { createElement, type HTMLAttributes, type ReactNode } from 'react';
import type { Light } from '../theme/bounds';
import { litProps } from '../theme/light/litProps';
import { joinClasses } from './classNames';
import styles from './Pane.module.css';

export type SurfaceTag = 'div' | 'section' | 'article' | 'li' | 'header' | 'aside' | 'footer';

export interface SurfaceProps extends Omit<HTMLAttributes<HTMLElement>, 'children'> {
  /** The light of what plays here (usePlaceLight); null or absent: gray (ADR 0139). */
  readonly light?: Light | null | undefined;
  /** The music is paused or awaited: the same light, lower. */
  readonly low?: boolean;
  readonly as?: SurfaceTag;
  readonly children?: ReactNode;
}

export interface PaneProps extends SurfaceProps {
  /** Nobody answers here (all speakers offline): only the outline is left. */
  readonly dimmed?: boolean;
}

/**
 * A place or a playback as a large card: tinted by its own cover while it plays, gray while it is
 * quiet (styles/glass.css).
 */
export function Pane({ light = null, low = false, dimmed = false, as = 'div', className, style, children, ...rest }: PaneProps) {
  const lit = litProps(light);
  return createElement(
    as,
    {
      ...rest,
      ...lit,
      style: { ...style, ...lit.style },
      className: joinClasses(styles.pane, className),
      'data-surface': 'pane',
      'data-low': light && low ? '' : undefined,
      'data-dim': dimmed ? '' : undefined,
    },
    children,
  );
}
