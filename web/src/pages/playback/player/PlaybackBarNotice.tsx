import { useIntl } from 'react-intl';
import { IconButton } from '../../../components';
import { AlertInfoIcon, CloseIcon } from '../../../icons';
import styles from './PlaybackBarNotice.module.css';

export interface PlaybackBarNoticeProps {
  /** The place of the playback the note is about. */
  readonly name: string;
  readonly text: string;
  readonly onDismiss: () => void;
}

/** One line of quiet glass in the player bar: what is so with a playback, with its place. What failed is a `Message`. */
export function PlaybackBarNotice({ name, text, onDismiss }: PlaybackBarNoticeProps) {
  const intl = useIntl();
  return (
    <div role="status" className={styles.notice}>
      <span className={styles.icon} aria-hidden="true">
        <AlertInfoIcon />
      </span>
      <p className={styles.text}>
        <b>{name}</b> {text}
      </p>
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
