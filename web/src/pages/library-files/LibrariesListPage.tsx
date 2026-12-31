import { useIntl } from 'react-intl';
import { Navigate, useLocation, useSearchParams } from 'react-router';
import { EmptyState, EntityIcon, ErrorAlert, Link, useSegmentsFit } from '../../components';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useSession } from '../../session/SessionContext';
import { LibraryLinks } from '../libraries';
import { canPlayFrom, readLastLibrary } from '../libraries/play';
import { LibraryTabs } from '../music/LibraryTabs';
import { NotFoundPage } from '../NotFoundPage';
import { NowPane } from '../shared/NowPane';
import { FolderHeader } from './FolderHeader';
import { FolderPageSearch } from './LibrarySearch';
import styles from './LibraryFiles.module.css';
import { LoadingTiles } from './LoadingTiles';
import { allLibrariesHref } from './Segments';
import { useLibraryList } from './useLibraryList';

/**
 * /libraries (LF-1, D-244): with more libraries than one row holds, or at `?view=all`, all of them as tiles
 * (LF-1a, D-259). Else it leads to the library this user opened last in this tab, else to the first one they may
 * use, music they can play before the rest. Without one an administrator is shown the way to set
 * one up, and everyone else reads "Page not found".
 */
export function LibrariesListPage() {
  const intl = useIntl();
  const { me } = useSession();
  const libraries = useLibraryList();
  useLiveRead({ resourceTypes: ['library', 'rights'], read: libraries.refresh });
  const { state } = libraries;
  const [search] = useSearchParams();
  const location = useLocation();
  const usable = state.status === 'ready' ? state.data.filter((library) => library.rights.use) : [];
  const { ruler, fits } = useSegmentsFit(
    usable.map(({ name }) => name),
    usable.filter(({ symbol }) => symbol).length,
  );

  let body;
  if (state.status === 'loading') {
    body = <LoadingTiles statusText={intl.formatMessage({ id: 'libraries.files.list.loading' })} onRetry={libraries.retry} />;
  } else if (state.status === 'error') {
    body = <ErrorAlert error={state.error} onRetry={libraries.retry} fills />;
  } else if (usable.length > 1 && search.get('view') === 'all') {
    const sort = search.get('sort');
    body = <LibraryLinks libraries={usable} href={(id) => `/libraries/${id}${sort ? `?sort=${encodeURIComponent(sort)}` : ''}`} />;
  } else if (usable.length > 1 && fits !== true) {
    // Kept in the address, so the tiles stay when the window grows. Nothing is drawn before the row is measured.
    body = fits === false ? <Navigate to={allLibrariesHref()} replace state={location.state} /> : null;
  } else {
    const last = readLastLibrary(me?.id);
    const target = usable.find(({ id }) => id === last) ?? usable.find(canPlayFrom) ?? usable[0];
    if (target) return <Navigate to={`/libraries/${target.id}`} replace state={location.state} />;
    if (!me?.isAdmin) return <NotFoundPage recovery="rooms" />;
    body = (
      <EmptyState
        icon={<EntityIcon kind="library" />}
        title={intl.formatMessage({ id: 'libraries.files.list.empty' })}
        action={
          <Link variant="primaryButton" href="/admin/libraries">
            {intl.formatMessage({ id: 'libraries.files.list.setUp' })}
          </Link>
        }
      />
    );
  }
  return (
    <div className={styles.layout}>
      <div className={styles.page}>
        <FolderHeader title={intl.formatMessage({ id: 'shell.nav.library' })} search={<FolderPageSearch />} />
        <LibraryTabs current="folders" canTidy={usable.some(({ rights }) => rights.manage)} />
        {ruler}
        {body}
      </div>
      <NowPane />
    </div>
  );
}
