import { useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { useParams } from 'react-router';
import { callApi, callWithApi, type SpeakerGroup } from '../../api';
import { UUID_PATTERN } from '../../api/ids';
import { useSession } from '../../session/SessionContext';
import { BackLink, ErrorAlert, useToast } from '../../components';
import { isMissingError } from '../../errors';
import { MembersSection } from '../shared/MembersSection';
import { MissingItemState } from '../shared/MissingItemState';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { usePageTitle } from '../../hooks/usePageTitle';
import { readPlayMemory } from '../playback/playMemory';
import { usePlaySheet } from '../playback/PlaySheet';
import { PlaceHero } from '../shared/PlaceHero';
import { PlaceHeroLoading } from '../shared/PlaceHeroLoading';
import { SpeakerGroupDeleteDialog } from './SpeakerGroupDelete';
import { SpeakerGroupEditDialog } from './SpeakerGroupEditDialog';
import { saveSpeakerGroupMembers } from './speakerGroupMembers';
import styles from './SpeakerGroups.module.css';

/**
 * /speaker-groups/:speakerGroupId (CD4 SG-5 to SG-9): the room's page without the way to the house. Controls
 * follow `rights.manage`; Delete is in Edit details.
 */
export function SpeakerGroupDetailPage() {
  const { speakerGroupId } = useParams<{ speakerGroupId: string }>();
  if (!speakerGroupId || !UUID_PATTERN.test(speakerGroupId)) {
    return <MissingSpeakerGroup />;
  }
  // The key drops all state (an open dialog) when the ID changes.
  return <SpeakerGroupDetail key={speakerGroupId} speakerGroupId={speakerGroupId} />;
}

function MissingSpeakerGroup() {
  const intl = useIntl();
  usePageTitle(intl.formatMessage({ id: 'speakerGroups.detail.notFoundTitle' }));
  return (
    <MissingItemState
      listHref="/rooms"
      listLabel={intl.formatMessage({ id: 'rooms.detail.goToRooms' })}
    />
  );
}

function SpeakerGroupDetail({ speakerGroupId }: { readonly speakerGroupId: string }) {
  const { api, me } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const [isEditing, setIsEditing] = useState(false);
  const [isDeleting, setIsDeleting] = useState(false);
  const [gone, setGone] = useState(false);
  const { openPlaySheet, playSheet } = usePlaySheet();
  const editButtonRef = useRef<HTMLButtonElement>(null);

  const resource = useResource<SpeakerGroup>(async (signal) => {
    return callWithApi(api, (client) =>
      callApi(() =>
        client.client.GET('/speaker-groups/{speakerGroupId}', {
          params: { path: { speakerGroupId } },
          signal,
        }),
      ),
    );
  });
  const { state } = resource;
  const group = state.status === 'ready' ? state.data : null;

  // Live updates (CD4 routing rows): speakerGroup of this id, any speaker (a member's state),
  // playbackSession. A rights event is registered explicitly; resync is part of every read. A 404 on a re-read is
  // "Page not found" in place.
  const live = useLiveRead({
    resourceTypes: ['speakerGroup', 'speaker', 'playbackSession', 'rights'],
    match: (event) =>
      event.resourceType !== 'speakerGroup' ||
      event.resourceId === undefined ||
      event.resourceId === speakerGroupId,
    read: resource.refresh,
    onNotFound: () => setGone(true),
  });

  const notFound =
    gone ||
    (state.status === 'error' && isMissingError(state.error));

  usePageTitle(
    notFound
      ? intl.formatMessage({ id: 'speakerGroups.detail.notFoundTitle' })
      : group
        ? intl.formatMessage({ id: 'speakerGroups.detail.docTitle' }, { name: group.name })
        : intl.formatMessage({ id: 'speakerGroups.detail.listDocTitle' }),
  );

  const { focusAfterClose, focusSoon } = useFocusHelpers();

  // The dialogs stay mounted at one position, so they survive the page turning into "Page not found".
  const editDialog = group ? (
    <SpeakerGroupEditDialog
      group={group}
      isOpen={isEditing}
      isGone={notFound}
      onClose={() => {
        setIsEditing(false);
        focusAfterClose(editButtonRef, notFound);
      }}
      onSaved={(saved, changed) => {
        resource.setData(saved);
        setIsEditing(false);
        addToast({
          variant: 'success',
          title: intl.formatMessage(
            { id: changed.name ? 'speakerGroups.detail.renamed' : 'speakerGroups.detail.detailsSaved' },
            { name: saved.name },
          ),
        });
        focusSoon(() => editButtonRef.current);
      }}
      onGone={() => setGone(true)}
      onReload={() => void resource.refresh()}
      onDelete={() => {
        setIsEditing(false);
        setIsDeleting(true);
      }}
    />
  ) : null;
  const deleteDialog = group ? (
    <SpeakerGroupDeleteDialog
      group={group}
      isOpen={isDeleting}
      isGone={notFound}
      onClose={() => {
        setIsDeleting(false);
        focusAfterClose(editButtonRef, notFound);
      }}
      onGone={() => setGone(true)}
      onReload={resource.refresh}
    />
  ) : null;

  if (notFound) {
    return (
      <>
        <MissingSpeakerGroup />
        {editDialog}
        {deleteDialog}
        {playSheet}
      </>
    );
  }

  const back = <BackLink to="/rooms" label={intl.formatMessage({ id: 'shell.nav.rooms' })} />;
  if (!group || !me) {
    return (
      <div className={styles.page}>
        {back}
        <PlaceHeroLoading
          title={intl.formatMessage({ id: 'speakerGroups.detail.kicker' })}
          error={state.status === 'error' ? state.error : null}
          statusText={intl.formatMessage({ id: 'speakerGroups.detail.loadingStatus' })}
          slowMessage={intl.formatMessage({ id: 'speakerGroups.detail.slowLoad' })}
          onRetry={resource.retry}
        />
      </div>
    );
  }

  const canManage = group.rights.manage;
  return (
    <>
      <div className={styles.page}>
        {back}
        {live.failure ? <ErrorAlert error={live.failure} onRetry={live.retry} /> : null}
        <PlaceHero
          place={{ ...group, kind: 'speakerGroup' }}
          lastPlayed={readPlayMemory(me.id, { kind: 'speakerGroup', id: group.id })}
          onPlay={openPlaySheet}
          onEdit={canManage ? () => setIsEditing(true) : undefined}
          editRef={editButtonRef}
        />
        <div className={styles.panes}>
          <MembersSection
            variant="speakerGroup"
            item={group}
            canManage={canManage}
            save={(change) => saveSpeakerGroupMembers(api, speakerGroupId, change)}
            onSaved={resource.setData}
            reloadItem={resource.refresh}
            onGone={() => setGone(true)}
          />
        </div>
      </div>
      {editDialog}
      {deleteDialog}
      {playSheet}
    </>
  );
}
