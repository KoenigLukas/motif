import { useEffect, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { useNavigate } from 'react-router';
import { callApi, type Speaker, type StopResult } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, useToast } from '../../components';
import { catalogueMessage, catalogueRecovery } from '../../errors';
import { errorTextFor } from '../shared/errorText';
import { joinNames } from '../shared/format';
import { useFocusOnNextPage } from '../rooms/RoomEditDelete';
import { placeNames, roomNamesOf } from '../libraries/play';

/** The consequence text of SK-21, from what the screen holds. */
export function removalDescription(
  intl: IntlShape,
  speaker: Speaker,
  originName: string | null,
  together: readonly string[] = [],
): string {
  const { name } = speaker;
  const { playback } = speaker;
  if (playback.state === 'idle') {
    return intl.formatMessage({ id: 'speakers.remove.descIdle' }, { name });
  }
  const origin = playback.origin;
  const offline = speaker.online ? 'no' : 'yes';
  if (playback.state === 'busy' || !origin) {
    return intl.formatMessage({ id: 'speakers.remove.descAny' }, { name, offline });
  }
  if (together.length > 0) {
    return intl.formatMessage(
      { id: 'speakers.remove.descTogether' },
      { name, places: joinNames(intl, together), offline },
    );
  }
  if (origin.kind === 'speaker') {
    return intl.formatMessage({ id: 'speakers.remove.descSelf' }, { name, offline });
  }
  const isRoom = origin.kind === 'room';
  if (originName) {
    return intl.formatMessage(
      { id: isRoom ? 'speakers.remove.descRoom' : 'speakers.remove.descGroup' },
      { name, origin: originName, offline },
    );
  }
  return intl.formatMessage(
    { id: isRoom ? 'speakers.remove.descRoomGeneric' : 'speakers.remove.descGroupGeneric' },
    { name, offline },
  );
}

/** Toast text of SK-22 for the stop result (ST-3, ST-4 wording). */
function successToast(
  intl: IntlShape,
  speaker: Speaker,
  stopped: StopResult | null,
  names: ReadonlyMap<string, string>,
): { variant: 'success' | 'warning'; title: string } {
  if (stopped === null) {
    return {
      variant: 'success',
      title: intl.formatMessage({ id: 'speakers.remove.toastRemoved' }, { name: speaker.name }),
    };
  }
  const nameOf = (id: string) =>
    id === speaker.id
      ? speaker.name
      : (names.get(id) ?? intl.formatMessage({ id: 'speakers.remove.aSpeaker' }));
  const unconfirmed = stopped.members
    .filter((m) => m.result !== 'confirmed')
    .map((m) => nameOf(m.speakerId));
  if (unconfirmed.length === 0) {
    return {
      variant: 'success',
      title: intl.formatMessage(
        { id: 'speakers.remove.toastRemovedStopped' },
        { name: speaker.name },
      ),
    };
  }
  return {
    variant: 'warning',
    title: intl.formatMessage(
      { id: 'speakers.remove.toastUnconfirmed' },
      { name: speaker.name, names: joinNames(intl, unconfirmed), count: unconfirmed.length },
    ),
  };
}

export interface SpeakerRemoveDialogProps {
  readonly speaker: Speaker;
  readonly isOpen: boolean;
  /** The speaker is gone (404): the dialog stays with a not-found alert and "Close" (E5). */
  readonly isGone: boolean;
  readonly onClose: () => void;
  readonly onGone: () => void;
  /** Re-read the speaker (after a refusal that shows rights or state changed). */
  readonly onReload: () => void;
}

/**
 * Removal confirmation, opened from the edit dialog (CD3 SK-20 to SK-23, E4, E5, E7, E10). The text follows the speaker's
 * current `playback`, so a live re-read re-words it; the server decides what removal stops.
 */
