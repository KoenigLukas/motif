import { useId } from 'react';
import { joinClasses } from './classNames';
import { LOGO_BALL, LOGO_BALL_SHADOW, LOGO_DEPTH, LOGO_FRONT, LOGO_ROOMS } from './logoArt';
import styles from './LogoMark.module.css';

/**
 * `rest`: the ball lies in the second room. `arrive`: it rolls there once. `roll`: it goes from room to room for as long
 * as motif works on something that comes by itself. `gone`: a gray ball, something is not there.
 */
export type LogoState = 'rest' | 'arrive' | 'roll' | 'gone';

export interface LogoMarkProps {
  readonly state?: LogoState;
  /** Sets the size. */
  readonly className?: string | undefined;
}

/** The logo of motif: two houses that form an M, dark by day and lit at night, and the ball in one of them (ADR 0192). Decorative. */
export function LogoMark({ state = 'rest', className }: LogoMarkProps) {
  const id = useId();
  return (
    <svg
      viewBox="5 5 54 54"
      className={joinClasses(styles.logo, className)}
      data-logo={state}
      aria-hidden="true"
      focusable="false"
    >
      <radialGradient id={`${id}ball`} cx=".36" cy=".3" r=".8">
        <stop offset="0" className={styles.light} />
        <stop offset=".55" className={styles.middle} />
        <stop offset="1" className={styles.shade} />
      </radialGradient>
      <clipPath id={`${id}doors`}>
        {LOGO_ROOMS.map((room) => <path key={room.door} d={room.door} />)}
      </clipPath>
      {LOGO_DEPTH.map(([path, colour]) => <path key={path} d={path} style={{ fill: colour, stroke: colour }} strokeWidth=".25" />)}
      <path className={styles.front} d={LOGO_FRONT} />
      {LOGO_ROOMS.map((room) => <path key={room.door} className={styles.jamb} d={room.door} />)}
      <g clipPath={`url(#${id}doors)`}>
        {LOGO_ROOMS.map((room) => (
          <g key={room.door}>
            <path className={styles.floor} d={room.floor} />
            <path className={styles.wall} d={room.wall} />
          </g>
        ))}
        <g className={styles.ball}>
          <path className={styles.shadow} d={LOGO_BALL_SHADOW} />
          <circle cx={LOGO_BALL.x} cy={LOGO_BALL.y} r={LOGO_BALL.r} fill={`url(#${id}ball)`} />
        </g>
      </g>
    </svg>
  );
}
