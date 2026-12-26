import { joinClasses } from './classNames';
import styles from './LevelMeter.module.css';

export interface LevelMeterProps {
  /** Moves while sound is playing; at rest the bars stand still. Reduced motion always rests. */
  readonly active?: boolean;
  readonly className?: string;
}

const BARS = [0, 5, 10, 15] as const;

/** Four bars of a level meter: the glyph of "Playing" (ADR 0119). Decorative; the text beside it says the state. */
export function LevelMeter({ active = true, className }: LevelMeterProps) {
  return (
    <svg
      viewBox="0 0 18 16"
      className={joinClasses(styles.meter, className)}
      data-icon="playing"
      data-active={active || undefined}
      aria-hidden="true"
      focusable="false"
    >
      {BARS.map((x) => (
        <rect key={x} x={x} y="0" width="3" height="16" rx="1" />
      ))}
    </svg>
  );
}
