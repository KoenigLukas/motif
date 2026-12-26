import { useIntl } from 'react-intl';
import { Button, IconButton, type AlertAction } from '../../../components';
import { AlertErrorIcon, AlertInfoIcon, AlertWarningIcon, CloseIcon } from '../../../icons';
import styles from './PlaybackBarNotice.module.css';

const ICONS = { danger: AlertErrorIcon, warning: AlertWarningIcon, info: AlertInfoIcon } as const;

export interface PlaybackBarNoticeProps {
  /** The place of the playback the notice is about. */
  readonly name: string;
  readonly variant: keyof typeof ICONS;
  readonly text: string;
  readonly action?: AlertAction | undefined;
  readonly onDismiss: () => void;
}

/** One line of quiet glass in the player bar: what became of a request to a playback, with its place. */
export function PlaybackBarNotice({ name, variant, text, action, onDismiss }: PlaybackBarNoticeProps) {
  const intl = useIntl();
  const Icon = ICONS[variant];
  return (
    <div role={variant === 'danger' ? 'alert' : 'status'} className={styles.notice} data-variant={variant}>
      <span className={styles.icon} aria-hidden="true">
        <Icon />
      </span>
      <p className={styles.text}>
        <b>{name}</b> {text}
      </p>
      {action ? (
        <Button variant="quiet" className={styles.action} onPress={action.onPress}>
          {action.label}
        </Button>
      ) : null}
      <IconButton
        variant="quiet"
        className={styles.dismiss}
        aria-label={intl.formatMessage({ id: 'components.alert.dismiss' })}
        onPress={onDismiss}
      >
        <CloseIcon size="sm" />
      </IconButton>
    </div>
  );
}
