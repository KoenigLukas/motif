import { useMemo, useState } from 'react';
import { useIntl } from 'react-intl';
import { useNavigate } from 'react-router';
import { callApi, noClient, type User, type UserGroup } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Avatar,
  Badge,
  Button,
  EmptyState,
  EntityIcon,
  SearchField,
  SectionPane,
  SettingRow,
  SettingRows,
  SkeletonList,
  useToast,
} from '../../components';
import { useLiveRead } from '../../hooks/useLiveRead';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './AdminPages.module.css';
import {
  AdminErrorAlert,
  AdminFrame,
  useAdminResource,
} from './adminShared';
import { PlusIcon } from '../../icons';
import { UserGroupCreateDialog } from './UserGroupDialogs';
import { memberNamesText } from './userGroupText';

/** Case-insensitive substring match on the name (UL-3). */
export function userGroupMatches(group: UserGroup, query: string): boolean {
  const needle = query.trim().toLowerCase();
  return needle === '' || group.name.toLowerCase().includes(needle);
}

/** More groups than this get a search field; fewer are seen at once. */
const SEARCH_FROM = 6;

/** The first faces of a group, one over the other. Decorative: the names stand in the row. */
function FacePile({ users }: { readonly users: readonly User[] }) {
  return (
    <span className={styles.pile} aria-hidden="true">
      {users.slice(0, 3).map((user) => (
        <Avatar key={user.id} avatarKey={user.avatar} name={user.username} className={styles.pileFace} />
      ))}
    </span>
  );
}

/**
 * /admin/user-groups: every user group in the server's order, its members' names and faces, and New group
 * (CD4 UL-1 to UL-5). A standard user never reaches it: the router shows Page not found.
 */
export function AdminUserGroupsPage() {
  const { api } = useSession();
  const navigate = useNavigate();
  const { addToast } = useToast();
  const intl = useIntl();
  const [query, setQuery] = useState('');
  const [isCreating, setIsCreating] = useState(false);

  const groups = useAdminResource<readonly UserGroup[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/user-groups', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  // memberCount changes arrive as userGroup events; a rights event may remove the screen's right.
  const live = useLiveRead({ resourceTypes: ['userGroup', 'rights'], read: groups.refresh });

  // The faces come from one read of all users, never one per group. Without it the rows say how many members there are.
  const users = useAdminResource<readonly User[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/users', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  useLiveRead({ resourceTypes: ['user', 'userGroup'], read: users.refresh });
  const membersOf = useMemo(() => {
    const byGroup = new Map<string, User[]>();
    for (const user of [...(users.data ?? [])].sort((a, b) => a.username.localeCompare(b.username, intl.locale))) {
      for (const { id } of user.userGroups ?? []) byGroup.set(id, [...(byGroup.get(id) ?? []), user]);
    }
    return byGroup;
  }, [users.data, intl.locale]);

  const items = groups.data;
  const filtered = useMemo(
    () => (items ?? []).filter((group) => userGroupMatches(group, query)),
    [items, query],
  );

  const createButton = (
    <Button variant="primary" onPress={() => setIsCreating(true)}>
      <PlusIcon />
      {intl.formatMessage({ id: 'admin.userGroups.create' })}
    </Button>
  );

  let body = null;
  if (items) {
    const total = items.length;
    body =
      total === 0 ? (
        <EmptyState
          icon={<EntityIcon kind="userGroup" size="lg" />}
          title={intl.formatMessage({ id: 'admin.userGroups.emptyTitle' })}
          body={intl.formatMessage({ id: 'admin.userGroups.emptyBody' })}
          action={{
            label: intl.formatMessage({ id: 'admin.userGroups.create' }),
            onPress: () => setIsCreating(true),
          }}
        />
      ) : (
        <>
          <p className={vhStyles.visuallyHidden}>
            {intl.formatMessage({ id: 'admin.userGroups.count' }, { count: total })}
          </p>
          {total >= SEARCH_FROM || query !== '' ? (
            <SearchField
              label={intl.formatMessage({ id: 'admin.userGroups.search' })}
              value={query}
              onChange={setQuery}
              status={
                query.trim()
                  ? intl.formatMessage(
                      { id: 'admin.userGroups.searchStatus' },
                      { shown: filtered.length, total },
                    )
                  : undefined
              }
              statusDelay={500}
            />
          ) : null}
          {filtered.length === 0 ? (
            <EmptyState
              icon={<EntityIcon kind="userGroup" size="lg" />}
              title={intl.formatMessage({ id: 'admin.userGroups.noMatch' }, { query: query.trim() })}
              action={
                <Button onPress={() => setQuery('')}>
                  {intl.formatMessage({ id: 'admin.userGroups.clearSearch' })}
                </Button>
              }
            />
          ) : (
            <SectionPane aria-label={intl.formatMessage({ id: 'admin.userGroups.listLabel' })}>
              <SettingRows label={intl.formatMessage({ id: 'admin.userGroups.listLabel' })}>
                {filtered.map((group) => {
                  const members = membersOf.get(group.id) ?? [];
                  return (
                    <SettingRow
                      key={group.id}
                      to={`/admin/user-groups/${group.id}`}
                      className={styles.wholeRow}
                      title={
                        <>
                          {group.name}
                          {group.isDefault ? (
                            <>
                              {' '}
                              <Badge
                                variant="info"
                                label={intl.formatMessage({ id: 'admin.userGroups.defaultBadge' })}
                                className={styles.softLabel}
                              />
                            </>
                          ) : null}
                        </>
                      }
                      note={memberNamesText(intl, members.map((user) => user.username), group.memberCount)}
                      end={members.length > 0 ? <FacePile users={members} /> : undefined}
                    />
                  );
                })}
              </SettingRows>
            </SectionPane>
          )}
        </>
      );
  }

  return (
    <AdminFrame current="user-groups" action={createButton}>
      {groups.isLoading ? (
        <SkeletonList
          statusText={intl.formatMessage({ id: 'admin.userGroups.loading' })}
          slowMessage={intl.formatMessage({ id: 'admin.userGroups.slow' })}
          onRetry={() => void groups.reload()}
        />
      ) : groups.error ? (
        <AdminErrorAlert error={groups.error} onRetry={() => void groups.reload()} />
      ) : (
        <>
          {live.failure ? <AdminErrorAlert error={live.failure} onRetry={live.retry} /> : null}
          {body}
        </>
      )}
      {isCreating ? (
        <UserGroupCreateDialog
          onClose={() => setIsCreating(false)}
          onReload={() => void groups.refresh()}
          onCreated={(group) => {
            setIsCreating(false);
            addToast({ variant: 'success', title: intl.formatMessage({ id: 'admin.userGroups.createdToast' }, { name: group.name }),
            });
            void navigate(`/admin/user-groups/${group.id}`);
          }}
        />
      ) : null}
    </AdminFrame>
  );
}
