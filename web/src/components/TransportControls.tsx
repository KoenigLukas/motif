import type { ReactNode } from 'react';
import { useIntl } from 'react-intl';
import type { MessageId } from '../i18n';
import { IconButton } from './IconButton';
import {
  PauseIcon,
  PlayIcon,
  Repeat1Icon,
  RepeatIcon,
  SkipBackIcon,
  SkipForwardIcon,
} from '../icons';
import { joinClasses } from './classNames';
import styles from './TransportControls.module.css';
import type { RepeatMode } from '../api';

/**
 * The request the pressed key spins for, or null. While one runs, all buttons are inert. Pause, Resume and
 * Repeat are none: their host shows the wanted state at once (ADR 0145).
 */
export type TransportPending = 'next' | 'previous' | null;

const REPEAT_TIP: Record<RepeatMode, MessageId> = {
  off: 'components.transport.repeat.off',
  all: 'components.transport.repeat.all',
  one: 'components.transport.repeat.one',
};
const REPEAT_NAME: Record<RepeatMode, MessageId> = {
  off: 'components.transport.repeatName.off',
  all: 'components.transport.repeatName.all',
  one: 'components.transport.repeatName.one',
};

/** Off goes to all, all to one, one to off. */
export function nextRepeatMode(mode: RepeatMode): RepeatMode {
  return mode === 'off' ? 'all' : mode === 'all' ? 'one' : 'off';
}

export interface TransportControlsProps {
  /** `playing` is sourceStatus connected (shows Pause); `paused` shows Resume. */
  mode: 'playing' | 'paused';
  /** The target's name for the accessible names ("Pause playback on Patio"). */
  targetName: string;
  /** True when currentPosition is the last position: with repeat off, Next reads "Finish playback". */
  isLastItem?: boolean;
  pending?: TransportPending;
  /** While set (session still starting), the buttons are aria-disabled with this text beside them. */
  disabledReason?: string;
  /** After 10 s of waiting: "This is taking longer than expected." */
  isSlow?: boolean;
  /**
   * Another request of the session is in flight whose result is not known yet (a seek, a pressed song): the
   * buttons are aria-disabled without a visible reason.
   */
  isInert?: boolean;
  /** Repeat setting shown; the button asks for the next mode. Default off. */
  repeatMode?: RepeatMode;
  /** The shuffle control of the host (left of Previous); a spacer keeps the row centered without it. */
  shuffleSlot?: ReactNode;
  onPause: () => void;
  onResume: () => void;
  onNext: () => void;
  /** Without it, the Previous button is not drawn. */
  onPrevious?: () => void;
  /** Without it, the Repeat button is not drawn. Receives the mode to ask for. */
  onRepeat?: (mode: RepeatMode) => void;
  className?: string;
}

/**
 * The transport row of a file session: Shuffle slot, Previous, the lit Pause/Resume disc, Next,
 * Repeat. Icon buttons with tooltips; the accessible names carry the target. Callbacks only.
 */
export function TransportControls({
  mode,
  targetName,
  isLastItem = false,
  pending = null,
  disabledReason,
  isSlow = false,
  isInert = false,
  repeatMode = 'off',
  shuffleSlot,
  onPause,
  onResume,
  onNext,
  onPrevious,
  onRepeat,
  className,
}: TransportControlsProps) {
  const intl = useIntl();
  const inert = Boolean(disabledReason) || pending !== null || isInert;
  const target = { target: targetName };
  const finishes = isLastItem && repeatMode === 'off';
  const t = (id: MessageId, values?: Record<string, string>) => intl.formatMessage({ id }, values);

  const toggleTip = t(mode === 'playing' ? 'common.action.pause' : 'components.transport.resume');
  const toggleName = t(mode === 'playing' ? 'components.transport.pauseName' : 'components.transport.resumeName', target);

  const nextTip =
    pending === 'next'
      ? finishes
        ? t('components.transport.finishing')
        : t('components.transport.goingNext')
      : finishes
        ? t('components.transport.finish')
        : t('common.action.next');
  const nextName =
    pending === 'next'
      ? finishes
        ? t('components.transport.finishingName', target)
        : t('components.transport.goingNextName', target)
      : finishes
        ? t('components.transport.finishName', target)
        : t('components.transport.nextName', target);

  const previousName =
    pending === 'previous'
      ? t('components.transport.goingPreviousName', target)
      : t('components.transport.previousName', target);
  const previousTip =
    pending === 'previous' ? t('components.transport.goingPrevious') : t('components.transport.previous');

  const repeatTip = t(REPEAT_TIP[repeatMode]);
  const repeatName = t(REPEAT_NAME[repeatMode], target);

  // Soft-disabled: aria-disabled keeps the button focusable and readable; presses do nothing.
  const guard = (action: () => void) => () => {
    if (!inert) action();
  };
  const common = { 'aria-disabled': inert || undefined, variant: 'quiet' as const };

  return (
    <div className={joinClasses(styles.transport, className)} data-pending={pending ?? undefined}>
      <div className={styles.row} role="group" aria-label={t('components.transport.group', target)}>
        {shuffleSlot ? (
          <span className={styles.slot}>{shuffleSlot}</span>
        ) : onRepeat ? (
          <span className={styles.slot} aria-hidden="true" />
        ) : null}
        {onPrevious ? (
          <IconButton
            {...common}
            className={styles.control}
            aria-label={previousName}
            tooltip={previousTip}
            isPending={pending === 'previous'}
            onPress={guard(onPrevious)}
          >
            <SkipBackIcon />
          </IconButton>
        ) : null}
        {/* The lit disc (CD-V): the origin's vivid role with its on-vivid icon; no visible label. */}
        <IconButton
          {...common}
          className={styles.disc}
          aria-label={toggleName}
          tooltip={toggleTip}
          onPress={guard(mode === 'playing' ? onPause : onResume)}
        >
          {mode === 'playing' ? <PauseIcon /> : <PlayIcon />}
        </IconButton>
        <IconButton
          {...common}
          className={styles.control}
          aria-label={nextName}
          tooltip={nextTip}
          isPending={pending === 'next'}
          onPress={guard(onNext)}
        >
          <SkipForwardIcon />
        </IconButton>
        {onRepeat ? (
          <IconButton
            {...common}
            className={styles.control}
            aria-label={repeatName}
            aria-pressed={repeatMode !== 'off'}
            data-repeat={repeatMode}
            tooltip={repeatTip}
            onPress={guard(() => onRepeat(nextRepeatMode(repeatMode)))}
          >
            {repeatMode === 'one' ? <Repeat1Icon /> : <RepeatIcon />}
          </IconButton>
        ) : null}
      </div>
      {disabledReason ? <p className={styles.note}>{disabledReason}</p> : null}
      {isSlow ? (
        <p className={styles.note} role="status">
          {t('components.skeleton.slow')}
        </p>
      ) : null}
    </div>
  );
}
