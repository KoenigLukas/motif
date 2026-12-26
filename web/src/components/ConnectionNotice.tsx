import type { FocusEvent } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { catalogueMessage, errorCodeDetails } from '../errors';
import { Button } from './Button';
import { DetailsDisclosure } from './DetailsDisclosure';
import { joinClasses } from './classNames';
import { Orb } from './Orb';
import styles from './ConnectionNotice.module.css';
import vhStyles from './visuallyHidden.module.css';

export type ConnectionNoticeState =
  | 'hidden'
  | 'interrupted'
  | 'tooManyTabs'
  | 'interfaceDefect'
  | 'recovered';

/** Why live updates are interrupted (live-updates flow E4, E6, E8 to E10). */
export type ConnectionNoticeKind = 'network' | 'watchdog' | 'offline' | 'rateLimited' | 'serverError';

export interface ConnectionNoticeProps {
  state: ConnectionNoticeState;
  /** Only for state "interrupted"; selects the collapsed Details line. Default "network". */
  kind?: ConnectionNoticeKind;
  /** Retry is running: `aria-busy`, label kept, still enabled while offline (E10). */
  retrying?: boolean;
  /** Only for state "recovered": whether keyboard focus is inside the notice right now. */
  focusInside?: boolean;
  /** Retry pressed (states interrupted and tooManyTabs). */
  onRetry?: () => void;
  /** Dismiss pressed in the recovered state. The caller moves focus to the page h1. */
  onDismiss?: () => void;
  /** Focus left the recovered notice. The caller removes it (sets "hidden"); focus stays. */
  onFocusLeave?: () => void;
  className?: string;
}

function detailsFor(intl: IntlShape, kind: ConnectionNoticeKind): string {
  switch (kind) {
    case 'watchdog':
      return intl.formatMessage({ id: 'errors.liveUpdatesPaused.watchdogDetails' });
    case 'offline':
      return intl.formatMessage({ id: 'errors.liveUpdatesPaused.offlineDetails' });
    case 'network':
      return intl.formatMessage({ id: 'errors.liveUpdatesPaused.networkDetails' });
    case 'rateLimited':
      return errorCodeDetails(intl, 'rate_limited');
    case 'serverError':
      return errorCodeDetails(intl, 'internal_error');
  }
}

function interruptedMessageFor(intl: IntlShape, kind: ConnectionNoticeKind): string {
  switch (kind) {
    case 'rateLimited':
      return intl.formatMessage({ id: 'errors.liveUpdatesPaused.rateLimitedMessage' });
    case 'serverError':
      return intl.formatMessage({ id: 'errors.liveUpdatesPaused.serverErrorMessage' });
    default:
      return intl.formatMessage({ id: 'errors.liveUpdatesPaused.message' });
  }
}

/**
 * The Connection status notice (CD2, live-updates flow section 7). Presentational: the shell
 * decides when each state shows. The polite live region is always rendered and empty while
 * hidden (A14); it never uses an assertive role (N2). It sits in normal flow, not sticky (A22).
 */
export function ConnectionNotice({
  state,
  kind = 'network',
  retrying = false,
  focusInside = false,
  onRetry,
  onDismiss,
  onFocusLeave,
  className,
}: ConnectionNoticeProps) {
  const intl = useIntl();
  const recoveredText = intl.formatMessage({ id: 'errors.liveUpdatesPaused.recoveredMessage' });
  const handleBlur = (event: FocusEvent<HTMLDivElement>) => {
    if (state !== 'recovered' || !focusInside) return;
    if (event.currentTarget.contains(event.relatedTarget as Node | null)) return;
    onFocusLeave?.();
  };

  let content = null;
  if (state === 'recovered' && !focusInside) {
    // Removed at once; the polite region announces the text once.
    content = <span className={vhStyles.visuallyHidden}>{recoveredText}</span>;
  } else if (state !== 'hidden') {
    const recovered = state === 'recovered';
    const message =
      state === 'tooManyTabs'
        ? intl.formatMessage({ id: 'errors.liveUpdatesPaused.tooManyTabsMessage' })
        : state === 'interfaceDefect'
          ? catalogueMessage(intl, 'origin_rejected')
          : recovered
            ? recoveredText
            : interruptedMessageFor(intl, kind);
    const details =
      state === 'interrupted'
        ? detailsFor(intl, kind)
        : state === 'tooManyTabs'
          ? errorCodeDetails(intl, 'too_many_streams')
          : null;
    const showButton = state !== 'interfaceDefect';

    content = (
      <div className={styles.notice}>
        {/* The ball beats while the page tries again by itself. */}
        <Orb size="sm" state={recovered ? 'lit' : state === 'interrupted' ? 'beat' : 'gone'} />
        <div className={styles.body}>
          <p className={styles.text}>{message}</p>
          {details ? <DetailsDisclosure details={details} className={styles.details} /> : null}
        </div>
        {showButton ? (
          <Button
            variant="secondary"
            isPending={!recovered && retrying}
            onPress={recovered ? onDismiss : onRetry}
            className={styles.button}
          >
            {intl.formatMessage({
              id: recovered ? 'common.action.dismiss' : 'common.action.retry',
            })}
          </Button>
        ) : null}
      </div>
    );
  }

  return (
    <div
      role="status"
      aria-live="polite"
      data-connection-notice=""
      className={joinClasses(styles.region, className)}
      onBlur={handleBlur}
    >
      {content}
    </div>
  );
}
