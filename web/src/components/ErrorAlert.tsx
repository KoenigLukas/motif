import { forwardRef } from 'react';
import { useIntl } from 'react-intl';
import { apiErrorTexts, type NormalizedApiError } from '../errors';
import { Alert } from './Alert';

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
  /** Wraps the alert in a focusable box, so a failed submit can move focus to it (A15). */
  readonly focusable?: boolean;
  readonly className?: string;
}

/**
 * Alert for a server or network refusal, with the plain-English text and recovery from the error
 * catalogue and the code behind Details (M2). The one place that turns a NormalizedApiError into
 * an alert; the pages add only what differs (title, Retry, dismiss).
 */
export const ErrorAlert = forwardRef<HTMLDivElement, ErrorAlertProps>(function ErrorAlert(
  { error, onRetry, onDismiss, title, body, recovery = 'unlessTitle', variant = 'danger', focusable = false, className },
  ref,
) {
  const intl = useIntl();
  const texts = apiErrorTexts(intl, error);
  const dropsRecovery = Boolean(title) || (recovery === 'unlessTitleOrNetwork' && error.kind === 'network');
  const alert = (
    <Alert
      variant={variant}
      title={title ?? texts.message}
      body={body ?? (dropsRecovery ? undefined : (texts.recovery ?? undefined))}
      details={texts.detailsText ?? undefined}
      action={onRetry ? { label: intl.formatMessage({ id: 'common.action.retry' }), onPress: onRetry } : undefined}
      onDismiss={onDismiss}
      className={className}
    />
  );
  return focusable ? (
    <div ref={ref} tabIndex={-1}>
      {alert}
    </div>
  ) : (
    alert
  );
});
