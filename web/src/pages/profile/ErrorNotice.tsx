import { forwardRef } from 'react';
import { ErrorAlert } from '../../components';
import type { NormalizedApiError } from '../../errors';

export interface ErrorNoticeProps {
  readonly error: NormalizedApiError;
  /** Retry for a section that failed to load (accessibility.md 5.3). */
  readonly onRetry?: () => void;
  /** Replaces the catalogue title for one operation (M4), for example "That session has already ended." */
  readonly title?: string;
  readonly variant?: 'danger' | 'info';
  /** The content failed to load (`ErrorAlert`). */
  readonly fills?: boolean;
}

/**
 * Focusable ErrorAlert for a server or network refusal, so a failed submit can move focus to it
 * (A15). A replaced title or a network failure drops the recovery text.
 */
export const ErrorNotice = forwardRef<HTMLDivElement, ErrorNoticeProps>(function ErrorNotice(props, ref) {
  return <ErrorAlert ref={ref} focusable recovery="unlessTitleOrNetwork" {...props} />;
});
