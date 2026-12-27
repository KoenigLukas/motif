import { Navigate } from 'react-router';
import { useSession } from '../../session/SessionContext';
import { NotFoundPage } from '../NotFoundPage';

/**
 * /admin: the five areas are tabs on every administration page (`AdminFrame`), so there is no hub page of its
 * own. Administrators land on New speakers while one waits, as the count on the way here says, else on Users;
 * everyone else on Page not found (FR-PERM-004).
 */
export function AdminHubPage() {
  const { me, pendingCount } = useSession();
  if (!me || !me.isAdmin) {
    return <NotFoundPage />;
  }
  return <Navigate to={pendingCount > 0 ? '/admin/pending-speakers' : '/admin/users'} replace />;
}
