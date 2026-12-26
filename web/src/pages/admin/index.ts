// Route modules of /admin, /admin/users, /admin/users/:userId and /admin/invitations
// (ia.md section 3.7). The router renders them for administrators only; everyone else gets
// the identical Page not found (FR-PERM-004). C1.5 replaces the placeholders behind these
// exports without touching web/src/app/.
export { AdminHubPage } from './AdminHubPage';
export { AdminInvitationsPage } from './AdminInvitationsPage';
export { LibrariesAdminPage as AdminLibrariesPage } from './LibraryDialogs';
export { AdminUserDetailPage } from './AdminUserDetailPage';
export { AdminUserGroupDetailPage } from './AdminUserGroupDetailPage';
export { AdminUserGroupsPage } from './AdminUserGroupsPage';
export { AdminUsersPage } from './AdminUsersPage';
