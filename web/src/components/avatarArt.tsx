import type { ReactNode } from 'react';
import styles from './Avatar.module.css';

/**
 * The drawings of the built-in avatar set (FEAT-083, ADR 0140): ten animals on a 64 × 64 field, each in
 * four shades of its own soft colour. The shades are made from the hue in Avatar.module.css.
 */
export interface AvatarArt {
  /** The OKLCH hue of the picture. No yellow, and neighbours in the picker lie far apart. */
  readonly hue: number;
  readonly drawing: ReactNode;
}

const { deep, mid, pale, deepLine, paleLine } = styles;

/** Draws its content twice: as it is, and mirrored to the right half. */
function Both({ children }: { readonly children: ReactNode }) {
  return (
    <>
      {children}
      <g transform="matrix(-1 0 0 1 64 0)">{children}</g>
    </>
  );
}

function Eyes({ x = 24.5, y, r = 2.6, shade = pale }: { readonly x?: number; readonly y: number; readonly r?: number; readonly shade?: string }) {
  return (
    <Both>
      <circle className={shade} cx={x} cy={y} r={r} />
    </Both>
  );
}

export const AVATAR_ART: Readonly<Record<string, AvatarArt>> = {
  cat: {
    hue: 250,
    drawing: (
      <>
        <path className={deep} d="M13 11 26 19h12l13-8v24a19 18 0 0 1-38 0Z" />
        <Both>
          <path className={mid} d="m17 18 6 4-6 4Z" />
          <path className={paleLine} strokeWidth="1.8" d="m20 42-5 1.5" />
        </Both>
        <Eyes y={34} />
        <path className={mid} d="M28.5 40h7L32 44Z" />
      </>
    ),
  },
  dog: {
    hue: 350,
    drawing: (
      <>
        <rect className={deep} x="16" y="14" width="32" height="40" rx="15" />
        <Both>
          <path className={mid} d="M20 13C7 12 7 28 10 40c7 0 11-10 12-22Z" />
        </Both>
        <ellipse className={pale} cx="32" cy="43" rx="8.5" ry="7.5" />
        <ellipse className={deep} cx="32" cy="40" rx="3.6" ry="2.6" />
        <Eyes x={25.5} y={30} />
      </>
    ),
  },
  fox: {
    hue: 40,
    drawing: (
      <>
        <path className={deep} d="m9 12 14 9h18l14-9c1 20-9 33-23 43C18 45 8 32 9 12Z" />
        <Both>
          <path className={pale} d="M10.5 29C20 31 28 38 32 55 20 46.5 13 38 10.5 29Z" />
          <path className={mid} d="m13 18 7 4.5-6 4.5Z" />
        </Both>
        <circle className={deep} cx="32" cy="52" r="3.4" />
        <Eyes y={31} r={2.5} />
      </>
    ),
  },
  bear: {
    hue: 285,
    drawing: (
      <>
        <Both>
          <circle className={deep} cx="16.5" cy="18.5" r="8" />
          <circle className={mid} cx="16.5" cy="18.5" r="4" />
        </Both>
        <circle className={deep} cx="32" cy="35" r="20.5" />
        <ellipse className={pale} cx="32" cy="42.5" rx="9" ry="7.2" />
        <ellipse className={deep} cx="32" cy="39.5" rx="3.8" ry="2.7" />
        <Eyes x={24} y={31} />
      </>
    ),
  },
  panda: {
    hue: 170,
    drawing: (
      <>
        <Both>
          <circle className={deep} cx="16.5" cy="17.5" r="7.5" />
        </Both>
        <circle className={pale} cx="32" cy="35" r="20.5" />
        <Both>
          <ellipse className={deep} cx="23.5" cy="33" rx="5.2" ry="6.5" transform="rotate(28 23.5 33)" />
        </Both>
        <Eyes y={32.5} r={2} />
        <ellipse className={deep} cx="32" cy="42" rx="3.4" ry="2.4" />
        <path className={deepLine} strokeWidth="1.8" d="M28.5 46.5q3.5 2.5 7 0" />
      </>
    ),
  },
  rabbit: {
    hue: 15,
    drawing: (
      <>
        <Both>
          <ellipse className={deep} cx="23.5" cy="18" rx="5.6" ry="14.5" transform="rotate(-7 23.5 18)" />
          <ellipse className={mid} cx="23.5" cy="18" rx="2.4" ry="9.5" transform="rotate(-7 23.5 18)" />
        </Both>
        <ellipse className={deep} cx="32" cy="41" rx="17" ry="14.5" />
        <Eyes x={25} y={38.5} />
        <path className={mid} d="M29 43h6l-3 3Z" />
        <rect className={pale} x="29.5" y="48" width="5" height="5" rx="1.2" />
      </>
    ),
  },
  owl: {
    hue: 320,
    drawing: (
      <>
        <path className={deep} d="m12 10 12 6h16l12-6v25a20 20 0 0 1-40 0Z" />
        <Eyes x={23} y={30} r={8.5} />
        <Eyes x={24} y={30} r={4} shade={deep} />
        <path className={mid} d="m32 34 4 5.5-4 6.5-4-6.5Z" />
      </>
    ),
  },
  penguin: {
    hue: 225,
    drawing: (
      <>
        <path className={deep} d="M32 9c16 0 22 13 22 27 0 14-9 21-22 21S10 50 10 36C10 22 16 9 32 9Z" />
        <path className={pale} d="M32 27c-5-9-17-6-16 6 .5 14 7 19 16 19s15.5-5 16-19c1-12-11-15-16-6Z" />
        <Eyes y={32} r={2.8} shade={deep} />
        <path className={mid} d="M25 36.5q7-3.5 14 0L32 45Z" />
      </>
    ),
  },
  frog: {
    hue: 145,
    drawing: (
      <>
        <Both>
          <circle className={deep} cx="19.5" cy="20.5" r="9" />
        </Both>
        <ellipse className={deep} cx="32" cy="38" rx="23" ry="16.5" />
        <Eyes x={19.5} y={20.5} r={5.2} />
        <Eyes x={20.5} y={20.5} r={2.5} shade={deep} />
        <path className={paleLine} strokeWidth="2.8" d="M20 40q12 9 24 0" />
      </>
    ),
  },
  koala: {
    hue: 200,
    drawing: (
      <>
        <Both>
          <circle className={deep} cx="14" cy="24" r="10.5" />
          <circle className={mid} cx="14" cy="24" r="6" />
        </Both>
        <ellipse className={deep} cx="32" cy="35" rx="18" ry="19" />
        <ellipse className={pale} cx="32" cy="38" rx="4.6" ry="7" />
        <Eyes x={23} y={31} />
      </>
    ),
  },
};
