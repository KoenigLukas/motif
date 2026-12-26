import { useIntl } from 'react-intl';
import { IconButton } from '../../components';
import { joinClasses } from '../../components/classNames';
import { StopIcon } from '../../icons';
import styles from './StopKey.module.css';

export interface StopKeyProps {
  /** Waits for its answer, may be pressed again after a long wait, or plain Stop. */
  readonly kind: 'stop' | 'stopping' | 'again';
  /** The place whose playback ends, for the accessible name. */
  readonly originName?: string | null;
  /** Writes "Stop" beside the symbol where the window is wide (from 1181 px). */
  readonly hasWord?: boolean;
  readonly onPress: () => void;
  readonly className?: string;
}

/** The one look of Stop in the bar, on the cards and in the player: a filled square on a raised key, calmer than Play. */
export function StopKey({ kind, originName, hasWord = false, onPress, className }: StopKeyProps) {
  const intl = useIntl();
  const label = intl.formatMessage({ id: `shell.stop.label.${kind}` });
  return (
    <IconButton
      variant="secondary"
      className={joinClasses(styles.key, hasWord && styles.withWord, className)}
      aria-label={intl.formatMessage(
        { id: `shell.stop.name.${kind}` },
        { hasOrigin: String(Boolean(originName)), origin: originName ?? '' },
      )}
      tooltip={label}
      isPending={kind === 'stopping'}
      onPress={onPress}
    >
      <StopIcon />
      {hasWord ? <span className={styles.word}>{label}</span> : null}
    </IconButton>
  );
}
