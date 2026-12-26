import type { CSSProperties } from 'react';
import type { Figure } from '../theme/light';
import { joinClasses } from './classNames';
import styles from './PlaceHills.module.css';

export interface PlaceHillsProps {
  /** The figure of the place (`usePlaceFigure`). */
  readonly figure: Figure;
  /** The ball goes from note to note while music sounds; at rest it lies on the third. Reduced motion always rests. */
  readonly moving?: boolean;
  readonly className?: string | undefined;
}

/** The figure as a soft skyline in a box of 100 x 100, closed at the bottom. */
function skyline(figure: Figure): string {
  const heights = figure.map((note) => 72.5 - 11 * note);
  const points = [
    [-6, (heights[0] as number) + 4],
    ...heights.map((y, index) => [10 + 20 * index, y]),
    [106, (heights[4] as number) + 4],
  ] as [number, number][];
  const curve = points.slice(1).map(([x, y], index) => {
    const [fromX, fromY] = points[index] as [number, number];
    const middle = (fromX + x) / 2;
    return `C${middle} ${fromY},${middle} ${y},${x} ${y}`;
  });
  return `M-6 100L${(points[0] as [number, number]).join(' ')}${curve.join('')}L106 100Z`;
}

/** Where the ball lies on each note, as the style sheet moves it. */
function ballSpots(figure: Figure): CSSProperties {
  return Object.fromEntries(
    figure.map((note, index) => [`--note-${index}`, `translate(${10 + 20 * index}px, ${(72 - 8.8 * note).toFixed(1)}px)`]),
  );
}

/**
 * The picture of a place without a cover (ADR 0144): its figure as hills, the reversed figure paler behind
 * them, and a ball on a note. It fills its box, which gives the size, the corners and, with `hueProps`,
 * the colour. Decorative.
 */
export function PlaceHills({ figure, moving = false, className }: PlaceHillsProps) {
  const [a, b, c, d, e] = figure;
  return (
    <svg
      viewBox="0 0 100 100"
      className={joinClasses(styles.hills, className)}
      data-place-hills=""
      data-active={moving || undefined}
      aria-hidden="true"
      focusable="false"
    >
      <path className={styles.back} d={skyline([e, d, c, b, a])} transform="translate(0 6) scale(1 .8)" />
      <path d={skyline(figure)} transform="translate(0 22) scale(1 .8)" />
      <circle className={styles.ball} r="8" style={ballSpots(figure)} />
    </svg>
  );
}
