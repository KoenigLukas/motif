import { useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { useParams } from 'react-router';
import { callApi, callWithApi, type Room } from '../../api';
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
import { RoomDeleteDialog } from './RoomDelete';
import styles from './RoomDetail.module.css';
import { RoomEditDialog } from './RoomEditDialog';
import { saveRoomMembers } from './roomMembers';
import { RoomPlanPreviewPane } from './RoomPlanPreviewPane';

/**
 * /rooms/:roomId (CD4 RM-6 to RM-12, E1 to E5, E10, E13). Controls follow `room.rights.manage`.
 * The hero (PlaceHero) plays and controls the room, the members section (C4.7, MB-1 to MB-7) is the
 * shared one, and the floor plan beside it opens the room plan (RM-13). Delete is in Edit details.
 */
export function RoomDetailPage() {
  const { roomId } = useParams<{ roomId: string }>();
  if (!roomId || !UUID_PATTERN.test(roomId)) {
    return <MissingRoom />;
  }
  // The key drops all state (an open dialog) when the ID changes (M9).
  return <RoomDetail key={roomId} roomId={roomId} />;
}

function MissingRoom() {
  const intl = useIntl();
  usePageTitle(intl.formatMessage({ id: 'rooms.detail.titleNotFound' }));
  return <MissingItemState listHref="/rooms" listLabel={intl.formatMessage({ id: 'rooms.detail.goToRooms' })} />;
}

function RoomDetail({ roomId }: { readonly roomId: string }) {
  const { api, me } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const [isEditing, setIsEditing] = useState(false);
  const [isDeleting, setIsDeleting] = useState(false);
  const [gone, setGone] = useState(false);
  const { openPlaySheet, playSheet } = usePlaySheet();
  const editButtonRef = useRef<HTMLButtonElement>(null);

  const resource = useResource<Room>(async (signal) => {
    return callWithApi(api, (client) =>
      callApi(() =>
        client.client.GET('/rooms/{roomId}', { params: { path: { roomId } }, signal }),
      ),
    );
  });
  const { state } = resource;
  const room = state.status === 'ready' ? state.data : null;

  // Live updates (CD4 routing rows): room of this id and its plan (`hasPlan`; the pane reads the plan itself),
  // any speaker (a member's state, or a speaker that joined or left, which sends no room event), playbackSession. A rights event is registered explicitly (FR-APP-003); resync
  // is part of every read. A 404 on a re-read is "Page not found" in place.
  const live = useLiveRead({
    resourceTypes: ['room', 'roomPlan', 'speaker', 'playbackSession', 'rights'],
    match: (event) =>
      (event.resourceType !== 'room' && event.resourceType !== 'roomPlan') ||
      event.resourceId === undefined ||
      event.resourceId === roomId,
    read: resource.refresh,
    onNotFound: () => setGone(true),
  });

  const notFound =
    gone ||
    (state.status === 'error' && isMissingError(state.error));

  usePageTitle(
    notFound
      ? intl.formatMessage({ id: 'rooms.detail.titleNotFound' })
      : room
        ? intl.formatMessage({ id: 'rooms.detail.documentTitle' }, { name: room.name })
        : intl.formatMessage({ id: 'rooms.detail.titleLoading' }),
  );

  const { focusAfterClose, focusSoon } = useFocusHelpers();

  // The dialogs stay mounted at one position, so they survive the page turning into "Page not found".
  const editDialog = room ? (
    <RoomEditDialog
      room={room}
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
            { id: changed.name ? 'rooms.detail.renamed' : 'rooms.detail.detailsSaved' },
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
  const deleteDialog = room ? (
    <RoomDeleteDialog
      room={room}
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
        <MissingRoom />
        {editDialog}
        {deleteDialog}
        {playSheet}
      </>
    );
  }

  const back = <BackLink to="/rooms" label={intl.formatMessage({ id: 'shell.nav.rooms' })} />;
  if (!room || !me) {
    return (
      <div className={styles.page}>
        {back}
        <PlaceHeroLoading
          title={intl.formatMessage({ id: 'rooms.detail.kicker' })}
          error={state.status === 'error' ? state.error : null}
          statusText={intl.formatMessage({ id: 'rooms.detail.loading' })}
          slowMessage={intl.formatMessage({ id: 'rooms.detail.slowLoading' })}
          onRetry={resource.retry}
        />
      </div>
    );
  }

  const canManage = room.rights.manage;
  return (
    <>
      <div className={styles.page}>
        {back}
        {live.failure ? <ErrorAlert error={live.failure} onRetry={live.retry} /> : null}
        <PlaceHero
          place={{ ...room, kind: 'room' }}
          lastPlayed={readPlayMemory(me.id, { kind: 'room', id: room.id })}
          onPlay={openPlaySheet}
          onEdit={canManage ? () => setIsEditing(true) : undefined}
          editRef={editButtonRef}
        />
        <div className={styles.panes}>
          <MembersSection
            variant="room"
            item={room}
            canManage={canManage}
            save={(change) => saveRoomMembers(api, roomId, change)}
            onSaved={resource.setData}
            reloadItem={resource.refresh}
            onGone={() => setGone(true)}
          />
          <RoomPlanPreviewPane key={String(room.hasPlan)} room={room} />
        </div>
      </div>
      {editDialog}
      {deleteDialog}
      {playSheet}
    </>
  );
}
