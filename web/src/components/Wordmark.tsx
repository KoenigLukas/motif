import { useId } from 'react';
import { useIntl } from 'react-intl';
import { joinClasses } from './classNames';
import styles from './Wordmark.module.css';

export interface WordmarkProps {
  /** The dot of the i in gold: only where the wordmark stands alone, before the sign-in (ADR 0144). */
  readonly gold?: boolean;
  /** Hidden from assistive technology, where the words beside it already say the name. */
  readonly decorative?: boolean;
  /** Sets the height; the width follows. */
  readonly className?: string;
}

/** "motif" in Instrument Sans 640 outlines, in the text colour. */
export function Wordmark({ gold = false, decorative = false, className }: WordmarkProps) {
  const intl = useIntl();
  const gradient = useId();
  return (
    <svg
      viewBox="60 -745 2436 760"
      className={joinClasses(styles.wordmark, className)}
      focusable="false"
      data-wordmark=""
      {...(decorative
        ? { 'aria-hidden': true }
        : { role: 'img', 'aria-label': intl.formatMessage({ id: 'shell.topBar.brand' }) })}
    >
      {gold ? (
        <linearGradient id={gradient} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#ffd363" />
          <stop offset="1" stopColor="#f0a11c" />
        </linearGradient>
      ) : null}
      <path d="M64 0V-510H197V-390H200V0ZM407 0V-327Q407 -370 386 -390Q364 -410 325 -410Q290 -410 261 -394Q233 -378 216 -349Q200 -320 200 -281L187 -397Q212 -453 261 -487Q309 -520 375 -520Q454 -520 498 -475Q543 -431 543 -361V0ZM750 0V-327Q750 -370 729 -390Q707 -410 668 -410Q633 -410 604 -394Q576 -378 559 -349Q543 -320 543 -281L521 -397Q546 -453 596 -487Q647 -520 715 -520Q796 -520 841 -474Q886 -428 886 -353V0ZM1222 10Q1140 10 1078 -24Q1015 -58 981 -118Q946 -179 946 -257Q946 -336 981 -395Q1016 -454 1078 -487Q1140 -520 1222 -520Q1305 -520 1367 -487Q1429 -454 1464 -395Q1498 -336 1498 -257Q1498 -179 1463 -118Q1429 -58 1366 -24Q1304 10 1222 10ZM1222 -98Q1260 -98 1291 -117Q1321 -137 1339 -173Q1357 -209 1357 -258Q1357 -331 1318 -371Q1280 -412 1222 -412Q1164 -412 1126 -371Q1087 -330 1087 -258Q1087 -209 1105 -173Q1123 -137 1153 -117Q1184 -98 1222 -98ZM1798 11Q1703 11 1657 -35Q1612 -81 1612 -173V-625L1748 -676V-169Q1748 -133 1767 -116Q1787 -98 1829 -98Q1845 -98 1858 -101Q1871 -104 1884 -108V-3Q1871 3 1849 7Q1826 11 1798 11ZM1515 -405V-510H1884V-405ZM1954 0V-510H2090V0ZM2236 0V-552Q2236 -639 2284 -685Q2332 -730 2427 -730Q2448 -730 2462 -728Q2477 -726 2491 -721V-617Q2484 -620 2473 -621Q2463 -623 2449 -623Q2409 -623 2390 -604Q2372 -585 2372 -549V0ZM2147 -405V-510H2480V-405Z" />
      <circle className={styles.dot} cx="2022" cy="-654" r="84.3" fill={gold ? `url(#${gradient})` : undefined} />
    </svg>
  );
}
