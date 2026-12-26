import { useIntl } from 'react-intl';
import vhStyles from '../../components/visuallyHidden.module.css';
import { LockIcon } from '../../icons';
import styles from './Segments.module.css';

/** The library takes no files (LF-15): a lock at its name, for those who manage it. */
export function ReadOnlyMark() {
  const text = useIntl().formatMessage({ id: 'libraries.files.readOnlyBadge' });
  return (
    <>
      {' '}
      <span className={styles.lock} title={text}>
        <LockIcon size="sm" />
        <span className={vhStyles.visuallyHidden}>{text}</span>
      </span>
    </>
  );
}
