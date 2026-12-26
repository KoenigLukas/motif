import type { ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { joinClasses } from './classNames';
import styles from './SkipLink.module.css';

export interface SkipLinkProps {
  href?: string;
  children?: ReactNode;
  className?: string;
}

export function SkipLink({
  href = '#main',
  children,
  className,
}: SkipLinkProps) {
  const intl = useIntl();
  return (
    <a href={href} className={joinClasses(styles.skipLink, className)}>
      {children ?? intl.formatMessage({ id: 'components.skipLink.label' })}
    </a>
  );
}
