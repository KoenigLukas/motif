import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { usePageTitle } from '../../hooks/usePageTitle';
import { useEffect, useId, useRef, useState } from 'react';
import { useNavigate, useParams } from 'react-router';
import { callApi, callWithApi, type User, type UserRights } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Avatar,
  BackLink,
  Badge,
  Button,
  ConfirmDialog,
  Link,
  PageHeader,
  SecretDialog,
  SectionPane,
  SettingRow,
  SettingRows,
  SkeletonList,
  Switch,
  useToast,
} from '../../components';
import { useIntl } from 'react-intl';
import { apiErrorTexts, catalogueMessage, type NormalizedApiError, isMissingError } from '../../errors';
import { KIND_TEXT } from './accessText';
import styles from './AdminPages.module.css';
import { adminText, AdminErrorAlert, describeExpiry, isUncertainFailure, useAdminResource, useLeaveOnForbidden } from './adminShared';
import { errorTextFor } from '../shared/errorText';
import { formatIsoDate } from '../shared/format';
import { listedInEffective } from '../shared/liveMatch';
import { useLeaveGuard } from '../../components/useLeaveGuard';
import { useLiveRead } from '../../hooks/useLiveRead';
import { UserAccess } from './UserAccess';
import { UUID_PATTERN } from '../../api/ids';
import { MissingItemState } from '../shared/MissingItemState';

type DialogKind = 'demote' | 'endSessions' | 'delete';

interface IssuedRecoveryLink {
  readonly link: string;
  readonly expiresAt: string;
}

/**
 * /admin/users/:userId (CD1 admin-user-detail.html, PA-13 to PA-17, E8 to E12, E17, E18).
 * A malformed or unknown ID shows the same not-found state (E9, FR-PERM-004).
 */
export function AdminUserDetailPage() {
  const { userId } = useParams<{ userId: string }>();
  if (!userId || !UUID_PATTERN.test(userId)) {
    return <MissingUser />;
  }
  // The key drops every piece of state, including an open one-time link, when the ID changes.
  return <UserDetail key={userId} userId={userId} />;
}

function MissingUser() {
  const intl = useIntl();
  usePageTitle(intl.formatMessage({ id: 'admin.userDetail.notFoundTitle' }));
  return (
    <MissingItemState
      listHref="/admin/users"
      listLabel={intl.formatMessage({ id: 'admin.userDetail.goToUsers' })}
    />
  );
}

