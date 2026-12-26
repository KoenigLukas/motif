import { Navigate } from 'react-router';
import { useSession } from '../../session/SessionContext';
import { NotFoundPage } from '../NotFoundPage';

/**
 * /admin: the five areas are tabs on every administration page (`AdminFrame`), so there is no hub page of its
 * own. Administrators land on Users, everyone else on Page not found (FR-PERM-004).
 */
export function AdminHubPage() {
  const { me } = useSession();
  if (!me || !me.isAdmin) {
    return <NotFoundPage />;
  }
  return <Navigate to="/admin/users" replace />;
}
