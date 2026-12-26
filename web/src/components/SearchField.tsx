import { useEffect, useState } from 'react';
import {
  Button as RacButton,
  Input,
  Label,
  SearchField as RacSearchField,
  Text,
} from 'react-aria-components';
import { useIntl } from 'react-intl';
import { CloseIcon, SearchIcon } from '../icons';
import { joinClasses } from './classNames';
import styles from './SearchField.module.css';

export interface SearchFieldProps {
  /** Visible label (never a placeholder). */
  label: string;
  value: string;
  onChange: (value: string) => void;
  /** Accessible name of the clear button, for example "Clear search". */
  clearLabel?: string;
  help?: string;
  /** Polite status text under the field, for example "3 speakers match." */
  status?: string;
  /**
   * Milliseconds the status text waits after it last changed before it is shown (and so
   * announced), for example while the user is still typing. Default 0: shown at once.
   */
  statusDelay?: number;
  className?: string;
}

/** Labelled search field with a clear button (shown only when it has text; Esc also clears). */
export function SearchField({
  label,
  value,
  onChange,
  clearLabel,
  help,
  status,
  statusDelay = 0,
  className,
}: SearchFieldProps) {
  const intl = useIntl();
  const [shownStatus, setShownStatus] = useState(status);
  useEffect(() => {
    if (statusDelay <= 0) {
      return;
    }
    const timer = setTimeout(() => setShownStatus(status), statusDelay);
    return () => clearTimeout(timer);
  }, [status, statusDelay]);
  const announced = statusDelay > 0 ? shownStatus : status;

  return (
    <RacSearchField value={value} onChange={onChange} className={joinClasses(styles.search, className)}>
      <Label className={styles.label}>{label}</Label>
      <div className={styles.box}>
        <SearchIcon size="sm" className={styles.icon} />
        <Input className={styles.input} />
        <RacButton className={styles.clear} aria-label={clearLabel ?? intl.formatMessage({ id: 'components.searchField.clear' })}>
          <CloseIcon size="sm" />
        </RacButton>
      </div>
      {help ? (
        <Text slot="description" className={styles.help}>
          {help}
        </Text>
      ) : null}
      <p role="status" className={styles.help}>
        {announced ?? ''}
      </p>
    </RacSearchField>
  );
}
