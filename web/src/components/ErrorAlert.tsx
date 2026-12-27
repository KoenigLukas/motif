import { forwardRef } from 'react';
import { useIntl } from 'react-intl';
import { apiErrorTexts, type NormalizedApiError } from '../errors';
import { Button } from './Button';
import { joinClasses } from './classNames';
import styles from './ErrorAlert.module.css';
import { Message, useMessagePlace } from './Message';

export interface ErrorAlertProps {
  readonly error: NormalizedApiError;
  /** Retry for a section that failed to load (accessibility.md 5.3). */
  readonly onRetry?: () => void;
  readonly onDismiss?: () => void;
  /** Replaces the catalogue title for one operation (M4), for example "That session has already ended." */
  readonly title?: string;
  /** Replaces the catalogue recovery text; wins over the rule of `recovery`. */
  readonly body?: string;
  /**
   * When the catalogue recovery text is dropped. "unlessTitle": when `title` replaces the
   * message. "unlessTitleOrNetwork": also for a network failure, whose recovery is the Retry button.
   */
  readonly recovery?: 'unlessTitle' | 'unlessTitleOrNetwork';
  /** Danger by default; "info" for a refusal that is no fault (a session that has ended). */
  readonly variant?: 'danger' | 'info';
  /** Wraps an alert in place in a focusable box, so a failed submit can move focus to it (A15). */
  readonly focusable?: boolean;
  /**
   * The error stands where the content would be, because it failed to load. The reason is then told in the row of
   * messages, and the place says that the content is missing, with Retry, also once the message is closed.
   */
  readonly fills?: boolean;
  /** Says what is missing in that place: "The rooms could not be loaded." */
  readonly missing?: string;
  readonly className?: string;
}

/**
 * Message (`Message.tsx`: a notification in the shell, an alert in a dialog) for a server or network refusal, with the plain-English text and recovery from the error
 * catalogue and the code behind Details (M2). The one place that turns a NormalizedApiError into
 * an alert; the pages add only what differs (title, Retry, dismiss).
 */
export const ErrorAlert = forwardRef<HTMLDivElement, ErrorAlertProps>(function ErrorAlert(
  {
    error, onRetry, onDismiss, title, body, recovery = 'unlessTitle', variant = 'danger', focusable = false,
    fills = false, missing, className,
  },
  ref,
) {
  const intl = useIntl();
  const texts = apiErrorTexts(intl, error);
  const isRow = useMessagePlace() === 'row';
  const retry = onRetry ? { label: intl.formatMessage({ id: 'common.action.retry' }), onPress: onRetry } : undefined;
  // One lost connection is one message, whatever could not be read or sent (D-277).
  const isLostConnection = isRow && error.kind === 'network';
  // The place says what is missing and has the Retry; the message has the reason.
  const isApart = isRow && fills;
  const shownTitle = title ?? (isApart ? undefined : missing);
  const reason = shownTitle !== undefined && title === undefined && !isLostConnection ? texts.message : undefined;
  const dropsRecovery =
    shownTitle !== undefined ||
    isLostConnection ||
    (recovery === 'unlessTitleOrNetwork' && error.kind === 'network');
  const message = (
    <Message
      ref={ref}
      focusable={focusable}
      variant={variant}
      title={isLostConnection ? texts.message : (shownTitle ?? texts.message)}
      body={body ?? reason ?? (dropsRecovery ? undefined : (texts.recovery ?? undefined))}
      details={isLostConnection ? undefined : (texts.detailsText ?? undefined)}
      action={isApart ? undefined : retry}
      onDismiss={onDismiss}
      className={className}
    />
  );
  return isApart ? (
    <div className={joinClasses(styles.missing, className)}>
      <p className={styles.text}>{missing ?? intl.formatMessage({ id: 'components.errorAlert.missing' })}</p>
      {retry ? (
        <Button variant="secondary" onPress={retry.onPress}>
          {retry.label}
        </Button>
      ) : null}
      {message}
    </div>
  ) : (
    message
  );
});