function UserDetail({ userId }: { readonly userId: string }) {
  const intl = useIntl();
  const { api, me, endLocalSession, refreshMe } = useSession();
  const { addToast } = useToast();
  const navigate = useNavigate();
  const leave = useLeaveOnForbidden();
  const { focusAfterDialog, focusMainHeading } = useFocusHelpers();

  const user = useAdminResource<User>(async (signal) => {
    return callWithApi(api, (api) => callApi(() =>
      api.client.GET('/users/{userId}', { params: { path: { userId } }, signal }),
    ));
  });
  const rights = useAdminResource<UserRights>(async (signal) => {
    return callWithApi(api, (api) => callApi(() =>
      api.client.GET('/users/{userId}/rights', { params: { path: { userId } }, signal }),
    ));
  });

  const [isSwitching, setIsSwitching] = useState(false);
  const [switchError, setSwitchError] = useState<NormalizedApiError | null>(null);
  const [isIssuing, setIsIssuing] = useState(false);
  const [linkError, setLinkError] = useState<NormalizedApiError | null>(null);
  const [issued, setIssued] = useState<IssuedRecoveryLink | null>(null);
  const [dialog, setDialog] = useState<DialogKind | null>(null);
  const [isConfirming, setIsConfirming] = useState(false);
  const [dialogError, setDialogError] = useState<NormalizedApiError | null>(null);
  const issueButtonRef = useRef<HTMLButtonElement>(null);
  const accountId = useId();

  const loadedUser = user.data;
  const userError = user.error;
  const isSelf = loadedUser !== null && me !== null && loadedUser.id === me.id;
  const isForbidden = userError?.code === 'forbidden';
  const isMissing = isMissingError(userError);

  useEffect(() => {
    if (isForbidden) {
      leave();
    }
  }, [isForbidden, leave]);

  // Live updates (CD2 section 6): silent re-reads (N1). A 404 on a re-read means the user is
  // deleted or hidden: the screen shows "Page not found" in place, never a redirect (N7, LU-16).
  const [gone, setGone] = useState(false);
  const onGone = () => setGone(true);
  const memberOf = (groupId: string | undefined) =>
    (loadedUser?.userGroups ?? []).some((group) => group.id === groupId);
  const userLive = useLiveRead({
    resourceTypes: ['user', 'rights', 'userGroup'],
    match: (event) =>
      event.resourceType === 'userGroup' ? memberOf(event.resourceId) : event.resourceId === userId,
    read: user.refresh,
    onNotFound: onGone,
  });
  const rightsLive = useLiveRead({
    resourceTypes: ['rights', 'userGroup', 'speaker', 'room', 'speakerGroup'],
    match: (event) =>
      event.resourceType === 'rights'
        ? event.resourceId === userId
        : (event.resourceType === 'userGroup' && memberOf(event.resourceId)) ||
          listedInEffective(rights.data, event),
    read: rights.refresh,
    onNotFound: onGone,
  });
  const liveFailure = userLive.failure ?? rightsLive.failure;
  const liveRetry = userLive.failure ? userLive.retry : rightsLive.retry;

  // GE-9: the next getUserRights re-read swaps the editor for the administrator text; edits made
  // before are discarded with a polite status.
  const [accessDirty, setAccessDirty] = useState(false);
  const [accessDiscarded, setAccessDiscarded] = useState(false);
  const rightsAdmin = rights.data?.isAdmin ?? null;
  const [seenRightsAdmin, setSeenRightsAdmin] = useState(rightsAdmin);
  if (seenRightsAdmin !== rightsAdmin) {
    setSeenRightsAdmin(rightsAdmin);
    setAccessDiscarded(rightsAdmin === true && accessDirty);
    if (rightsAdmin === true) {
      setAccessDirty(false);
    }
  }

  const leaveGuard = useLeaveGuard(
    accessDirty,
    intl.formatMessage(
      { id: 'admin.userDetail.leaveGuard' },
      {
        name: loadedUser?.username ?? intl.formatMessage({ id: 'admin.userDetail.leaveGuardFallback' }),
      },
    ),
  );

  usePageTitle(
    loadedUser
      ? intl.formatMessage({ id: 'admin.userDetail.docTitle' }, { name: loadedUser.username })
      : null,
  );

  if (isMissing) {
    return <MissingUser />;
  }

  const username = loadedUser?.username ?? '';

  const dialogErrorProps = dialogError
    ? {
        message: errorTextFor(intl, dialogError),
        details: apiErrorTexts(intl, dialogError).detailsText ?? undefined,
      }
    : null;

  // The dialogs sit at one stable position after the page content, so an open dialog is the same
  // mounted dialog when the user is deleted (P2): the page turns into "Page not found" around it,
  // the submit is replaced by the not-found alert, and Close returns focus to the h1.
  const blockedAlert = gone ? { title: catalogueMessage(intl, 'not_found') } : null;
  const cancelLabel = intl.formatMessage({ id: gone ? 'common.action.close' : 'common.action.cancel' });
  const cancelDialog = () => {
    closeDialog();
    if (gone) {
      focusMainHeading();
    }
  };
  const dialogs = (
    <>
      <ConfirmDialog
        isOpen={dialog === 'demote'}
        title={intl.formatMessage({ id: 'admin.userDetail.demoteTitle' })}
        description={intl.formatMessage({ id: 'admin.userDetail.demoteBody' })}
        confirmLabel={intl.formatMessage({ id: 'admin.userDetail.demoteConfirm' })}
        cancelLabel={cancelLabel}
        blockedAlert={blockedAlert}
        isConfirming={isSwitching}
        error={dialogErrorProps}
        onConfirm={() => {
          void setAdministrator(false);
        }}
        onCancel={cancelDialog}
      />
      <ConfirmDialog
        isOpen={dialog === 'endSessions'}
        title={intl.formatMessage({ id: 'admin.userDetail.endSessionsTitle' }, { name: username })}
        description={intl.formatMessage(
          { id: 'admin.userDetail.endSessionsBody' },
          { name: username, self: isSelf ? 'yes' : 'no' },
        )}
        confirmLabel={intl.formatMessage({ id: 'admin.userDetail.endSessionsConfirm' })}
        cancelLabel={cancelLabel}
        blockedAlert={blockedAlert}
        isConfirming={isConfirming}
        error={dialogErrorProps}
        onConfirm={() => {
          void endSessions();
        }}
        onCancel={cancelDialog}
      />
      <ConfirmDialog
        isOpen={dialog === 'delete'}
        title={intl.formatMessage({ id: 'admin.userDetail.deleteTitle' }, { name: username })}
        description={intl.formatMessage({ id: 'admin.userDetail.deleteBody' }, { name: username })}
        confirmLabel={intl.formatMessage({ id: 'admin.userDetail.deleteButton' })}
        cancelLabel={cancelLabel}
        blockedAlert={blockedAlert}
        isConfirming={isConfirming}
        error={dialogErrorProps}
        onConfirm={() => {
          void deleteAccount();
        }}
        onCancel={cancelDialog}
      />
    </>
  );

  if (gone) {
    return (
      <>
        <MissingUser />
        {dialogs}
      </>
    );
  }

  /** Failures every action shares: 403 (E8) and the account being gone (E12). True when handled. */
  function handleSharedFailure(error: NormalizedApiError): boolean {
    if (error.code === 'forbidden') {
      setDialog(null);
      leave();
      return true;
    }
    if (error.code === 'not_found') {
      setDialog(null);
      addToast({ variant: 'warning', title: adminText(intl, 'userGone') });
      void navigate('/admin/users', { replace: true });
      return true;
    }
    return false;
  }

  /** The caller ended their own administrator status: leave /admin/* and let the session re-read getMe. */
  function leaveAfterSelfDemotion() {
    setDialog(null);
    // The session-level Me drops the Administration entry and the pending count.
    void refreshMe();
    addToast({ variant: 'info', title: intl.formatMessage({ id: 'admin.userDetail.noLongerAdmin' }) });
    void navigate('/rooms', { replace: true });
  }

  async function setAdministrator(isAdmin: boolean) {
    if (!api || !loadedUser || isSwitching) {
      return;
    }
    setIsSwitching(true);
    setSwitchError(null);
    setDialogError(null);
    const result = await callApi(() =>
      api.client.PUT('/users/{userId}/administrator', {
        params: { path: { userId } },
        body: { isAdmin },
      }),
    );
    setIsSwitching(false);
    if (result.ok) {
      user.setData(result.data);
      // A one-time link is never kept across a change of role (D-5).
      setIssued(null);
      setDialog(null);
      if (isSelf && !result.data.isAdmin) {
        leaveAfterSelfDemotion();
        return;
      }
      void rights.reload(true);
      return;
    }
    const { error } = result;
    if (handleSharedFailure(error)) {
      return;
    }
    // E10 (last_administrator) keeps the switch where the server says it is; so does any failure.
    setDialog(null);
    setSwitchError(error);
    if (isUncertainFailure(error)) {
      void user.reload(true);
    }
  }

  async function issueRecoveryLink() {
    if (!api || isIssuing) {
      return;
    }
    setIsIssuing(true);
    setLinkError(null);
    const result = await callApi(() =>
      api.client.POST('/users/{userId}/recovery-links', { params: { path: { userId } } }),
    );
    setIsIssuing(false);
    if (result.ok) {
      setIssued({ link: result.data.link, expiresAt: result.data.expiresAt });
      return;
    }
    const { error } = result;
    if (handleSharedFailure(error)) {
      return;
    }
    setLinkError(error);
    if (error.code === 'administrator_recovery' || isUncertainFailure(error)) {
      void user.reload(true);
    }
  }

  async function endSessions() {
    if (!api || !loadedUser || isConfirming) {
      return;
    }
    setIsConfirming(true);
    setDialogError(null);
    const result = await callApi(() =>
      api.client.POST('/users/{userId}/sessions/end', { params: { path: { userId } } }),
    );
    setIsConfirming(false);
    if (result.ok) {
      setDialog(null);
      if (isSelf) {
        endLocalSession('signed_out');
        return;
      }
      addToast({
        variant: 'success',
        title: intl.formatMessage(
          { id: 'admin.userDetail.sessionsEnded' },
          { name: loadedUser.username },
        ),
      });
      return;
    }
    if (handleSharedFailure(result.error)) {
      return;
    }
    setDialogError(result.error);
  }

  async function deleteAccount() {
    if (!api || !loadedUser || isConfirming) {
      return;
    }
    setIsConfirming(true);
    setDialogError(null);
    const result = await callApi(() =>
      api.client.DELETE('/users/{userId}', { params: { path: { userId } } }),
    );
    setIsConfirming(false);
    if (result.ok) {
      setDialog(null);
      if (isSelf) {
        endLocalSession('signed_out');
        return;
      }
      addToast({
        variant: 'success',
        title: intl.formatMessage({ id: 'admin.userDetail.deleted' }, { name: loadedUser.username }),
      });
      void navigate('/admin/users', { replace: true });
      return;
    }
    if (handleSharedFailure(result.error)) {
      return;
    }
    setDialogError(result.error);
    if (isUncertainFailure(result.error)) {
      void user.reload(true);
    }
  }

  function closeDialog() {
    setDialog(null);
    setDialogError(null);
  }

  if (!loadedUser) {
    if (userError && !isForbidden) {
      return (
        <div className={styles.stack}>
          <PageHeader back={{ to: '/admin/users', label: intl.formatMessage({ id: 'admin.nav.users' }) }} title={intl.formatMessage({ id: 'admin.userDetail.title' })} />
          <AdminErrorAlert error={userError} onRetry={() => void user.reload()} fills />
        </div>
      );
    }
    return (
      <div className={styles.stack}>
        <PageHeader back={{ to: '/admin/users', label: intl.formatMessage({ id: 'admin.nav.users' }) }} title={intl.formatMessage({ id: 'admin.userDetail.title' })} />
        <SkeletonList
          statusText={intl.formatMessage({ id: 'admin.userDetail.loading' })}
          rows={1}
          onRetry={() => void user.reload()}
        />
      </div>
    );
  }

  const userGroups = loadedUser.userGroups ?? [];
  const rightsData = rights.data;
  const forgetLink = () => {
    setIssued(null);
    // A4: Done removes the dialog; focus goes to the button that issues a new link.
    focusAfterDialog(() => issueButtonRef.current);
  };

  return (
    <>
      <div className={styles.stack}>
        <BackLink to="/admin/users" label={intl.formatMessage({ id: 'admin.nav.users' })} />
        <div className={styles.person}>
          <Avatar avatarKey={loadedUser.avatar} name={loadedUser.username} size="lg" className={styles.personFace} />
          <div className={styles.personWords}>
            <PageHeader title={loadedUser.username} />
            <div className={styles.personLine}>
              {loadedUser.isAdmin ? <span>{intl.formatMessage({ id: 'admin.users.roleAdmin' })}</span> : null}
              {userGroups.length > 0 ? (
                <section aria-label={intl.formatMessage({ id: 'admin.userDetail.userGroups' })}>
                  <ul className={styles.personGroups}>
                    {userGroups.map((group) => (
                      <li key={group.id}>
                        <Link variant="inline" href={`/admin/user-groups/${group.id}`} className={styles.personGroup}>
                          {group.name}
                        </Link>
                      </li>
                    ))}
                  </ul>
                </section>
              ) : null}
              <span>
                {intl.formatMessage({ id: 'admin.userDetail.since' }, { date: formatIsoDate(intl, loadedUser.createdAt) })}
              </span>
              {isSelf ? <Badge variant="you" label={intl.formatMessage({ id: 'admin.users.you' })} /> : null}
            </div>
          </div>
        </div>
        {liveFailure ? <AdminErrorAlert error={liveFailure} onRetry={liveRetry} /> : null}

        <div className={styles.userPanes}>
          <UserAccess
            userId={userId}
            username={loadedUser.username}
            userGroups={userGroups}
            rights={rightsData}
            isLoading={rights.isLoading}
            error={rights.error}
            onRetry={() => void rights.reload()}
            reload={rights.refresh}
            onSaved={(kind, saved) => {
              if (rightsData) {
                rights.setData({
                  ...rightsData,
                  direct: { ...rightsData.direct, [KIND_TEXT[kind].key]: saved },
                });
              }
              // The effective rights and their sources follow the new direct grants.
              void rights.refresh();
            }}
            onGone={onGone}
            onDirtyChange={setAccessDirty}
            wasDiscarded={accessDiscarded}
          />

          <SectionPane title={intl.formatMessage({ id: 'admin.userDetail.account' })} headingId={accountId}>
            {switchError ? (
              <AdminErrorAlert error={switchError} onDismiss={() => setSwitchError(null)} />
            ) : null}
            {linkError ? <AdminErrorAlert error={linkError} onDismiss={() => setLinkError(null)} /> : null}
            <SettingRows labelledBy={accountId}>
              <SettingRow
                title={intl.formatMessage({ id: 'admin.userDetail.adminSwitch' })}
                end={
                  <Switch
                    label={intl.formatMessage({ id: 'admin.userDetail.adminSwitch' })}
                    hideLabel
                    isSelected={loadedUser.isAdmin}
                    isDisabled={isSwitching}
                    onChange={(isSelected) => {
                      if (!isSelected && isSelf) {
                        setDialogError(null);
                        setDialog('demote');
                        return;
                      }
                      void setAdministrator(isSelected);
                    }}
                  />
                }
              />
              {loadedUser.isAdmin ? null : (
                <SettingRow
                  title={intl.formatMessage({ id: 'admin.userDetail.recoveryHeading' })}
                  end={
                    <Button
                      ref={issueButtonRef}
                      variant="secondary"
                      isPending={isIssuing}
                      onPress={() => {
                        void issueRecoveryLink();
                      }}
                    >
                      {intl.formatMessage({ id: 'admin.userDetail.issueRecovery' })}
                    </Button>
                  }
                />
              )}
              <SettingRow
                title={intl.formatMessage({ id: 'admin.userDetail.sessionsHeading' })}
                end={
                  <Button
                    variant="secondary"
                    aria-label={intl.formatMessage({ id: 'admin.userDetail.endSessionsLabel' }, { name: loadedUser.username })}
                    onPress={() => {
                      setDialogError(null);
                      setDialog('endSessions');
                    }}
                  >
                    {intl.formatMessage({ id: 'admin.userDetail.endSessions' })}
                  </Button>
                }
              />
              <SettingRow
                title={intl.formatMessage({ id: 'admin.userDetail.deleteRow' }, { name: loadedUser.username })}
                end={
                  <Button
                    variant="destructiveQuiet"
                    aria-label={intl.formatMessage({ id: 'admin.userDetail.deleteRow' }, { name: loadedUser.username })}
                    onPress={() => {
                      setDialogError(null);
                      setDialog('delete');
                    }}
                  >
                    {intl.formatMessage({ id: 'common.action.delete' })}
                  </Button>
                }
              />
            </SettingRows>
          </SectionPane>
        </div>
      </div>
      {issued && !loadedUser.isAdmin ? (
        <SecretDialog
          title={intl.formatMessage({ id: 'admin.userDetail.recoveryTitle' }, { name: loadedUser.username })}
          label={intl.formatMessage({ id: 'admin.userDetail.recoveryLinkLabel' })}
          value={issued.link}
          copyLabel={intl.formatMessage({ id: 'admin.userDetail.copyRecoveryLink' })}
          warning={intl.formatMessage({ id: 'admin.userDetail.recoveryWarning' })}
          onDone={forgetLink}
        >
          <p className={styles.cardText}>{describeExpiry(intl, issued.expiresAt)}</p>
        </SecretDialog>
      ) : null}
      {dialogs}
      {leaveGuard}
    </>
  );
}
