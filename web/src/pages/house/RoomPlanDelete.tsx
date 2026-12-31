import { useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type ApiResult, type Room } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog } from '../../components';
import { catalogueMessage, catalogueRecovery } from '../../errors';
import { errorTextFor } from '../shared/errorText';
import type { RefreshResult } from '../../hooks/useResource';

export interface RoomPlanDeleteDialogProps {
  readonly room: Room;
  /** Members placed on the plan as the screen holds it. */
  readonly placedCount: number;
  readonly isOpen: boolean;
  readonly isGone: boolean;
  readonly onClose: () => void;
  /** 204: the plan is gone (also when someone else deleted it first). */
  readonly onDeleted: () => void;
  readonly onGone: () => void;
  readonly onReload: () => Promise<RefreshResult<unknown>>;
  /** Runs deleteRoomPlan when it is this write's turn, behind what the house still sends. */
  readonly turn: (write: () => Promise<ApiResult<void>>) => Promise<ApiResult<void>>;
}

/** "Delete the plan of Patio?" (RP-11): Cancel has the initial focus; Cancel and Escape send nothing. */
export function RoomPlanDeleteDialog({
  room,
  placedCount,
  isOpen,
  isGone,
  onClose,
  onDeleted,
  onGone,
  onReload,
  turn,
}: RoomPlanDeleteDialogProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const [isDeleting, setIsDeleting] = useState(false);
  const [error, setError] = useState<{ message: string; details?: string } | null>(null);

  const blockedAlert = isGone
    ? { title: catalogueMessage(intl, 'not_found') }
    : !room.rights.manage
      ? {
          title: catalogueMessage(intl, 'forbidden'),
          body: catalogueRecovery(intl, 'forbidden') ?? undefined,
        }
      : null;

  async function remove() {
    if (!api || isDeleting) {
      return;
    }
    setIsDeleting(true);
    setError(null);
    const result = await turn(() =>
      callApi(() => api.client.DELETE('/rooms/{roomId}/plan', { params: { path: { roomId: room.id } } })),
    );
    if (result.ok) {
      setIsDeleting(false);
      onDeleted();
      return;
    }
    const failure = result.error;
    const again = await onReload();
    setIsDeleting(false);
    // E4: a write's 404 is "Page not found" only when the room re-read says so too; otherwise the
    // dialog closes and the house shows the room's real state (C4.16 review D-2).
    if (!again.ok && again.error.code === 'not_found') {
      onGone();
      return;
    }
    if (failure.code === 'not_found') {
      onClose();
      return;
    }
    if (failure.code === 'forbidden') {
      void refreshMe();
    }
    setError({ message: errorTextFor(intl, failure), details: failure.detailsText ?? undefined });
  }

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'rooms.plan.deleteTitle' }, { name: room.name })}
      description={intl.formatMessage({ id: 'rooms.plan.deleteText' }, { roomName: room.name, count: placedCount })}
      confirmLabel={intl.formatMessage({ id: isDeleting ? 'rooms.plan.deleting' : 'rooms.plan.deleteAction' })}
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
