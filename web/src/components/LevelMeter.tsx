import { joinClasses } from './classNames';
import styles from './LevelMeter.module.css';

export interface LevelMeterProps {
  readonly className?: string | undefined;
}

const BARS = [0, 5, 10, 15] as const;

/**
 * Four bars of a level meter: the glyph of "Playing" (ADR 0119). It always moves, so it is drawn only while
 * the music sounds (ADR 0160); reduced motion holds it still. Decorative; the text beside it says the state.
 */
export function LevelMeter({ className }: LevelMeterProps) {
  return (
    <svg
      viewBox="0 0 18 16"
      className={joinClasses(styles.meter, className)}
      data-icon="playing"
      data-active=""
      aria-hidden="true"
      focusable="false"
    >
      {BARS.map((x) => (
        <rect key={x} x={x} y="0" width="3" height="16" rx="1" />
      ))}
    </svg>
  );
}
