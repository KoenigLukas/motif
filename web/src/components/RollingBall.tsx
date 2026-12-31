import type { CSSProperties } from 'react';
import styles from './RollingBall.module.css';

export interface RollingBallProps {
  /** Which of the rooms this is, from 0. */
  readonly at: number;
  /** How many rooms the ball rolls through before it starts again. */
  readonly of: number;
}

/**
 * The ball of the logo in an empty picture of something that loads: one ball for all pictures of a list, which leaves
 * each at its right edge and enters the next at its left (ADR 0192). The picture clips it (`overflow: hidden`). Decorative.
 */
export function RollingBall({ at, of }: RollingBallProps) {
  return <span className={styles.track} data-rolling-ball={at} style={{ '--at': at, '--of': of } as CSSProperties} aria-hidden="true" />;
}