export function SpeakerRemoveDialog({
  speaker,
  isOpen,
  isGone,
  onClose,
  onGone,
  onReload,
}: SpeakerRemoveDialogProps) {
  const { api, sessions } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const navigate = useNavigate();
  const focusOnNextPage = useFocusOnNextPage();
  const [isRemoving, setIsRemoving] = useState(false);
  const [error, setError] = useState<{ message: string; details?: string } | null>(null);
  const [originName, setOriginName] = useState<{ key: string; name: string } | null>(null);
  const speakerNames = useRef<Map<string, string>>(new Map());
  // Null until read: speakers of one room would be named as several places without them.
  const [roomNames, setRoomNames] = useState<ReadonlyMap<string, string> | null>(null);

  const origin = speaker.playback.origin;
  const originKey = origin ? `${origin.kind}:${origin.id}` : null;
  const active = speaker.playback.state !== 'idle';
  const rightsReady = speaker.rights.manage;

  // Names for the text and the toast, read while the dialog is open (Q6); a failed read only
  // makes the generic wording appear.
  useEffect(() => {
    if (!isOpen || !api || !active) {
      return;
    }
    let cancelled = false;
    void (async () => {
      const list = await callApi(() => api.client.GET('/speakers'));
      if (!cancelled && list.ok) {
        speakerNames.current = new Map(list.data.items.map((item) => [item.id, item.name]));
        setRoomNames(roomNamesOf(list.data.items));
      }
      if (origin && (origin.kind === 'room' || origin.kind === 'speakerGroup')) {
        const found =
          origin.kind === 'room'
            ? await callApi(() => api.client.GET('/rooms'))
            : await callApi(() => api.client.GET('/speaker-groups'));
        if (!cancelled && found.ok) {
          const match = found.data.items.find((item) => item.id === origin.id);
          if (match) {
            setOriginName({ key: `${origin.kind}:${origin.id}`, name: match.name });
          }
        }
      }
    })();
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- re-read only when the dialog opens or the origin changes
  }, [isOpen, api, active, originKey]);

  const blockedAlert = isGone
    ? { title: catalogueMessage(intl, 'not_found') }
    : !rightsReady
      ? {
          title: catalogueMessage(intl, 'forbidden'),
          body: catalogueRecovery(intl, 'forbidden') ?? undefined,
        }
      : null;

  async function remove() {
    if (!api || isRemoving) {
      return;
    }
    setIsRemoving(true);
    setError(null);
    const result = await callApi(() =>
      api.client.DELETE('/speakers/{speakerId}', { params: { path: { speakerId: speaker.id } } }),
    );
    if (result.ok) {
      const stopped = result.data.stoppedSession;
      const refused = stopped?.members.filter((m) => m.result === 'refused') ?? [];
      if (refused.length > 0) {
        // Should not happen in a 200 (Q5): claim nothing before the speaker is read again (E10).
        const again = await callApi(() =>
          api.client.GET('/speakers/{speakerId}', { params: { path: { speakerId: speaker.id } } }),
        );
        if (again.ok) {
          setIsRemoving(false);
          const names = refused.map((m) =>
            m.speakerId === speaker.id
              ? speaker.name
              : (speakerNames.current.get(m.speakerId) ??
                intl.formatMessage({ id: 'speakers.remove.aSpeaker' })),
          );
          setError({
            message: intl.formatMessage(
              { id: 'speakers.remove.notRemoved' },
              { name: speaker.name, names: joinNames(intl, names), count: names.length },
            ),
          });
          onReload();
          return;
        }
      }
      setIsRemoving(false);
      const toast = successToast(intl, speaker, stopped, speakerNames.current);
      addToast({ variant: toast.variant, title: toast.title });
      // The dialog leaves with this page: the next one's heading takes the focus, not a button that is gone.
      focusOnNextPage();
      void navigate('/speakers');
      return;
    }
    setIsRemoving(false);
    const { error: failure } = result;
    if (failure.code === 'not_found') {
      onGone();
      return;
    }
    if (failure.code === 'forbidden') {
      // The API client re-reads Me on every 403; onReload only re-reads the speaker.
      onReload();
      setError({
        message: intl.formatMessage({ id: 'speakers.remove.forbidden' }, { name: speaker.name }),
        details: failure.detailsText ?? undefined,
      });
      return;
    }
    if (failure.kind !== 'network' && failure.status === 409) {
      // The state changed under the dialog: show the speaker as it is now (E16).
      onReload();
    }
    setError({ message: errorTextFor(intl, failure, [speaker]), details: failure.detailsText ?? undefined });
  }

  const resolved = originName && originName.key === originKey ? originName.name : null;
  // A playback on several places is named with the others (FR-PLAY-013); a hidden one has no session here.
  const members =
    speaker.playback.state === 'busy'
      ? []
      : (sessions.find(({ id }) => id === speaker.playback.sessionId)?.members ?? []);
  const together =
    roomNames !== null && placeNames(members, roomNames).length > 1
      ? placeNames(
          members.filter((member) => member.speaker.id !== speaker.id),
          roomNames,
        )
      : [];

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'speakers.remove.dialogTitle' }, { name: speaker.name })}
      description={removalDescription(intl, speaker, resolved, together)}
      confirmLabel={intl.formatMessage({
        id: isRemoving ? 'speakers.remove.removing' : 'speakers.remove.action',
      })}
      cancelLabel={intl.formatMessage({
        id: isGone ? 'common.action.close' : 'common.action.cancel',
      })}
      isConfirming={isRemoving}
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
