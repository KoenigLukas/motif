import { useIntl } from 'react-intl';
import {
  AlertErrorIcon,
  AlertInfoIcon,
  AlertSuccessIcon,
  AlertWarningIcon,
  CloseIcon,
} from '../icons';
import { Button } from './Button';
import { DetailsDisclosure } from './DetailsDisclosure';
import { joinClasses } from './classNames';
import { IconButton } from './IconButton';
import styles from './Alert.module.css';

export type AlertVariant = 'danger' | 'warning' | 'info' | 'success';

export interface AlertAction {
  label: string;
  onPress: () => void;
  /** The action runs: the button shows it and takes no second press. */
  isPending?: boolean;
}

export interface AlertProps {
  variant: AlertVariant;
  title: string;
  body?: string;
  details?: string;
  action?: AlertAction;
  onDismiss?: () => void;
  className?: string;
}

function renderVariantIcon(variant: AlertVariant) {
  switch (variant) {
    case 'danger':
      return <AlertErrorIcon />;
    case 'warning':
      return <AlertWarningIcon />;
    case 'info':
      return <AlertInfoIcon />;
    case 'success':
      return <AlertSuccessIcon />;
  }
}

export function Alert({ variant, title, body, details, action, onDismiss, className }: AlertProps) {
  const intl = useIntl();
  const role = variant === 'danger' ? 'alert' : 'status';

  return (
    <div role={role} className={joinClasses(styles.alert, styles[variant], className)}>
      <span className={styles.icon} aria-hidden="true">
        {renderVariantIcon(variant)}
      </span>
      <div className={styles.body}>
        <p className={styles.title}>{title}</p>
        {body ? <p className={styles.bodyText}>{body}</p> : null}
        {details ? <DetailsDisclosure details={details} /> : null}
        {action ? (
          <Button variant="secondary" isPending={action.isPending} onPress={action.onPress}>
            {action.label}
          </Button>
        ) : null}
      </div>
      {onDismiss ? (
        <IconButton
          variant="quiet"
          aria-label={intl.formatMessage({ id: 'components.alert.dismiss' })}
          onPress={onDismiss}
          className={styles.dismiss}
        >
          <CloseIcon size="sm" />
        </IconButton>
      ) : null}
    </div>
  );
}
