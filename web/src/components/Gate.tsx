import { forwardRef, type ReactNode } from 'react';
import { Heading } from 'react-aria-components';
import { useIntl } from 'react-intl';
import styles from './Gate.module.css';
import { LogoMark, type LogoState } from './LogoMark';
import { Wordmark } from './Wordmark';

export interface GateProps {
  readonly title: string;
  /** What the ball of the logo does: it rolls in once (`arrive`, the default), keeps rolling while something comes by itself, or is gray. */
  readonly logo?: LogoState;
  readonly children?: ReactNode;
  /** One quiet line under the pane. */
  readonly after?: ReactNode;
  readonly headingId?: string;
}

/**
 * The door of the house: one card in the middle of the page, for every screen without the
 * navigation (sign-in, recovery, server not ready). It is the page's `<main>`; put a `SkipLink` before it.
 * The ref goes to the `h1`, which can take the focus.
 */
export const Gate = forwardRef<HTMLHeadingElement, GateProps>(function Gate({ title, logo = 'arrive', children, after, headingId }, ref) {
  const brand = useIntl().formatMessage({ id: 'shell.topBar.brand' });
  return (
    <main id="main" tabIndex={-1} className={styles.wall}>
      <div className={styles.gate}>
        <LogoMark state={logo} className={styles.logo} />
        {/* A title that says the name ("Welcome to motif") speaks for the wordmark. */}
        <Wordmark decorative={title.includes(brand)} className={styles.wordmark} />
        <Heading ref={ref} level={1} tabIndex={-1} id={headingId} className={styles.title}>
          {title}
        </Heading>
        {children}
      </div>
      {after ? <div className={styles.after}>{after}</div> : null}
    </main>
  );
});
