import { createElement } from 'react';
import { litProps } from '../theme/light/litProps';
import { joinClasses } from './classNames';
import type { SurfaceProps } from './Pane';
import styles from './Plate.module.css';

export type PlateProps = SurfaceProps;

/**
 * The quiet surface for dense content (forms, speaker rows, members): gray, or a breath of the
 * light of what plays there.
 */
export function Plate({ light = null, low = false, as = 'div', className, style, children, ...rest }: PlateProps) {
  const lit = litProps(light);
  return createElement(
    as,
    {
      ...rest,
      ...lit,
      style: { ...style, ...lit.style },
      className: joinClasses(styles.plate, className),
      'data-surface': 'plate',
      'data-low': light && low ? '' : undefined,
    },
    children,
  );
}
