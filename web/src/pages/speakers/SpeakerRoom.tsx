import { useEffect, useId, useRef, useState, type Ref } from 'react';
import { Label, Radio, RadioGroup } from 'react-aria-components';
import { useIntl, type IntlShape } from 'react-intl';
import { callApi, noClient, type Room, type Speaker } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, EntityIcon, SettingRow, SkeletonBlock } from '../../components';
import { CircleDashedIcon } from '../../icons';
import { catalogueMessage, catalogueRecovery, type NormalizedApiError } from '../../errors';
import { errorTextFor } from '../shared/errorText';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './SpeakerDetail.module.css';

const NO_ROOM = '__none__';

/**
 * The speaker's rooms for the Change room choices (RA-1), with their own loading state: the page
 * shows at once, the button appears when listRooms answers. A failed read leaves the text only.
 */
export function useSpeakerRooms() {
  const { api } = useSession();
  const resource = useResource<readonly Room[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/rooms', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  useLiveRead({ resourceTypes: ['room', 'rights'], read: resource.refresh });
  return {
    rooms: resource.state.status === 'ready' ? resource.state.data : null,
    refresh: resource.refresh,
  };
}

function currentRoomId(speaker: Speaker): string {
  return speaker.roomAssignment.state === 'assigned' ? speaker.roomAssignment.room.id : NO_ROOM;
}

function isPlaying(room: Room): boolean {
  return room.playback.state !== 'idle' && room.playback.origin?.id === room.id;
}

/** RA-1: the compound rule. Never a disabled control in place of a missing right. */
export function canChangeRoom(speaker: Speaker, rooms: readonly Room[] | null): boolean {
  if (!speaker.rights.manage || rooms === null) {
    return false;
  }
  const assignment = speaker.roomAssignment;
  if (assignment.state === 'hidden') {
    return false;
  }
  if (assignment.state === 'assigned') {
    const current = rooms.find((room) => room.id === assignment.room.id);
    return current !== undefined && current.rights.manage;
  }
  return rooms.some((room) => room.rights.manage);
}

/** The row "Room" (RA-1, SK-3): it opens the dialog that moves the speaker; a hidden room shows no row. */
export function SpeakerRoomRow({
  speaker,
  rooms,
  onOpen,
  opensRef,
}: {
  readonly speaker: Speaker;
  readonly rooms: readonly Room[] | null;
  readonly onOpen: () => void;
  readonly opensRef: Ref<HTMLButtonElement>;
}) {
  const intl = useIntl();
  const assignment = speaker.roomAssignment;
  if (assignment.state === 'hidden') {
    return null;
  }
  const title = intl.formatMessage({ id: 'speakers.room.label' });
  const text =
    assignment.state === 'assigned' ? assignment.room.name : intl.formatMessage({ id: 'speakers.list.noRoom' });
  if (canChangeRoom(speaker, rooms)) {
    return <SettingRow title={title} note={text} onPress={onOpen} opensRef={opensRef} />;
  }
  const isLoading = rooms === null && speaker.rights.manage;
  return (
    <SettingRow
      title={title}
      note={text}
      end={
        isLoading ? (
          <>
            <SkeletonBlock variant="button" />
            <span role="status" className={vhStyles.visuallyHidden}>
              {intl.formatMessage({ id: 'speakers.room.loading' })}
            </span>
          </>
        ) : undefined
      }
    />
  );
}

function effectText(
  intl: IntlShape,
  speaker: Speaker,
  rooms: readonly Room[],
  selected: string,
): string {
  const old = speaker.roomAssignment.state === 'assigned' ? speaker.roomAssignment.room : null;
  const target = rooms.find((room) => room.id === selected);
  const planCleared =
    old !== null && selected !== old.id && rooms.find((room) => room.id === old.id)?.hasPlan === true;
  const speakerName = speaker.name;
  if (selected === (old?.id ?? NO_ROOM)) {
    return old
      ? intl.formatMessage(
          { id: 'speakers.room.effectStays' },
          { speaker: speakerName, room: old.name },
        )
      : intl.formatMessage({ id: 'speakers.room.hasNone' }, { name: speakerName });
  }
  if (selected === NO_ROOM) {
    return intl.formatMessage(
      { id: planCleared ? 'speakers.room.effectNoneCleared' : 'speakers.room.effectNone' },
      { speaker: speakerName, room: old?.name ?? '' },
    );
  }
  const name = target?.name ?? intl.formatMessage({ id: 'speakers.room.chosenRoom' });
  if (old) {
    return intl.formatMessage(
      { id: planCleared ? 'speakers.room.effectMoveCleared' : 'speakers.room.effectMove' },
      { speaker: speakerName, old: old.name, room: name },
    );
  }
  return intl.formatMessage(
    { id: 'speakers.room.effectJoin' },
    { speaker: speakerName, room: name },
  );
}

export interface SpeakerRoomDialogProps {
  readonly speaker: Speaker;
  readonly rooms: readonly Room[] | null;
  readonly isOpen: boolean;
  /** The speaker is gone (404): the dialog stays with a not-found alert and "Close" (E5). */
  readonly isGone: boolean;
  readonly onClose: () => void;
  /** The server-confirmed speaker, with the toast text. */
  readonly onSaved: (speaker: Speaker, toast: string) => void;
  readonly onGone: () => void;
  /** Re-read the speaker and the room list (E4, E6, E9). */
  readonly onReload: () => void;
}

/** "Room of <speaker>" (CD4 RA-2 to RA-4): updateSpeaker with `roomId` only. */
export function SpeakerRoomDialog({
  speaker,
  rooms,
  isOpen,
  isGone,
  onClose,
  onSaved,
  onGone,
  onReload,
}: SpeakerRoomDialogProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const [selected, setSelected] = useState(currentRoomId(speaker));
  // The assignment when the dialog opened: "unchanged" compares with it, not the live speaker (RA-3).
  const [openedRoomId, setOpenedRoomId] = useState(currentRoomId(speaker));
  const [formError, setFormError] = useState<string | null>(null);
  const [details, setDetails] = useState<string | undefined>(undefined);
  const [isSaving, setIsSaving] = useState(false);
  const wasOpen = useRef(false);
  const latest = useRef(speaker);
  useEffect(() => {
    latest.current = speaker;
  });

  // Prefill when the dialog opens, from the speaker as shown at that moment; never afterwards.
  useEffect(() => {
    if (isOpen && !wasOpen.current) {
      setSelected(currentRoomId(latest.current));
      setOpenedRoomId(currentRoomId(latest.current));
      setFormError(null);
      setDetails(undefined);
    }
    wasOpen.current = isOpen;
  }, [isOpen]);

  const list = rooms ?? [];
  const current = speaker.roomAssignment.state === 'assigned' ? speaker.roomAssignment.room : null;
  const currentRoom = current ? list.find((room) => room.id === current.id) : undefined;
  const currentPlaying = currentRoom !== undefined && isPlaying(currentRoom);
  const playingTargets = list.filter(
    (room) => room.rights.manage && room.id !== current?.id && isPlaying(room),
  );
  // Rooms that play are listed disabled and named in the help line (RA-2). "No room" comes last.
  const options = [
    ...list
      .filter((room) => room.rights.manage)
      .map((room) => ({
        id: room.id,
        label: room.name,
        room,
        isDisabled: room.id !== current?.id && isPlaying(room),
      })),
    { id: NO_ROOM, label: intl.formatMessage({ id: 'speakers.list.noRoom' }), room: null, isDisabled: false },
  ];
  const helpId = useId();
  const helpText =
    currentPlaying && current
      ? intl.formatMessage({ id: 'speakers.room.currentPlaying' }, { name: current.name })
      : playingTargets.length > 0
        ? intl.formatMessage(
            { id: 'speakers.room.targetsPlaying' },
            {
              count: playingTargets.length,
              names: intl.formatList(
                playingTargets.map((room) => room.name),
                { type: 'conjunction' },
              ),
            },
          )
        : undefined;
  const offered = options.some((option) => option.id === selected);

  const stillAllowed = canChangeRoom(speaker, rooms);
  const blockedAlert = isGone
    ? { title: catalogueMessage(intl, 'not_found') }
    : !stillAllowed
      ? {
          title: catalogueMessage(intl, 'forbidden'),
          body: catalogueRecovery(intl, 'forbidden') ?? undefined,
        }
      : null;

  function refusal(error: NormalizedApiError): string {
    if (error.code === 'forbidden') {
      return intl.formatMessage({ id: 'speakers.room.forbidden' });
    }
    if (error.code === 'validation_failed') {
      return intl.formatMessage({ id: 'speakers.room.roomGone' });
    }
    if (error.code === 'target_playing') {
      const target = list.find((room) => room.id === selected);
      const playing = [currentRoom, target].find((room) => room !== undefined && isPlaying(room));
      return playing
        ? intl.formatMessage({ id: 'speakers.room.targetPlaying' }, { name: playing.name })
        : intl.formatMessage({ id: 'speakers.room.targetPlayingGeneric' });
    }
    return errorTextFor(intl, error);
  }

  async function save() {
    if (!api || isSaving) {
      return;
    }
    if (selected === openedRoomId) {
      onClose();
      return;
    }
    setFormError(null);
    setIsSaving(true);
    const result = await callApi(() =>
      api.client.PATCH('/speakers/{speakerId}', {
        params: { path: { speakerId: speaker.id } },
        body: { roomId: selected === NO_ROOM ? null : selected },
      }),
    );
    setIsSaving(false);
    if (result.ok) {
      const saved = result.data;
      onSaved(
        saved,
        saved.roomAssignment.state === 'assigned'
          ? intl.formatMessage(
              { id: 'speakers.room.moved' },
              { name: saved.name, room: saved.roomAssignment.room.name },
            )
          : intl.formatMessage({ id: 'speakers.room.hasNone' }, { name: saved.name }),
      );
      return;
    }
    const { error } = result;
    if (error.code === 'not_found') {
      onGone();
      return;
    }
    setFormError(refusal(error));
    setDetails(error.detailsText ?? undefined);
    if (error.code === 'forbidden') {
      void refreshMe();
      onReload();
    } else if (error.code === 'validation_failed') {
      // E9: the select shows the fresh list; the vanished room is no longer selected.
      setSelected(currentRoomId(speaker));
      onReload();
    } else if (error.code === 'target_playing') {
      onReload();
    }
  }

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'speakers.room.dialogTitle' }, { name: speaker.name })}
      description={intl.formatMessage({ id: 'speakers.room.dialogDescription' })}
      confirmLabel={intl.formatMessage({
        id: isSaving ? 'speakers.room.saving' : 'common.action.save',
      })}
      cancelLabel={intl.formatMessage({
        id: isGone || blockedAlert || currentPlaying ? 'common.action.close' : 'common.action.cancel',
      })}
      confirmVariant="primary"
      isConfirming={isSaving}
      isConfirmDisabled={currentPlaying}
      blockedAlert={blockedAlert}
      error={formError ? { message: formError, details } : null}
      onConfirm={() => void save()}
      onCancel={onClose}
    >
      <div className={styles.fields}>
        <RadioGroup
          className={styles.roomTiles}
          value={offered ? selected : null}
          onChange={setSelected}
          isDisabled={isSaving || currentPlaying}
          {...(helpText ? { 'aria-describedby': helpId } : {})}
        >
          <Label className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: 'speakers.room.label' })}</Label>
          {options.map((option) => (
            <Radio key={option.id} value={option.id} isDisabled={option.isDisabled ?? false} className={styles.roomTile!}>
              {option.room ? (
                <EntityIcon kind="room" entity={option.room} size="sm" />
              ) : (
                <CircleDashedIcon size="sm" />
              )}
              <span>{option.label}</span>
            </Radio>
          ))}
        </RadioGroup>
        {helpText ? (
          <p id={helpId} className={styles.roomHelp}>
            {helpText}
          </p>
        ) : null}
        {offered && !currentPlaying ? (
          <p role="status" className={styles.effect}>
            {effectText(intl, speaker, list, selected)}
          </p>
        ) : null}
      </div>
    </ConfirmDialog>
  );
}
