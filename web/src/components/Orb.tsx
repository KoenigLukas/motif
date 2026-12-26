import { joinClasses } from './classNames';
import styles from './Orb.module.css';

/** `lit`: all is well. `beat`: something is on its way and comes by itself. `gone`: gray, there is nothing here. */
export type OrbState = 'lit' | 'beat' | 'gone';

export interface OrbProps {
  readonly state?: OrbState;
  /** `lg` (default) stands above a title, `sm` beside a line of text. */
  readonly size?: 'lg' | 'sm';
  readonly className?: string;
}

/** The ball of the house, the sign of motif. Decorative: the words beside it say what it shows. */
export function Orb({ state = 'lit', size = 'lg', className }: OrbProps) {
  return <span aria-hidden="true" data-orb={state} className={joinClasses(styles.orb, size === 'sm' && styles.sm, className)} />;
}
