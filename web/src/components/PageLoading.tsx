import { useIntl } from 'react-intl';
import { LogoMark } from './LogoMark';
import styles from './PageLoading.module.css';
import vhStyles from './visuallyHidden.module.css';

/** While the program of a page comes: the logo with its ball on the way, once it lasts long enough to notice. */
export function PageLoading() {
  const intl = useIntl();
  return (
    <div className={styles.loading} aria-busy="true">
      <LogoMark state="roll" className={styles.logo} />
      <p role="status" className={vhStyles.visuallyHidden}>
        {intl.formatMessage({ id: 'components.loading' })}
      </p>
    </div>
  );
}
