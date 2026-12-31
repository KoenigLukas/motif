import { useId } from 'react';
import { useIntl } from 'react-intl';
import { joinClasses } from './classNames';
import styles from './Wordmark.module.css';

export interface WordmarkProps {
  /** Hidden from assistive technology, where the words beside it already say the name. */
  readonly decorative?: boolean;
  /** Sets the height; the width follows. */
  readonly className?: string;
}

/** "motif" in Unbounded 520 outlines, with the ball of the logo as the dot of the i (ADR 0192). */
export function Wordmark({ decorative = false, className }: WordmarkProps) {
  const intl = useIntl();
  const ball = useId();
  return (
    <svg
      viewBox="6 -150 567 152"
      className={joinClasses(styles.wordmark, className)}
      focusable="false"
      data-wordmark=""
      {...(decorative
        ? { 'aria-hidden': true }
        : { role: 'img', 'aria-label': intl.formatMessage({ id: 'shell.topBar.brand' }) })}
    >
      <radialGradient id={ball} cx=".36" cy=".3" r=".8">
        <stop offset="0" className={styles.light} />
        <stop offset=".55" className={styles.middle} />
        <stop offset="1" className={styles.shade} />
      </radialGradient>
      <path d="M6.2 -100H36.2L42.5 -61.8V0H12.5V-66.3ZM78.1 -102.7Q91.6 -102.7 101.1 -97Q110.6 -91.3 115.6 -80.8Q120.6 -70.2 120.6 -55.6V0H90.5V-51.1Q90.5 -64.4 84.7 -71.2Q79 -78.1 67.9 -78.1Q60.1 -78.1 54.4 -74.4Q48.7 -70.7 45.6 -64.1Q42.5 -57.4 42.5 -48.4L32.8 -53.5Q34.6 -69.4 40.9 -80.3Q47.2 -91.2 56.8 -96.9Q66.4 -102.7 78.1 -102.7ZM156 -102.7Q169.5 -102.7 179.1 -97Q188.6 -91.3 193.6 -80.8Q198.6 -70.2 198.6 -55.6V0H168.6V-51.1Q168.6 -64.4 162.8 -71.2Q157 -78.1 146 -78.1Q138.2 -78.1 132.4 -74.4Q126.7 -70.7 123.6 -64.1Q120.6 -57.4 120.6 -48.4L110.8 -53.5Q112.7 -69.4 118.9 -80.3Q125.2 -91.2 134.8 -96.9Q144.4 -102.7 156 -102.7ZM270.6 2.7Q251.8 2.7 237.7 -3.9Q223.7 -10.5 215.8 -22.4Q207.9 -34.3 207.9 -50Q207.9 -65.8 215.8 -77.6Q223.7 -89.5 237.8 -96.1Q251.8 -102.7 270.6 -102.7Q289.3 -102.7 303.4 -96.1Q317.5 -89.5 325.4 -77.6Q333.2 -65.8 333.2 -50Q333.2 -34.3 325.4 -22.4Q317.5 -10.5 303.4 -3.9Q289.3 2.7 270.6 2.7ZM270.6 -20Q280.7 -20 287.8 -23.7Q295 -27.3 298.9 -34Q302.8 -40.7 302.8 -50Q302.8 -59.3 298.9 -66Q295 -72.7 287.8 -76.3Q280.7 -80 270.6 -80Q260.7 -80 253.4 -76.3Q246.1 -72.7 242.2 -66Q238.3 -59.3 238.3 -50Q238.3 -40.7 242.2 -34Q246.1 -27.3 253.4 -23.7Q260.7 -20 270.6 -20ZM332 -77.5V-90.8L352.8 -97.7L365.6 -126.5H382.9V-100H426.9V-77.5H382.9V-41.8Q382.9 -30.2 387.7 -25.6Q392.5 -20.9 404.4 -20.9Q411.9 -20.9 417.7 -22.4Q423.5 -23.8 428.6 -26.4V-3.1Q423.6 -1 415.1 0.8Q406.7 2.7 397.7 2.7Q382 2.7 372.1 -2.3Q362.2 -7.3 357.5 -16.4Q352.8 -25.5 352.8 -37.5V-77.5ZM438.1 -101.2 453.1 -98.2 468.1 -101.2V0H438.1ZM550.3 -115.3Q538 -115.3 532.7 -110.6Q527.3 -105.8 527.3 -95.3V0H497.3V-93.3Q497.3 -107.2 502.7 -117.2Q508.2 -127.2 519.2 -132.6Q530.2 -138 546.7 -138Q554.3 -138 560.3 -136.9Q566.3 -135.7 572.5 -133.8V-111.2Q567.3 -113.4 561.8 -114.3Q556.4 -115.3 550.3 -115.3ZM476.5 -69.8V-92.3H570.3V-69.8Z" />
      <circle className={styles.dot} cx="453.2" cy="-130" r="19" fill={`url(#${ball})`} />
    </svg>
  );
}
