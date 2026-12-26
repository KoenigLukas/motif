import { forwardRef, type ReactNode } from 'react';
import { Heading } from 'react-aria-components';
import { BackLink, type BackLinkProps } from './BackLink';
import { joinClasses } from './classNames';
import styles from './PageHeader.module.css';

export interface PageHeaderProps {
  title: string;
  /** 2 where the page's own heading is beside it, as in a list next to the item it opened. */
  level?: 1 | 2;
  /** The page above this one: a link above the heading, at every width. */
  back?: BackLinkProps;
  /** The room's or group's symbol before the name (ADR 0118); decorative. */
  symbol?: ReactNode;
  /** Optional small caps line above the title (CD-V). */
  kicker?: string;
  subtitle?: string;
  action?: ReactNode;
  tabIndex?: number;
  id?: string;
  className?: string;
}

export const PageHeader = forwardRef<HTMLHeadingElement, PageHeaderProps>(function PageHeader(
  { title, level = 1, back, symbol, kicker, subtitle, action, tabIndex = -1, id, className },
  ref,
) {
  return (
    <div className={joinClasses(styles.header, className)}>
      {back ? (
        <div className={styles.back}>
          <BackLink {...back} />
        </div>
      ) : null}
      <div className={styles.titleGroup}>
        {kicker ? <p className={styles.kicker}>{kicker}</p> : null}
        <Heading ref={ref} level={level} tabIndex={tabIndex} id={id} className={styles.title}>
          {symbol ? <span className={styles.symbol}>{symbol}</span> : null}
          {title}
        </Heading>
        {subtitle ? <p className={styles.subtitle}>{subtitle}</p> : null}
      </div>
      {action ? <div className={styles.action}>{action}</div> : null}
    </div>
  );
});
