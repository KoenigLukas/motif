import { createContext, useContext, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { useLocation, useNavigationType, type NavigationType } from 'react-router';
import { BackIcon } from '../icons';
import { Link } from './Link';
import { isWithin } from './paths';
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
    <Link href={to} className={styles.back} aria-label={intl.formatMessage({ id: 'components.back.to' }, { name: label })}>
      <BackIcon size="sm" />
      <span>{label}</span>
    </Link>
  );
}

/** One page of this tab and the page that led to it. */
interface Visit {
  readonly path: string;
  readonly from: Visit | null;
}

/** Remembers what led to each entry of the browser history, so Back and Forward find it again. */
function createTrail() {
  const visits = new Map<string, Visit>();
  let last: Visit | null = null;
  return (key: string, path: string, type: NavigationType): Visit => {
    let visit = visits.get(key);
    if (visit?.path !== path) {
      const from: Visit | null = type === 'PUSH' ? last : type === 'REPLACE' ? (last?.from ?? null) : null;
      visit = { path, from };
      visits.set(key, visit);
    }
    last = visit;
    return visit;
  };
}

const VisitContext = createContext<Visit | null>(null);

/** Watches the way through the pages for `useCameFrom`; the shell puts it around every page. */
export function VisitProvider({ children }: { readonly children: ReactNode }) {
  const { key, pathname } = useLocation();
  const type = useNavigationType();
  const [visit] = useState(createTrail);
  return <VisitContext.Provider value={visit(key, pathname, type)}>{children}</VisitContext.Provider>;
}

/**
 * Whether the reader came to `page` from `origin`, each with the pages below it (a plan, a log, a play sheet).
 * So a page that belongs to two places can name the right one. After a reload the answer is no.
 */
export function useCameFrom(page: string, origin: string | null): boolean {
  let visit = useContext(VisitContext);
  while (visit && isWithin(visit.path, page)) visit = visit.from;
  return visit !== null && origin !== null && isWithin(visit.path, origin);
}
