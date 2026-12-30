import { useIntl } from 'react-intl';
import { BackIcon } from '../icons';
import { Link } from './Link';
import { AS_LEFT } from './visits';
import styles from './BackLink.module.css';

export interface BackLinkProps {
  /** The page it opens, always this one, whatever led here (ia.md section 5). */
  readonly to: string;
  /** The name of that page, for example "Home" or "Kitchen". */
  readonly label: string;
}

/** The way back from a detail page: the first link of the page, above its heading, at every width. */
export function BackLink({ to, label }: BackLinkProps) {
  const intl = useIntl();
  return (
    <Link href={to} routerOptions={AS_LEFT} className={styles.back} aria-label={intl.formatMessage({ id: 'components.back.to' }, { name: label })}>
      <BackIcon size="sm" />
      <span>{label}</span>
    </Link>
  );
}
