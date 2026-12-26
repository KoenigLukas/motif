import { useEffect, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { useNavigate } from 'react-router';
import { callApi, type SpeakerGroup, type StopResult } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, useToast } from '../../components';
import { apiErrorTexts, catalogueMessage, catalogueRecovery } from '../../errors';
import { errorTextFor } from '../shared/errorText';
import type { RefreshResult } from '../../hooks/useResource';
import { useFocusOnNextPage } from '../rooms/RoomEditDelete';
import { usePlacesBeside } from '../rooms/RoomDelete';
import { joinNames } from '../shared/format';

/** The consequence text of SG-7, from the group the screen holds (re-worded by every re-read). */
export function speakerGroupDeletionDescription(
  intl: IntlShape,
  group: SpeakerGroup,
  together: readonly string[] = [],
): string {
  const { name, members, playback } = group;
  const origin = playback.origin;
  const stopsOwn =
    (playback.state === 'starting' || playback.state === 'playing') &&
    origin?.kind === 'speakerGroup' &&
    origin.id === group.id;
  const parts: string[] = [];
  if (stopsOwn) {
    parts.push(
      together.length > 0
        ? intl.formatMessage(
            { id: 'speakerGroups.delete.playingTogether' },
            { name, places: joinNames(intl, together) },
          )
        : intl.formatMessage({ id: 'speakerGroups.delete.playingStop' }, { name }),
    );
  } else {
    parts.push(intl.formatMessage({ id: 'speakerGroups.delete.willDelete' }, { name }));
  }
  if (members.length === 0) {
    parts.push(intl.formatMessage({ id: 'speakerGroups.delete.noSpeakers' }, { name }));
  } else {
    parts.push(
      intl.formatMessage({ id: 'speakerGroups.delete.speakersStay' }, { count: members.length }),
    );
  }
  parts.push(intl.formatMessage({ id: 'speakerGroups.delete.accessLost' }, { name }));
  if (stopsOwn) {
    for (const member of members) {
      if (!member.online) {
        parts.push(
          intl.formatMessage({ id: 'speakerGroups.delete.memberOffline' }, { name: member.name }),
        );
      }
    }
  } else if (playback.state !== 'idle') {
    if (playback.state === 'busy' || !origin) {
      parts.push(intl.formatMessage({ id: 'speakerGroups.delete.startedElsewhere' }));
    } else if (origin.kind === 'speakerGroup') {
      parts.push(intl.formatMessage({ id: 'speakerGroups.delete.startedOnOtherGroup' }));
    } else {
      parts.push(intl.formatMessage({ id: 'speakerGroups.delete.startedOnRoomOrSpeaker' }));
    }
  }
  return parts.join(' ');
}

/** State of the navigation to Home after a deletion with an unconfirmed stop (SG-8). */
export interface SpeakerGroupDeletedWarning {
  readonly title: string;
  readonly lines: readonly string[];
}

function groupDeletionOutcome(
  intl: IntlShape,
  group: SpeakerGroup,
  stopped: StopResult | null,
):
  | { kind: 'toast'; title: string }
  | { kind: 'panel'; warning: SpeakerGroupDeletedWarning } {
  const name = group.name;
  if (stopped === null) {
    return {
      kind: 'toast',
      title: intl.formatMessage({ id: 'speakerGroups.delete.toastDeleted' }, { name }),
    };
  }
  const unknownSpeaker = intl.formatMessage({ id: 'speakerGroups.delete.unknownSpeaker' });
  const unconfirmed = stopped.members
    .filter((m) => m.result !== 'confirmed')
    .map((m) => group.members.find((s) => s.id === m.speakerId))
    .map((speaker) => ({ name: speaker?.name ?? unknownSpeaker, online: speaker?.online ?? true }));
  if (unconfirmed.length === 0) {
    return {
      kind: 'toast',
      title: intl.formatMessage({ id: 'speakerGroups.delete.toastDeletedStopped' }, { name }),
    };
  }
  return {
    kind: 'panel',
    warning: {
      title: intl.formatMessage({ id: 'speakerGroups.delete.warningTitle' }, { name }),
      lines: unconfirmed.map((speaker) =>
        intl.formatMessage(
          {
            id: speaker.online
              ? 'speakerGroups.delete.warningNoConfirm'
              : 'speakerGroups.delete.memberOffline',
          },
          { name: speaker.name },
        ),
      ),
    },
  };
}

