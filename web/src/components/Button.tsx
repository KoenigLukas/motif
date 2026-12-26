import { forwardRef, type ReactNode } from 'react';
import {
  Button as RacButton,
  ProgressBar,
  type ButtonProps as RacButtonProps,
} from 'react-aria-components';
import { useIntl } from 'react-intl';
import { LoaderIcon } from '../icons';
import { joinClasses } from './classNames';
import styles from './Button.module.css';
import { usePendingButton } from './usePendingButton';

export type ButtonVariant = 'primary' | 'secondary' | 'quiet' | 'destructive' | 'destructiveQuiet' | 'onPane' | 'onPaneMain';

export interface ButtonProps extends Omit<RacButtonProps, 'className' | 'children'> {
  variant?: ButtonVariant;
  fullWidth?: boolean;
  className?: string;
  children: ReactNode;
}

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  {
    variant = 'secondary',
    fullWidth = false,
    isPending = false,
    className,
    children,
    ...restProps
  },
  ref,
) {
  const intl = useIntl();
  const pending = usePendingButton({ isPending, ref, props: restProps });
  const rest = pending.withInteractions(restProps);
  const hasExplicitAriaName = Boolean(rest['aria-label'] || rest['aria-labelledby']);

  return (
    <RacButton
      ref={pending.ref}
      className={joinClasses(
        styles.button,
        styles[variant],
        fullWidth && styles.fullWidth,
        className,
      )}
      {...rest}
      {...pending.pendingProps}
      onFocusChange={pending.onFocusChange}
    >
      {isPending &&
        (hasExplicitAriaName ? (
          <ProgressBar aria-label={intl.formatMessage({ id: 'components.loading' })}isIndeterminate className={styles.spinner}>
            <LoaderIcon size="sm" className={styles.spinnerIcon} />
          </ProgressBar>
        ) : (
          <span className={styles.spinner} aria-hidden="true">
            <LoaderIcon size="sm" className={styles.spinnerIcon} />
          </span>
        ))}
      <span className={styles.label}>{children}</span>
    </RacButton>
  );
});
