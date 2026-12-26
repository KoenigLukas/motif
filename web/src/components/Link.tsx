import { forwardRef, type ReactNode } from 'react';
import { Link as RacLink, type LinkProps as RacLinkProps } from 'react-aria-components';
import { joinClasses } from './classNames';
import styles from './Link.module.css';

export type LinkVariant = 'inline' | 'button' | 'primaryButton' | 'onPane' | 'nav';

export interface LinkProps extends Omit<RacLinkProps, 'className' | 'children'> {
  variant?: LinkVariant;
  fullWidth?: boolean;
  className?: string;
  children: ReactNode;
}

export const Link = forwardRef<HTMLAnchorElement, LinkProps>(function Link(
  { variant = 'inline', fullWidth = false, className, children, ...rest },
  ref,
) {
  return (
    <RacLink
      ref={ref}
      data-variant={variant}
      className={joinClasses(
        styles.link,
        styles[variant],
        fullWidth && styles.fullWidth,
        className,
      )}
      {...rest}
    >
      {children}
    </RacLink>
  );
});
