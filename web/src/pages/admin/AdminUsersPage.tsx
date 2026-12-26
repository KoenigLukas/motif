import { useEffect, useMemo } from 'react';
import { callApi, noClient, type User } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Avatar,
  Badge,
  EmptyState,
  Link,
  SectionPane,
  SettingRow,
  SettingRows,
} from '../../components';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './AdminPages.module.css';
import { useLiveRead } from '../../hooks/useLiveRead';
import {
  AdminErrorAlert,
  AdminListState,
  AdminFrame,
  useAdminResource,
  useLeaveOnForbidden,
} from './adminShared';
import { PlusIcon } from '../../icons';
import { useIntl, type IntlShape } from 'react-intl';

/** The one line under a name: "Administrator", else the user groups. */
function roleText(intl: IntlShape, user: User): string {
  if (user.isAdmin) return intl.formatMessage({ id: 'admin.users.roleAdmin' });
  const names = (user.userGroups ?? []).map((group) => group.name);
  return names.length > 0 ? names.join(', ') : intl.formatMessage({ id: 'admin.users.roleStandard' });
}

/**
 * /admin/users: all accounts sorted by username (CD1 admin-users.html, PA-12, E8, E18).
 * One row per account: face, name, and Administrator or the groups. The entries carry no secret (FR-AUTH-008).
 */
export function AdminUsersPage() {
  const { api, me } = useSession();
  const intl = useIntl();
  const leave = useLeaveOnForbidden();

  const users = useAdminResource<readonly User[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/users', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  const { error, reload } = users;
  // Live updates (CD2 section 6): rows change in place, keyed by id (P7); no announcement (N1).
  const live = useLiveRead({ resourceTypes: ['user', 'userGroup'], read: users.refresh });

  const isForbidden = error?.code === 'forbidden';
  useEffect(() => {
    if (isForbidden) {
      leave();
    }
  }, [isForbidden, leave]);

  const rows = useMemo(
    () =>
      [...(users.data ?? [])].sort((a, b) =>
        a.username.localeCompare(b.username, intl.locale, { sensitivity: 'base' }),
      ),
    [users.data, intl.locale],
  );

  const isOnlyYou = rows.length === 1 && rows[0]?.id === me?.id;

  return (
    <AdminFrame
      current="users"
      action={
        <Link variant="primaryButton" href="/admin/invitations">
          <PlusIcon />
          {intl.formatMessage({ id: 'admin.users.issueInvitation' })}
        </Link>
      }
    >
      <AdminListState
        loadingText={intl.formatMessage({ id: 'admin.users.loading' })}
        error={isForbidden ? null : error}
        isLoading={users.isLoading || isForbidden}
        onRetry={() => void reload()}
      >
        {users.data ? (
          <>
            {live.failure ? <AdminErrorAlert error={live.failure} onRetry={live.retry} /> : null}
            <p className={vhStyles.visuallyHidden}>
              {intl.formatMessage({ id: 'admin.users.count' }, { count: rows.length })}
            </p>
            {rows.length === 0 ? (
              <EmptyState title={intl.formatMessage({ id: 'admin.users.emptyTitle' })} />
            ) : (
              <SectionPane aria-label={intl.formatMessage({ id: 'admin.users.title' })}>
                <SettingRows label={intl.formatMessage({ id: 'admin.users.title' })}>
                  {rows.map((user) => (
                    <SettingRow
                      key={user.id}
                      to={`/admin/users/${user.id}`}
                      lead={<Avatar avatarKey={user.avatar} name={user.username} />}
                      title={
                        <>
                          {user.username}
                          {user.id === me?.id ? (
                            <>
                              {' '}
                              <Badge variant="you" label={intl.formatMessage({ id: 'admin.users.you' })} className={styles.softLabel} />
                            </>
                          ) : null}
                        </>
                      }
                      note={roleText(intl, user)}
                    />
                  ))}
                </SettingRows>
              </SectionPane>
            )}
            {isOnlyYou ? (
              <div className={styles.nextStep}>
                <p>{intl.formatMessage({ id: 'admin.users.nextStep' })}</p>
                <Link variant="primaryButton" href="/admin/invitations">
                  {intl.formatMessage({ id: 'admin.users.issueInvitation' })}
                </Link>
              </div>
            ) : null}
          </>
        ) : null}
      </AdminListState>
    </AdminFrame>
  );
}
