import { useEffect, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { useParams } from 'react-router';
import { callApi, callWithApi, type Speaker } from '../../api';
import { UUID_PATTERN } from '../../api/ids';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  BackLink,
  ErrorAlert,
  SectionPane,
  SettingRows,
  SpeakerCabinet,
  useCameFrom,
  useToast,
  type BackLinkProps,
} from '../../components';
import { isMissingError } from '../../errors';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { usePageTitle } from '../../hooks/usePageTitle';
import { readPlayMemory } from '../playback/playMemory';
import { usePlaySheet } from '../playback/PlaySheet';
import { SpeakerSessionVolume } from '../playback/SpeakerSessionVolume';
import { formatIsoDateTime } from '../shared/format';
import { MissingItemState } from '../shared/MissingItemState';
import { PlaceHero } from '../shared/PlaceHero';
import { PlaceHeroLoading } from '../shared/PlaceHeroLoading';
import { usePlaceState, type HomePlace } from '../shared/usePlaceState';
import { SavedVolumeRow } from './SavedVolumeRow';
import styles from './SpeakerDetail.module.css';
import { useSpeakerHue } from './useSpeakerHue';
import { SpeakerConnectionRow } from './SpeakerConnectionRow';
import { SpeakerEditDialog } from './SpeakerEditDialog';
import { SpeakerLogPane } from './SpeakerLogPane';
import { SpeakerOutputRow } from './SpeakerOutputRow';
import { SpeakerRemoveDialog } from './SpeakerRemove';
import { SpeakerRoomDialog, SpeakerRoomRow, useSpeakerRooms } from './SpeakerRoom';

/** A speaker as a place of its own: itself is its only member. */
function speakerPlace(speaker: Speaker): HomePlace {
  const { id, name, description, playback, rights, online } = speaker;
  return { kind: 'speaker', id, name, description, members: [{ id, name, online }], playback, rights };
}

/**
 * "Offline" for everybody; an administrator also gets when it was last heard from (FR-SPKR-001: the server sends the
 * heartbeat to administrators only). Shown in the hero while the speaker is off.
 */
function OfflineLine({ speaker }: { readonly speaker: Speaker }) {
  const intl = useIntl();
  const { lastHeartbeatAt } = speaker;
  return (
    <p className={styles.offlineLine}>
      {lastHeartbeatAt === undefined
        ? intl.formatMessage({ id: 'speakers.list.offline' })
        : lastHeartbeatAt === null
          ? intl.formatMessage({ id: 'speakers.list.offlineNever' })
          : intl.formatMessage({ id: 'speakers.list.offlineSince' }, { time: formatIsoDateTime(intl, lastHeartbeatAt) })}
    </p>
  );
}

/**
 * The level of this speaker in a playback that is not its own (a room's or a speaker group's): the hero of a
 * speaker that plays by itself holds its level, so only this case needs the card (PB-20, CV-9).
 */
function SessionLevel({ speaker, onSaved, onRefresh }: { readonly speaker: Speaker; readonly onSaved: (speaker: Speaker) => void; readonly onRefresh: () => void }) {
  const state = usePlaceState(speakerPlace(speaker));
  return state.kind === 'own' ? null : <SpeakerSessionVolume speaker={speaker} onSaved={onSaved} onRefresh={onRefresh} />;
}

/**
 * /speakers/:speakerId (CD3 SK-9 to SK-15, E1 to E5, E15, E17). The hero with the cabinet plays and controls the
 * speaker; the settings pane holds Room, Output, the volume at the start and, for administrators, the connection
 * check; the log pane (last 20 lines) is for administrators. Controls follow `speaker.rights.manage`, the log and
 * the check follow `me.isAdmin`. Remove speaker is in the edit dialog.
 */
export function SpeakerDetailPage({ isBesideList = false }: { readonly isBesideList?: boolean }) {
  const { speakerId } = useParams<{ speakerId: string }>();
  if (!speakerId || !UUID_PATTERN.test(speakerId)) {
    return <MissingSpeaker />;
  }
  // The key drops all state (an open dialog, a slider in use) when the ID changes (M9).
  return <SpeakerDetail key={speakerId} speakerId={speakerId} isBesideList={isBesideList} />;
}

export function MissingSpeaker() {
  const intl = useIntl();
  usePageTitle(intl.formatMessage({ id: 'speakers.detail.notFoundTitle' }));
  return (
    <MissingItemState
      listHref="/speakers"
      listLabel={intl.formatMessage({ id: 'speakers.detail.goToList' })}
    />
  );
}