export interface SpeakerGroupDeleteDialogProps {
  readonly group: SpeakerGroup;
  readonly isOpen: boolean;
  /** The group is gone (404): the dialog stays with a not-found alert and "Close" (E5). */
  readonly isGone: boolean;
  readonly onClose: () => void;
  readonly onGone: () => void;
  /** Re-read the group; its result says whether it still exists. */
  readonly onReload: () => Promise<RefreshResult<SpeakerGroup>>;
}

/**
 * Delete confirmation (CD4 SG-7, SG-8, E4, E5, E10). The text follows the group's current
 * `playback`, so a live re-read re-words it; the server decides what deletion stops.
 */
export function SpeakerGroupDeleteDialog({
  group,
  isOpen,
  isGone,
  onClose,
  onGone,
  onReload,
}: SpeakerGroupDeleteDialogProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const navigate = useNavigate();
  const focusOnNextPage = useFocusOnNextPage();
  const [isDeleting, setIsDeleting] = useState(false);
  const [error, setError] = useState<{ message: string; details?: string } | null>(null);

  const together = usePlacesBeside(group.playback, group.members, isOpen);

  const blockedAlert = isGone
    ? { title: catalogueMessage(intl, 'not_found') }
    : !group.rights.manage
      ? {
          title: catalogueMessage(intl, 'forbidden'),
          body: catalogueRecovery(intl, 'forbidden') ?? undefined,
        }
      : null;

  const heldGroup = useRef(group);
  useEffect(() => {
    heldGroup.current = group;
  });

  async function remove() {
    if (!api || isDeleting) {
      return;
    }
    // The members as held before the call name the speakers of the result (SG-8).
    const before = heldGroup.current;
    setIsDeleting(true);
    setError(null);
    const result = await callApi(() =>
      api.client.DELETE('/speaker-groups/{speakerGroupId}', {
        params: { path: { speakerGroupId: group.id } },
      }),
    );
    if (result.ok) {
      const stopped = result.data.stoppedSession;
      const refused = stopped?.members.filter((m) => m.result === 'refused') ?? [];
      if (refused.length > 0) {
        // Not in a 200 (Q5): claim nothing before the group is read again (E10).
        const again = await onReload();
        if (again.ok) {
          setIsDeleting(false);
          const names = refused.map(
            (m) =>
              before.members.find((s) => s.id === m.speakerId)?.name ??
              intl.formatMessage({ id: 'speakerGroups.delete.unknownSpeaker' }),
          );
          setError({
            message: intl.formatMessage(
              { id: 'speakerGroups.delete.refused' },
              {
                group: before.name,
                names: intl.formatList(names, { type: 'conjunction' }),
                count: names.length,
              },
            ),
          });
          return;
        }
      }
      setIsDeleting(false);
      const outcome = groupDeletionOutcome(intl, before, stopped);
      focusOnNextPage();
      if (outcome.kind === 'toast') {
        addToast({ variant: 'success', title: outcome.title });
        void navigate('/rooms');
      } else {
        void navigate('/rooms', {
          state: { speakerGroupDeletedWarning: outcome.warning },
        });
      }
      return;
    }
    const { error: failure } = result;
    if (failure.code === 'not_found') {
      setIsDeleting(false);
      onGone();
      return;
    }
    // Any other failure leaves the group as it was (NFR-GRP-001): show only what a re-read returns.
    if (failure.kind !== 'network' && failure.code === 'forbidden') {
      void refreshMe();
    }
    const again = await onReload();
    setIsDeleting(false);
    if (again.ok === false && again.error.code === 'not_found') {
      onGone();
      return;
    }
    const failureDetails = apiErrorTexts(intl, failure).detailsText ?? undefined;
    if (failure.code === 'forbidden') {
      setError({ message: errorTextFor(intl, failure), details: failureDetails });
      return;
    }
    const stopFailed =
      failure.kind !== 'network' &&
      failure.status >= 500 &&
      again.ok &&
      again.data.playback.state !== 'idle';
    if (stopFailed) {
      setError({
        message: intl.formatMessage(
          { id: 'speakerGroups.delete.stopFailed' },
          { group: before.name },
        ),
        details: failureDetails,
      });
      return;
    }
    setError({ message: errorTextFor(intl, failure, before.members), details: failureDetails });
  }

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'speakerGroups.delete.dialogTitle' }, { name: group.name })}
      description={speakerGroupDeletionDescription(intl, group, together)}
      confirmLabel={intl.formatMessage({
        id: isDeleting ? 'speakerGroups.delete.deleting' : 'speakerGroups.delete.heading',
      })}
      cancelLabel={intl.formatMessage({
        id: blockedAlert ? 'common.action.close' : 'common.action.cancel',
      })}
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
