import type { ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { joinClasses } from './classNames';
import styles from './DetailsDisclosure.module.css';

export interface DetailsDisclosureProps {
  /** The text behind the collapsed "Details" summary, for example "Code: invitation_invalid" (M2). */
  readonly details?: string;
  /** Summary text; defaults to the shared "Details" label. */
  readonly summary?: ReactNode;
  /** Custom body instead of the monospace details text (for example a list). */
  readonly children?: ReactNode;
  /** Style differences of the summary (weight). */
  readonly summaryClassName?: string;
  /** Style differences of the host component (colour). */
  readonly className?: string;
}

/** The collapsed "Details" disclosure of alerts, notices and full-page states. */
export function DetailsDisclosure({ details, summary, children, className, summaryClassName }: DetailsDisclosureProps) {
  const intl = useIntl();
  return (
    <details className={joinClasses(styles.details, className)}>
      <summary className={joinClasses(styles.summary, summaryClassName)}>
        {summary ?? intl.formatMessage({ id: 'common.field.details' })}
      </summary>
      {children ?? <p className={styles.detailsText}>{details}</p>}
    </details>
  );
}
