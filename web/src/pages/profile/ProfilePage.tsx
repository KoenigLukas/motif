import { useEffect, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type MotifApiClient } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Message, PageHeader, SkeletonList } from '../../components';
import { AppearanceCard } from './AppearanceCard';
import { DeleteAccountCard } from './DeleteAccountCard';
import { DeviceCard } from './DeviceCard';
import { ErrorNotice } from './ErrorNotice';
import { PasswordPane } from './PasswordPane';
import { PhonesPane } from './PhonesPane';
import { PicturePane, type PickedFace } from './PicturePane';
import { ProfileHead } from './ProfileHead';
import { ProgramsPane } from './ProgramsPane';
import { RightsCard } from './RightsCard';
import { SessionsPane } from './SessionsPane';
import styles from './Profile.module.css';
import { listedInEffective } from '../shared/liveMatch';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';

/**
 * /profile (CD1: flows/profile-and-admin-accounts.md PA-1 to PA-10, E1 to E6, E16, E18). One page: the
 * head, the picture, the look, "This device", "Signed in on", "Phones", "Connected programs", the password, "You may use" and the deletion. The page
 * reads getMe, listAvatars and getUserRights itself and shows data only as the server confirmed it
 * (FR-APP-006), but for a picture just picked (ADR 0145). `/profile/sessions` is the same page with the focus on the "Signed in on" heading.
 */
export function ProfilePage({ focus }: { readonly focus?: 'sessions' } = {}) {
  const { api, me } = useSession();
  if (!api || !me) {
    return null;
  }
  return <ProfileContent api={api} meId={me.id} focus={focus} />;
}

function ProfileContent({
  api,
  meId,
  focus,
}: {
  readonly api: MotifApiClient;
  readonly meId: string;
  readonly focus: 'sessions' | undefined;
}) {
  const { refreshMe } = useSession();
  const intl = useIntl();
  const meResource = useResource((signal) => api.getMe({ signal }));
  const avatars = useResource(async (signal) => {
    const result = await callApi(() => api.client.GET('/avatars', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  const rights = useResource((signal) =>
    callApi(() =>
      api.client.GET('/users/{userId}/rights', { params: { path: { userId: meId } }, signal }),
    ),
  );
  const [adminNotice, setAdminNotice] = useState(false);
  const [pickedFace, setPickedFace] = useState<PickedFace | null>(null);

  // Live updates (CD2 section 6, Profile column): silent re-reads, no announcement (N1). The page
  // keeps its own getMe view; the shell refreshes the session-level Me separately.
  const meData = meResource.state.status === 'ready' ? meResource.state.data : null;
  const rightsData = rights.state.status === 'ready' ? rights.state.data : null;
  const meLive = useLiveRead({
    resourceTypes: ['user', 'rights', 'userGroup'],
    match: (event) =>
      event.resourceType === 'userGroup'
        ? (meData?.userGroups ?? []).some((group) => group.id === event.resourceId)
        : event.resourceId === meId,
    read: meResource.refresh,
  });
  const rightsLive = useLiveRead({
    resourceTypes: ['rights', 'userGroup', 'speaker', 'room', 'speakerGroup'],
    match: (event) =>
      event.resourceType === 'rights'
        ? event.resourceId === meId
        : (event.resourceType === 'userGroup' &&
            (meData?.userGroups ?? []).some((group) => group.id === event.resourceId)) ||
          listedInEffective(rightsData, event),
    read: rights.refresh,
  });
  const liveFailure = meLive.failure ?? rightsLive.failure;
  const liveRetry = meLive.failure ? meLive.retry : rightsLive.retry;

  /** Re-reads the page copy and the session-level Me (navigation, Administration entry). */
  const [rereads, setRereads] = useState(0);
  const reread = () => {
    setRereads((n) => n + 1);
    void meResource.refresh();
    void refreshMe();
  };

  const isReady = meResource.state.status === 'ready';
  const sessionsHeading = useRef<HTMLHeadingElement>(null);
  const { focusSoon } = useFocusHelpers();
  const focusSessions = () => focusSoon(() => sessionsHeading.current);
  // The address /profile/sessions opens the page at its sessions pane. The shell has put the focus on the
  // h1 by then, so this waits for the pane to be there.
  const hasFocused = useRef(false);
  useEffect(() => {
    if (focus === 'sessions' && isReady && !hasFocused.current) {
      hasFocused.current = true;
      focusSoon(() => sessionsHeading.current);
    }
  }, [focus, isReady, focusSoon]);

  let content;
  if (meResource.state.status === 'loading') {
    content = <SkeletonList shape="hero" statusText={intl.formatMessage({ id: 'profile.page.loading' })} onRetry={meResource.retry} />;
  } else if (meResource.state.status === 'error') {
    content = <ErrorNotice error={meResource.state.error} onRetry={meResource.retry} fills />;
  } else {
    const profile = meResource.state.data;
    content = (
      <>
        {liveFailure ? <ErrorNotice error={liveFailure} onRetry={liveRetry} /> : null}
        <ProfileHead profile={profile} picked={pickedFace} />
        <div className={styles.panes}>
          <PicturePane
            api={api}
            profile={profile}
            avatars={avatars}
            picked={pickedFace}
            onPick={setPickedFace}
            onSaved={(updated) => meResource.setData(updated)}
            onReread={reread}
          />
          <AppearanceCard />
          <DeviceCard />
          <SessionsPane api={api} meId={meId} headingRef={sessionsHeading} focusHeading={focusSessions} reloadKey={rereads} />
          <PhonesPane api={api} meId={meId} />
          <ProgramsPane api={api} />
          <PasswordPane api={api} onReread={reread} />
          <RightsCard state={rights.state} isAdmin={profile.isAdmin} onRetry={rights.retry} />
          {adminNotice ? (
            <Message
              variant="danger"
              title={intl.formatMessage({ id: 'profile.page.adminDeleteTitle' })}
              body={intl.formatMessage({ id: 'profile.page.adminDeleteBody' })}
              details="Code: administrator_self_delete"
            />
          ) : null}
          <DeleteAccountCard
            api={api}
            isForbidden={profile.isAdmin}
            onAdministratorRefused={() => {
              setAdminNotice(true);
              reread();
              rights.retry();
            }}
            onReread={reread}
          />
        </div>
      </>
    );
  }

  return (
    <>
      <PageHeader title={intl.formatMessage({ id: 'profile.page.title' })} />
      <div className={styles.page}>{content}</div>
    </>
  );
}
