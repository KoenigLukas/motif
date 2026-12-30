import { useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { useNavigate, useParams } from 'react-router';
import { callApi, callWithApi, type UserGroupDetail } from '../../api';
import { UUID_PATTERN } from '../../api/ids';
import { useSession } from '../../session/SessionContext';
import { Badge, Button, PageHeader, SectionPane, SettingRow, SettingRows, SkeletonList, useToast } from '../../components';
import { isMissingError } from '../../errors';
import { useLeaveGuard } from '../../components/useLeaveGuard';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { usePageTitle } from '../../hooks/usePageTitle';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { MissingItemState } from '../shared/MissingItemState';
import styles from './AdminPages.module.css';
import { AdminErrorAlert } from './adminShared';
import { UserGroupAccess } from './UserGroupAccess';
import {
  UserGroupDeleteDialog,
  UserGroupRenameDialog,
} from './UserGroupDialogs';
import { UserGroupMembers } from './UserGroupMembers';
import groupStyles from './UserGroups.module.css';

/**
 * /admin/user-groups/:userGroupId: name, members, access, Rename and Delete (CD4 UD-1 to UD-8).
 * A malformed or unknown ID is "Page not found".
 */
export function AdminUserGroupDetailPage() {
  const { userGroupId } = useParams<{ userGroupId: string }>();
  if (!userGroupId || !UUID_PATTERN.test(userGroupId)) {
    return <MissingUserGroup />;
  }
  // The key drops all state (dialogs, edits) when the ID changes: never data of another group.
  return <UserGroupDetailScreen key={userGroupId} userGroupId={userGroupId} />;
}

function MissingUserGroup() {
  const intl = useIntl();
  usePageTitle(intl.formatMessage({ id: 'admin.userGroups.detail.notFoundTitle' }));
  return (
    <div className={styles.stack}>
      <MissingItemState
        listHref="/admin/user-groups"
        listLabel={intl.formatMessage({ id: 'admin.userGroups.detail.goToList' })}
      />
    </div>
  );
}

function UserGroupDetailScreen({ userGroupId }: { readonly userGroupId: string }) {
  const { api } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const navigate = useNavigate();
  const [isRenaming, setIsRenaming] = useState(false);
  const [isDeleting, setIsDeleting] = useState(false);
  const [gone, setGone] = useState(false);
  const renameButtonRef = useRef<HTMLButtonElement>(null);
  const deleteButtonRef = useRef<HTMLButtonElement>(null);
  const [membersDirty, setMembersDirty] = useState(false);
  const [accessDirty, setAccessDirty] = useState(false);

  const resource = useResource<UserGroupDetail>(async (signal) => {
    return callWithApi(api, (client) =>
      callApi(() =>
        client.client.GET('/user-groups/{userGroupId}', {
          params: { path: { userGroupId } },
          signal,
        }),
      ),
    );
  });
  const { state } = resource;
  const group = state.status === 'ready' ? state.data : null;

  // Live updates (CD4): userGroup of this id, user (usernames of the members) and rights re-read
  // the group; the members editor keeps its edits and moves only its baseline. A 404 is
  // "Page not found" in place.
  const live = useLiveRead({
    resourceTypes: ['userGroup', 'user', 'rights'],
    match: (event) =>
      event.resourceType !== 'userGroup' ||
      event.resourceId === undefined ||
      event.resourceId === userGroupId,
    read: resource.refresh,
    onNotFound: () => setGone(true),
  });

  const leaveGuard = useLeaveGuard(
    membersDirty || accessDirty,
    intl.formatMessage(
      {
        id: membersDirty
          ? 'admin.userGroups.detail.leaveGuardMembers'
          : 'admin.userGroups.detail.leaveGuardAccess',
      },
      { name: group?.name ?? intl.formatMessage({ id: 'admin.userGroups.detail.thisGroup' }) },
    ),
  );

  usePageTitle(group ? intl.formatMessage({ id: 'admin.userGroups.detail.docTitle' }, { name: group.name }) : null);

  const notFound =
    gone ||
    (state.status === 'error' && isMissingError(state.error));

  const { focusAfterClose, focusSoon } = useFocusHelpers();

  // The dialogs stay mounted at one position, so they survive the page turning into "Page not found".
  const renameDialog =
    group && isRenaming ? (
      <UserGroupRenameDialog
        group={group}
        isGone={notFound}
        onClose={() => {
          setIsRenaming(false);
          focusAfterClose(renameButtonRef, notFound);
        }}
        onSaved={(saved) => {
          resource.setData({ ...group, ...saved, members: group.members, grants: group.grants });
          setIsRenaming(false);
          addToast({ variant: 'success', title: intl.formatMessage({ id: 'admin.userGroups.detail.renamedToast' }, { name: saved.name }),
          });
          focusSoon(() => renameButtonRef.current);
          void resource.refresh();
        }}
        onGone={() => setGone(true)}
        onReload={() => void resource.refresh()}
      />
    ) : null;
  const deleteDialog =
    group && isDeleting ? (
      <UserGroupDeleteDialog
        group={group}
        isGone={notFound}
        onClose={() => {
          setIsDeleting(false);
          focusAfterClose(deleteButtonRef, notFound);
        }}
        onGone={() => setGone(true)}
        onReload={resource.refresh}
        onDeleted={(deleted) => {
          addToast({ variant: 'success', title: intl.formatMessage({ id: 'admin.userGroups.detail.deletedToast' }, { name: deleted.name }),
          });
          void navigate('/admin/user-groups', { replace: true });
        }}
      />
    ) : null;

  if (notFound) {
    return (
      <>
        <MissingUserGroup />
        {renameDialog}
        {deleteDialog}
      </>
    );
  }

  if (!group) {
    return (
      <div className={styles.stack}>
        <PageHeader back={{ to: '/admin/user-groups', label: intl.formatMessage({ id: 'admin.userGroups.title' }) }} title={intl.formatMessage({ id: 'admin.userGroups.detail.title' })} />
        {state.status === 'error' ? (
          <AdminErrorAlert error={state.error} onRetry={resource.retry} fills />
        ) : (
          <SkeletonList
            statusText={intl.formatMessage({ id: 'admin.userGroups.detail.loading' })}
            slowMessage={intl.formatMessage({ id: 'admin.userGroups.detail.slow' })}
            rows={1}
            onRetry={resource.retry}
          />
        )}
      </div>
    );
  }

  return (
    <>
      <div className={styles.stack}>
        <PageHeader
          back={{ to: '/admin/user-groups', label: intl.formatMessage({ id: 'admin.userGroups.title' }) }}
          title={group.name}
          action={
            <Button ref={renameButtonRef} variant="secondary" onPress={() => setIsRenaming(true)}>
              {intl.formatMessage({ id: 'common.action.rename' })}
            </Button>
          }
        />
        {group.isDefault ? (
          <p className={groupStyles.default}>
            <Badge variant="info" label={intl.formatMessage({ id: 'admin.userGroups.defaultBadge' })} />
          </p>
        ) : null}
        {live.failure ? <AdminErrorAlert error={live.failure} onRetry={live.retry} /> : null}

        <div className={styles.userPanes}>
          <UserGroupAccess
            group={group}
            reloadGroup={resource.refresh}
            onSaved={resource.setData}
            onGone={() => setGone(true)}
            onDirtyChange={setAccessDirty}
          />
          <div className={groupStyles.side}>
            <UserGroupMembers
              group={group}
              reloadGroup={resource.refresh}
              onSaved={resource.setData}
              onGone={() => setGone(true)}
              onDirtyChange={setMembersDirty}
            />
            <SectionPane aria-label={intl.formatMessage({ id: 'admin.userGroups.detail.deleteHeading' })}>
              {group.isDefault ? (
                <p className={groupStyles.deleteNote}>
                  {intl.formatMessage({ id: 'admin.userGroups.detail.deleteDefaultNote' })}
                </p>
              ) : (
                <SettingRows label={intl.formatMessage({ id: 'admin.userGroups.detail.deleteHeading' })}>
                  <SettingRow
                    title={intl.formatMessage({ id: 'admin.userGroups.detail.deleteHeading' })}
                    end={
                      <Button
                        ref={deleteButtonRef}
                        variant="destructiveQuiet"
                        aria-label={intl.formatMessage({ id: 'admin.userGroups.detail.deleteHeading' })}
                        onPress={() => setIsDeleting(true)}
                      >
                        {intl.formatMessage({ id: 'common.action.delete' })}
                      </Button>
                    }
                  />
                </SettingRows>
              )}
            </SectionPane>
          </div>
        </div>
      </div>
      {renameDialog}
      {deleteDialog}
      {leaveGuard}
    </>
  );
}
