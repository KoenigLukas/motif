import type { Figure } from '../theme/light';
import { joinClasses } from './classNames';
import styles from './FigureBars.module.css';

export interface FigureBarsProps {
  /** The figure of the place that plays (`usePlaceFigure`). */
  readonly figure: Figure;
  readonly className?: string | undefined;
}

/**
 * The mark of a place that plays (ADR 0144): its figure as five small bars in the colour of the text. A song
 * or the state of a speaker has the LevelMeter. The bars are lit one after another, always, so the mark is
 * drawn only while the music sounds (ADR 0160); reduced motion holds it still. Decorative; the text beside it says the state.
 */
export function FigureBars({ figure, className }: FigureBarsProps) {
  return (
    <svg
      viewBox="0 0 84 72"
      className={joinClasses(styles.bars, className)}
      data-icon="playing"
      data-active=""
      aria-hidden="true"
      focusable="false"
    >
      {figure.map((note, index) => (
        <rect key={index} x={1 + 17.5 * index} y={50 - 12 * note} width="12" height={22 + 12 * note} rx="6" />
      ))}
    </svg>
  );
}
