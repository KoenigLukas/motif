import { forwardRef } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { Alert } from './Alert';
import { joinClasses } from './classNames';
import styles from './FormAlert.module.css';

export interface FormAlertProps {
  /** Number of problems. The alert only counts them; it never repeats the field messages (A15). */
  count: number;
  /** Optional single server message, for example "Choose another username." */
  body?: string;
  /** Optional collapsed Details text, for example "Code: username_taken" (M2). */
  details?: string;
  className?: string;
}

export function formAlertTitle(intl: IntlShape, count: number): string {
  return intl.formatMessage({ id: 'components.formAlert.title' }, { count });
}

/**
 * Form-level alert (role="alert"). The page focuses it on submit when no single
 * field takes the focus (A15); it is programmatically focusable (tabIndex -1).
 */
export const FormAlert = forwardRef<HTMLDivElement, FormAlertProps>(function FormAlert(
  { count, body, details, className },
  ref,
) {
  const intl = useIntl();
  if (count <= 0) {
    return null;
  }

  return (
    <div ref={ref} tabIndex={-1} className={joinClasses(styles.wrapper, className)}>
      <Alert variant="danger" title={formAlertTitle(intl, count)} body={body} details={details} />
    </div>
  );
});
