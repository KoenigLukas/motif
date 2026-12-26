import { forwardRef, type ReactNode } from 'react';
import {
  Button as RacButton,
  ProgressBar,
  Tooltip,
  TooltipTrigger,
  type ButtonProps as RacButtonProps,
  type TooltipProps,
} from 'react-aria-components';
import { useIntl } from 'react-intl';
import { LoaderIcon } from '../icons';
import buttonStyles from './Button.module.css';
import type { ButtonVariant } from './Button';
import { joinClasses } from './classNames';
import styles from './IconButton.module.css';
import { usePendingButton } from './usePendingButton';

export interface IconButtonProps
  extends Omit<RacButtonProps, 'className' | 'children' | 'aria-label'> {
  'aria-label': string;
  tooltip?: string;
  tooltipPlacement?: TooltipProps['placement'];
  variant?: ButtonVariant;
  className?: string;
  children: ReactNode;
}

export const IconButton = forwardRef<HTMLButtonElement, IconButtonProps>(function IconButton(
  {
    'aria-label': ariaLabel,
    tooltip,
    tooltipPlacement = 'top',
    variant = 'secondary',
    isPending = false,
    className,
    children,
    ...rest
  },
  ref,
) {
  const intl = useIntl();
  const pending = usePendingButton({
    isPending,
    ref,
    props: { ...rest, 'aria-label': ariaLabel },
  });
  const tooltipText = tooltip === undefined ? ariaLabel : tooltip;

  const button = (
    <RacButton
      ref={pending.ref}
      aria-label={ariaLabel}
      className={joinClasses(
        buttonStyles.button,
        buttonStyles[variant],
        styles.iconButton,
        className,
      )}
      {...pending.withInteractions(rest)}
      {...pending.pendingProps}
      onFocusChange={pending.onFocusChange}
    >
      {isPending ? (
        <ProgressBar aria-label={intl.formatMessage({ id: 'components.loading' })}isIndeterminate className={buttonStyles.spinner}>
          <LoaderIcon size="sm" className={buttonStyles.spinnerIcon} />
        </ProgressBar>
      ) : (
        children
      )}
    </RacButton>
  );

  if (!tooltipText) {
    return button;
  }

  return (
    <TooltipTrigger delay={400} closeDelay={0}>
      {button}
      <Tooltip placement={tooltipPlacement} offset={6} className={styles.tooltip}>
        {tooltipText}
      </Tooltip>
    </TooltipTrigger>
  );
});