function SpeakerDetail({ speakerId, isBesideList }: { readonly speakerId: string; readonly isBesideList: boolean }) {
  const { api, me } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const [isEditing, setIsEditing] = useState(false);
  const [isRemoving, setIsRemoving] = useState(false);
  const [isChangingRoom, setIsChangingRoom] = useState(false);
  const roomButtonRef = useRef<HTMLButtonElement>(null);
  const speakerRooms = useSpeakerRooms();
  const { openPlaySheet, playSheet } = usePlaySheet();
  const [gone, setGone] = useState(false);
  const [announcement, setAnnouncement] = useState('');
  const editButtonRef = useRef<HTMLButtonElement>(null);
  const previous = useRef<Speaker | null>(null);

  const resource = useResource<Speaker>(async (signal) => {
    return callWithApi(api, (client) =>
      callApi(() =>
        client.client.GET('/speakers/{speakerId}', { params: { path: { speakerId } }, signal }),
      ),
    );
  });
  const { state } = resource;
  const speaker = state.status === 'ready' ? state.data : null;
  const hue = useSpeakerHue(speaker);
  // The way back names the room only for somebody who came from it.
  const room = speaker?.roomAssignment.state === 'assigned' ? speaker.roomAssignment.room : null;
  const cameFromRoom = useCameFrom(`/speakers/${speakerId}`, room && `/rooms/${room.id}`);
  // Beside the list there is no way back to it (SK-32).
  const back: BackLinkProps | null = room && cameFromRoom
    ? { to: `/rooms/${room.id}`, label: room.name }
    : isBesideList
      ? null
      : { to: '/speakers', label: intl.formatMessage({ id: 'speakers.list.title' }) };

  // Live updates (CD3 routing rows): speaker, playbackSession, the room it is in and rights (the
  // Use and Manage rights change what the read returns); resync is part of every registered read.
  // A 404 on a re-read is "Page not found" in place.
  const live = useLiveRead({
    resourceTypes: ['speaker', 'playbackSession', 'room', 'rights'],
    match: (event) => {
      if (event.resourceType === 'speaker') {
        return event.resourceId === undefined || event.resourceId === speakerId;
      }
      if (event.resourceType === 'room') {
        const room = speaker?.roomAssignment;
        return (
          event.resourceId === undefined ||
          room?.state !== 'assigned' ||
          room.room.id === event.resourceId
        );
      }
      return true;
    },
    read: resource.refresh,
    onNotFound: () => setGone(true),
  });

  const notFound =
    gone ||
    (state.status === 'error' && isMissingError(state.error));

  usePageTitle(
    notFound
      ? intl.formatMessage({ id: 'speakers.detail.notFoundTitle' })
      : speaker
        ? intl.formatMessage({ id: 'speakers.detail.docTitle' }, { name: speaker.name })
        : intl.formatMessage({ id: 'speakers.detail.listDocTitle' }),
  );

  // N3: a change of the item's own primary state is announced once, politely.
  const online = speaker?.online;
  const playbackState = speaker?.playback.state;
  const name = speaker?.name;
  useEffect(() => {
    const before = previous.current;
    if (speaker && before) {
      if (before.online !== speaker.online) {
        setAnnouncement(
          intl.formatMessage(
            { id: speaker.online ? 'speakers.detail.nowOnline' : 'speakers.detail.nowOffline' },
            { name: speaker.name },
          ),
        );
      } else if (before.playback.state !== 'idle' && speaker.playback.state === 'idle') {
        setAnnouncement(intl.formatMessage({ id: 'speakers.detail.playbackEnded' }));
      }
    }
    previous.current = speaker;
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only the primary state matters
  }, [online, playbackState, name]);

  const { focusAfterClose, focusSoon } = useFocusHelpers();

  // The dialog stays mounted at one position, so it survives the page turning into "Page not found".
  const dialog = speaker ? (
    <SpeakerEditDialog
      speaker={speaker}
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
            { id: changed.name ? 'speakers.detail.renamed' : 'speakers.detail.saved' },
            { name: saved.name },
          ),
        });
        focusSoon(() => editButtonRef.current);
      }}
      onGone={() => setGone(true)}
      onRemove={() => {
        setIsEditing(false);
        setIsRemoving(true);
      }}
    />
  ) : null;
  const roomDialog = speaker ? (
    <SpeakerRoomDialog
      speaker={speaker}
      rooms={speakerRooms.rooms}
      isOpen={isChangingRoom}
      isGone={notFound}
      onClose={() => {
        setIsChangingRoom(false);
        focusAfterClose(roomButtonRef, notFound);
      }}
      onSaved={(saved, toast) => {
        resource.setData(saved);
        setIsChangingRoom(false);
        addToast({ variant: 'success', title: toast });
        focusSoon(() => roomButtonRef.current);
      }}
      onGone={() => setGone(true)}
      onReload={() => {
        void resource.refresh();
        void speakerRooms.refresh();
      }}
    />
  ) : null;
  const removeDialog = speaker ? (
    <SpeakerRemoveDialog
      speaker={speaker}
      isOpen={isRemoving}
      isGone={notFound}
      onClose={() => {
        setIsRemoving(false);
        focusAfterClose(editButtonRef, notFound);
      }}
      onGone={() => setGone(true)}
      onReload={() => {
        void resource.refresh();
      }}
    />
  ) : null;

  if (notFound) {
    return (
      <>
        <MissingSpeaker />
        {dialog}
        {roomDialog}
        {removeDialog}
        {playSheet}
      </>
    );
  }

  if (!speaker || !me) {
    return (
      <div className={styles.page}>
        {back ? <BackLink {...back} /> : null}
        <PlaceHeroLoading
          title={intl.formatMessage({ id: 'speakers.detail.fallbackTitle' })}
          error={state.status === 'error' ? state.error : null}
          statusText={intl.formatMessage({ id: 'speakers.detail.loadingStatus' })}
          slowMessage={intl.formatMessage({ id: 'speakers.detail.slowLoad' })}
          onRetry={resource.retry}
        />
      </div>
    );
  }

  const canManage = speaker.rights.manage;
  return (
    <>
      <div className={styles.page}>
        {back ? <BackLink {...back} /> : null}
        {live.failure ? <ErrorAlert error={live.failure} onRetry={live.retry} /> : null}
        <PlaceHero
          place={speakerPlace(speaker)}
          art={<SpeakerCabinet size="lg" hue={hue} className={styles.cabinet} />}
          lastPlayed={readPlayMemory(me.id, { kind: 'speaker', id: speaker.id })}
          onPlay={openPlaySheet}
          onEdit={canManage ? () => setIsEditing(true) : undefined}
          editRef={editButtonRef}
        >
          {speaker.online ? null : <OfflineLine speaker={speaker} />}
        </PlaceHero>
        {/* Right under the hero and never folded: it is about who this speaker is. */}
        {speaker.identityConflict ? (
          <Alert
            variant="warning"
            title={intl.formatMessage({ id: 'speakers.detail.identityConflict.title' })}
            body={intl.formatMessage(
              { id: 'speakers.detail.identityConflict.body' },
              {
                time: formatIsoDateTime(intl, speaker.identityConflict.at),
                address: speaker.identityConflict.address,
              },
            )}
          />
        ) : null}
        <div className={styles.panes}>
          <div className={styles.column}>
            <SectionPane aria-label={intl.formatMessage({ id: 'speakers.settings.label' }, { name: speaker.name })}>
              <SettingRows label={intl.formatMessage({ id: 'speakers.settings.label' }, { name: speaker.name })}>
                <SpeakerRoomRow
                  speaker={speaker}
                  rooms={speakerRooms.rooms}
                  onOpen={() => setIsChangingRoom(true)}
                  opensRef={roomButtonRef}
                />
                <SpeakerOutputRow
                  speaker={speaker}
                  onGone={() => setGone(true)}
                  onReload={() => void resource.refresh()}
                />
                <SavedVolumeRow
                  speaker={speaker}
                  onSaved={resource.setData}
                  onGone={() => setGone(true)}
                  onReload={() => void resource.refresh()}
                />
                {me.isAdmin ? (
                  <SpeakerConnectionRow
                    speakerId={speaker.id}
                    speakerName={speaker.name}
                    heartbeat={speaker.online ? speaker.lastHeartbeatAt : undefined}
                  />
                ) : null}
              </SettingRows>
            </SectionPane>
            <SessionLevel speaker={speaker} onSaved={resource.setData} onRefresh={() => void resource.refresh()} />
          </div>
          {me.isAdmin ? <SpeakerLogPane speakerId={speaker.id} speakerName={speaker.name} /> : null}
        </div>
        <p role="status" className={styles.srOnly}>
          {announcement}
        </p>
      </div>
      {dialog}
      {roomDialog}
      {removeDialog}
      {playSheet}
    </>
  );
}
