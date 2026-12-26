import { Button } from 'react-aria-components';
import { useId, type ReactNode, type Ref } from 'react';
import { useIntl } from 'react-intl';
import type { RepeatMode } from '../../../api';
import { IconButton, nextRepeatMode } from '../../../components';
import { joinClasses } from '../../../components/classNames';
import { Repeat1Icon, RepeatIcon, ShuffleIcon } from '../../../icons';
import styles from './PlayerKeys.module.css';

/** A key at the end of the phone's transport row that opens a sheet. */
export function SheetKey({
  icon,
  label,
  isOpen,
  onOpen,
}: {
  readonly icon: ReactNode;
  readonly label: string;
  readonly isOpen: boolean;
  readonly onOpen: () => void;
}) {
  return (
    <Button className={styles.key} aria-haspopup="dialog" aria-expanded={isOpen} onPress={onOpen}>
      <span className={styles.icon} aria-hidden="true">
        {icon}
      </span>
      {label}
    </Button>
  );
}

/** The drawn queue: three lines, the last one short. */
export function QueueLines() {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
      <path d="M4 6h16M4 12h12M4 18h7" />
    </svg>
  );
}

/** Shuffle of a queue (QU-7a): in the key row, at the head of the phone's queue and in the player bar. */
export function ShuffleKey({
  isOn,
  hasTooFew,
  targetName,
  isInert,
  onPress,
  className,
  ref,
}: {
  readonly isOn: boolean;
  /** Off, with fewer than two files: inert, with the reason. */
  readonly hasTooFew: boolean;
  readonly targetName: string;
  /** Focusable and named, but a press does nothing (another request runs). */
  readonly isInert: boolean;
  readonly onPress: () => void;
  readonly className?: string;
  readonly ref?: Ref<HTMLButtonElement>;
}) {
  const intl = useIntl();
  const noteId = useId();
  const blocked = isInert || hasTooFew;
  const tooFewText = intl.formatMessage({ id: 'playback.queue.shuffleTooFew' });
  return (
    <>
      <IconButton
        ref={ref}
        variant="quiet"
        className={joinClasses(styles.toggle, className)}
        aria-label={intl.formatMessage({ id: isOn ? 'playback.queue.shuffleNameOn' : 'playback.queue.shuffleNameOff' }, { target: targetName })}
        aria-pressed={isOn}
        tooltip={hasTooFew ? tooFewText : intl.formatMessage({ id: isOn ? 'playback.queue.shuffleOn' : 'playback.queue.shuffleOff' })}
        aria-disabled={blocked || undefined}
        aria-describedby={hasTooFew ? noteId : undefined}
        onPress={() => {
          if (!blocked) onPress();
        }}
      >
        <ShuffleIcon />
      </IconButton>
      {hasTooFew ? (
        <span id={noteId} className={styles.hidden}>
          {tooFewText}
        </span>
      ) : null}
    </>
  );
}

/** Repeat at the head of the phone's queue and in the player bar; on Playing on a computer it is the last key of TransportControls. */
export function RepeatKey({
  mode,
  targetName,
  isInert,
  onRepeat,
  className,
}: {
  readonly mode: RepeatMode;
  readonly targetName: string;
  /** Focusable and named, but a press does nothing (another request runs). */
  readonly isInert: boolean;
  readonly onRepeat: (mode: RepeatMode) => void;
  readonly className?: string;
}) {
  const intl = useIntl();
  return (
    <IconButton
      variant="quiet"
      className={joinClasses(styles.toggle, className)}
      aria-label={intl.formatMessage({ id: `components.transport.repeatName.${mode}` }, { target: targetName })}
      aria-pressed={mode !== 'off'}
      data-repeat={mode}
      tooltip={intl.formatMessage({ id: `components.transport.repeat.${mode}` })}
      aria-disabled={isInert || undefined}
      onPress={() => {
        if (!isInert) onRepeat(nextRepeatMode(mode));
      }}
    >
      {mode === 'one' ? <Repeat1Icon /> : <RepeatIcon />}
    </IconButton>
  );
}
