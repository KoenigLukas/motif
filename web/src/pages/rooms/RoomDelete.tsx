import { useEffect, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { useNavigate } from 'react-router';
import { callApi, type ApiResult, type Room, type Schemas, type StopResult } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, useToast } from '../../components';
import { catalogueMessage, catalogueRecovery } from '../../errors';
import { errorTextFor } from '../shared/errorText';
import type { RefreshResult } from '../../hooks/useResource';
import { useFocusOnNextPage } from './RoomEditDelete';
import { placeNames, roomNamesOf } from '../libraries/play';
import { joinNames } from '../shared/format';

/**
 * The places a playback runs on besides a room or speaker group that holds the `own` speakers
 * (FR-PLAY-013). Empty for a playback the user cannot see, whose places are never named.
 */
export function usePlacesBeside(
  playback: Room['playback'],
  own: Room['members'],
  isOpen: boolean,
): readonly string[] {
  const { api, sessions } = useSession();
  const [roomNames, setRoomNames] = useState<ReadonlyMap<string, string>>(new Map());
  const session =
    playback.state === 'busy' ? undefined : sessions.find(({ id }) => id === playback.sessionId);
  const others = session?.members.filter(({ speaker }) => !own.some(({ id }) => id === speaker.id)) ?? [];
  const wanted = others.length > 0;

  // A failed read leaves the speakers' own names.
  useEffect(() => {
    if (!isOpen || !api || !wanted) {
      return;
    }
    let cancelled = false;
    void (async () => {
      const list = await callApi(() => api.client.GET('/speakers'));
      if (!cancelled && list.ok) {
        setRoomNames(roomNamesOf(list.data.items));
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [isOpen, api, wanted]);

  return placeNames(others, roomNames);
}

/** The consequence text of RM-10, from the room the screen holds (re-worded by every re-read). */
export function deletionDescription(
  intl: IntlShape,
  room: Room,
  groupName: string | null,
  together: readonly string[] = [],
): string {
  const { name, members, playback } = room;
  const origin = playback.origin;
  const stopsOwn =
    (playback.state === 'starting' || playback.state === 'playing') &&
    origin?.kind === 'room' &&
    origin.id === room.id;
  const parts: string[] = [];
  if (stopsOwn) {
    parts.push(
      together.length > 0
        ? intl.formatMessage(
            { id: 'rooms.delete.playingTogether' },
            { name, places: joinNames(intl, together) },
          )
        : intl.formatMessage({ id: 'rooms.delete.playingStops' }, { name }),
    );
  }
  if (members.length === 0) {
    parts.push(
      intl.formatMessage(
        { id: stopsOwn ? 'rooms.delete.noSpeakersStops' : 'rooms.delete.noSpeakersDeleted' },
        { name },
      ),
    );
    parts.push(intl.formatMessage({ id: 'rooms.delete.accessRemoved' }));
  } else {
    if (!stopsOwn) {
      parts.push(intl.formatMessage({ id: 'rooms.delete.willBeDeleted' }, { name }));
    }
    parts.push(
      intl.formatMessage({ id: 'rooms.delete.speakersNoRoom' }, { count: members.length }),
      intl.formatMessage({ id: 'rooms.delete.speakersStay' }),
      intl.formatMessage({ id: 'rooms.delete.accessRemoved' }),
    );
  }
  if (stopsOwn) {
    for (const member of members) {
      if (!member.online) {
        parts.push(intl.formatMessage({ id: 'rooms.delete.memberOffline' }, { name: member.name }));
      }
    }
  } else if (playback.state !== 'idle') {
    if (playback.state === 'busy' || !origin) {
      parts.push(intl.formatMessage({ id: 'rooms.delete.startedElsewhere' }));
    } else if (origin.kind === 'speakerGroup' && groupName) {
      parts.push(intl.formatMessage({ id: 'rooms.delete.startedOnGroup' }, { groupName }));
    } else if (origin.kind === 'room') {
      parts.push(intl.formatMessage({ id: 'rooms.delete.startedOnRoom' }));
    } else {
      parts.push(intl.formatMessage({ id: 'rooms.delete.startedOnOther' }));
    }
  }
  return parts.join(' ');
}

/** State of the navigation to /rooms after a deletion with an unconfirmed stop (RM-11, rooms.html f10). */
export interface RoomDeletedWarning {
  readonly title: string;
  readonly lines: readonly string[];
}

function roomDeletionOutcome(
  intl: IntlShape,
  room: Room,
  stopped: StopResult | null,
):
  | { kind: 'toast'; title: string }
  | { kind: 'panel'; warning: RoomDeletedWarning } {
  const roomName = { name: room.name };
  if (stopped === null) {
    return { kind: 'toast', title: intl.formatMessage({ id: 'rooms.delete.deleted' }, roomName) };
  }
  const unconfirmed = stopped.members
    .filter((m) => m.result !== 'confirmed')
    .map((m) => room.members.find((s) => s.id === m.speakerId))
    .map((speaker) => ({
      name: speaker?.name ?? intl.formatMessage({ id: 'rooms.delete.aSpeaker' }),
      online: speaker?.online ?? true,
    }));
  if (unconfirmed.length === 0) {
    return { kind: 'toast', title: intl.formatMessage({ id: 'rooms.delete.deletedStopped' }, roomName) };
  }
  return {
    kind: 'panel',
    warning: {
      title: intl.formatMessage({ id: 'rooms.delete.warningTitle' }, roomName),
      lines: unconfirmed.map((speaker) =>
        intl.formatMessage(
          { id: speaker.online ? 'rooms.delete.unconfirmedOnline' : 'rooms.delete.memberOffline' },
          { name: speaker.name },
        ),
      ),
    },
  };
}

export interface RoomDeleteDialogProps {
  readonly room: Room;
  readonly isOpen: boolean;
  /** The room is gone (404): the dialog stays with a not-found alert and "Close" (E5). */
  readonly isGone: boolean;
  readonly onClose: () => void;
  readonly onGone: () => void;
  /** Re-read the room; its result says whether the room still exists. */
  readonly onReload: () => Promise<RefreshResult<Room>>;
  /** Sends the deletion in its turn among other changes of the room. */
  readonly turn?: (write: () => Promise<ApiResult<Schemas['RemovalResult']>>) => Promise<ApiResult<Schemas['RemovalResult']>>;
  /** The page stays: it closes the dialog and shows a warning about a stop that is not confirmed. Without it, Home opens. */
  readonly onDeleted?: (warning: RoomDeletedWarning | null) => void;
}

/**
 * Delete confirmation (CD4 RM-9 to RM-11, E4, E5, E10). The text follows the room's current
 * `playback`, so a live re-read re-words it; the server decides what deletion stops.
 */
export function RoomDeleteDialog({
  room,
  isOpen,
  isGone,
  onClose,
  onGone,
  onReload,
  turn = (write) => write(),
  onDeleted,
}: RoomDeleteDialogProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const navigate = useNavigate();
  const focusOnNextPage = useFocusOnNextPage();
  const [isDeleting, setIsDeleting] = useState(false);
  const [error, setError] = useState<{ message: string; details?: string } | null>(null);
  const [groupName, setGroupName] = useState<{ key: string; name: string } | null>(null);

  const together = usePlacesBeside(room.playback, room.members, isOpen);
  const origin = room.playback.origin;
  const groupKey = origin?.kind === 'speakerGroup' ? origin.id : null;

  // The speaker group's name for the "not stopped" sentence; a failed read only makes the generic
  // words appear.
  useEffect(() => {
    if (!isOpen || !api || groupKey === null) {
      return;
    }
    let cancelled = false;
    void (async () => {
      const found = await callApi(() => api.client.GET('/speaker-groups'));
      if (!cancelled && found.ok) {
        const match = found.data.items.find((item) => item.id === groupKey);
        if (match) {
          setGroupName({ key: groupKey, name: match.name });
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [isOpen, api, groupKey]);

  const blockedAlert = isGone
    ? { title: catalogueMessage(intl, 'not_found') }
    : !room.rights.manage
      ? {
          title: catalogueMessage(intl, 'forbidden'),
          body: catalogueRecovery(intl, 'forbidden') ?? undefined,
        }
      : null;

  const heldRoom = useRef(room);
  useEffect(() => {
    heldRoom.current = room;
  });

  async function remove() {
    if (!api || isDeleting) {
      return;
    }
    // The members as held before the call name the speakers of the result (RM-11).
    const before = heldRoom.current;
    setIsDeleting(true);
    setError(null);
    const result = await turn(() =>
      callApi(() => api.client.DELETE('/rooms/{roomId}', { params: { path: { roomId: room.id } } })),
    );
    if (result.ok) {
      const stopped = result.data.stoppedSession;
      const refused = stopped?.members.filter((m) => m.result === 'refused') ?? [];
      if (refused.length > 0) {
        // Not in a 200 (Q5): claim nothing before the room is read again (E10).
        const again = await onReload();
        if (again.ok) {
          setIsDeleting(false);
          const names = refused.map(
            (m) =>
              before.members.find((s) => s.id === m.speakerId)?.name ??
              intl.formatMessage({ id: 'rooms.delete.aSpeaker' }),
          );
          setError({
            message: intl.formatMessage(
              { id: 'rooms.delete.refused' },
              { name: before.name, names: intl.formatList(names, { type: 'conjunction' }) },
            ),
          });
          return;
        }
      }
      setIsDeleting(false);
      const outcome = roomDeletionOutcome(intl, before, stopped);
      if (outcome.kind === 'toast') addToast({ variant: 'success', title: outcome.title });
      if (onDeleted) {
        onDeleted(outcome.kind === 'panel' ? outcome.warning : null);
        return;
      }
      focusOnNextPage();
      if (outcome.kind === 'toast') {
        void navigate('/rooms');
      } else {
        void navigate('/rooms', { state: { roomDeletedWarning: outcome.warning } });
      }
      return;
    }
    const { error: failure } = result;
    if (failure.code === 'not_found') {
      setIsDeleting(false);
      onGone();
      return;
    }
    // Any other failure leaves the room as it was (NFR-ROOM-001): show only what a re-read returns.
    const again = await onReload();
    setIsDeleting(false);
    if (again.ok === false && again.error.code === 'not_found') {
      onGone();
      return;
    }
    if (failure.code === 'forbidden') {
      void refreshMe();
      setError({ message: errorTextFor(intl, failure), details: failure.detailsText ?? undefined });
      return;
    }
    const stopFailed =
      failure.kind !== 'network' &&
      failure.status >= 500 &&
      again.ok &&
      again.data.playback.state !== 'idle';
    if (stopFailed) {
      setError({
        message: intl.formatMessage({ id: 'rooms.delete.stopFailed' }, { name: before.name }),
        details: failure.detailsText ?? undefined,
      });
      return;
    }
    setError({ message: errorTextFor(intl, failure, before.members), details: failure.detailsText ?? undefined });
  }

  const resolved = groupName && groupName.key === groupKey ? groupName.name : null;

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'rooms.delete.dialogTitle' }, { name: room.name })}
      description={deletionDescription(intl, room, resolved, together)}
      confirmLabel={intl.formatMessage({ id: isDeleting ? 'rooms.delete.deleting' : 'rooms.delete.action' })}
      cancelLabel={intl.formatMessage({ id: blockedAlert ? 'common.action.close' : 'common.action.cancel' })}
      isConfirming={isDeleting}
      error={error}
      blockedAlert={blockedAlert}
      onConfirm={() => void remove()}
      onCancel={() => {
        setError(null);
        onClose();
      }}
    />
  );
}
