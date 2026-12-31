import { useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, codePointLength, type components, type Room } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, TextArea, TextField } from '../../components';
import { blockedAlertFor } from '../shared/errorText';
import { DESCRIPTION_MAX } from '../shared/limits';
import { useNameDescriptionDialog } from '../shared/useNameDescriptionDialog';
import fieldStyles from '../shared/DialogFields.module.css';
import { SymbolPicker } from '../shared/SymbolPicker';
import { FloorSelect } from '../shared/FloorSelect';
import { isFloorRefusal } from '../shared/floorRefusal';
import { ROOM_LIMITS, ROOM_MESSAGES } from './RoomCreateDialog';
import { useDeleteInEdit } from './RoomEditDelete';

export interface RoomEditDialogProps {
  readonly room: Room;
  readonly isOpen: boolean;
  /** The room is gone (404): the dialog stays with a not-found alert and "Close" (E5). */
  readonly isGone: boolean;
  readonly onClose: () => void;
  /** The server-confirmed room and what changed. */
  readonly onSaved: (room: Room, changed: { name: boolean }) => void;
  /** Re-read the room (after a refusal that shows the rights changed). */
  readonly onReload: () => void;
  /** Delete, at the start of the foot: the owner closes this dialog and opens the confirmation. */
  readonly onDelete: () => void;
  /** The server answered 404 for the update. */
  readonly onGone: () => void;
}

/**
 * "Edit details" (CD4 RM-8): name and description via updateRoom, changed fields only. The drafts
 * live here, never in the room data, so a live re-read cannot overwrite what the user types.
 */
export function RoomEditDialog({
  room,
  isOpen,
  isGone,
  onClose,
  onSaved,
  onGone,
  onReload,
  onDelete,
}: RoomEditDialogProps) {
  const { api } = useSession();
  const intl = useIntl();
  const initial = { name: room.name, description: room.description ?? '', symbol: room.symbol ?? null };
  // As the form does: the floor counts as changed against the one the dialog opened with.
  const [floor, setFloor] = useState(() => ({ opened: room.floorId ?? null, chosen: room.floorId ?? null }));
  const { nameRef, descriptionRef, ...form } = useNameDescriptionDialog<Room, components['schemas']['RoomUpdate']>({
    isOpen,
    initial,
    mode: 'update',
    // "Only the changed fields" (RM-8) compares with the values the dialog opened with.
    compareWith: 'opened',
    limits: ROOM_LIMITS,
    messages: ROOM_MESSAGES,
    update: api
      ? (body) =>
          callApi(() =>
            api.client.PATCH('/rooms/{roomId}', { params: { path: { roomId: room.id } }, body }),
          )
      : null,
    onSaved,
    onClose,
    onGone,
    // The right is gone: the page re-reads the room (E4, FR-ROOM-005).
    onForbidden: onReload,
    onOpen: () => setFloor({ opened: room.floorId ?? null, chosen: room.floorId ?? null }),
    more: () => (floor.chosen === floor.opened ? {} : { floorId: floor.chosen }),
    onFailure: (error) => {
      if (!isFloorRefusal(error)) return false;
      form.setFormError({ message: intl.formatMessage({ id: 'rooms.form.floorGone' }) });
      return true;
    },
  });
  // Rights lost while the dialog is open: the save is replaced by the alert (FR-ROOM-005).
  const blockedAlert = blockedAlertFor(intl, { isGone, canManage: room.rights.manage });
  const removal = useDeleteInEdit({
    isOpen,
    label: intl.formatMessage({ id: 'rooms.delete.action' }),
    initial: { ...initial, floorId: room.floorId ?? null },
    draft: { name: form.name, description: form.description, symbol: form.symbol, floorId: floor.chosen },
    isHidden: form.isSaving || blockedAlert !== null,
    onDelete,
  });

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'rooms.edit.title' })}
      description={intl.formatMessage({ id: 'rooms.edit.description' })}
      confirmLabel={intl.formatMessage({ id: form.isSaving ? 'rooms.edit.saving' : 'common.action.save' })}
      cancelLabel={intl.formatMessage({ id: blockedAlert ? 'common.action.close' : 'common.action.cancel' })}
      confirmVariant="primary"
      isConfirming={form.isSaving}
      blockedAlert={blockedAlert}
      error={form.formError}
      initialFocusRef={nameRef}
      onConfirm={() => void form.submit()}
      onCancel={onClose}
      leading={removal.leading}
    >
      <div className={fieldStyles.fields}>
        <TextField
          ref={nameRef}
          label={intl.formatMessage({ id: 'common.field.name' })}
          value={form.name}
          onChange={form.setName}
          isDisabled={form.isSaving}
          error={form.fieldErrors.name}
          autoComplete="off"
        />
        <TextArea
          ref={descriptionRef}
          label={intl.formatMessage({ id: 'common.field.description' })}
          value={form.description}
          onChange={form.setDescription}
          isDisabled={form.isSaving}
          error={form.fieldErrors.description}
          help={intl.formatMessage(
            { id: 'rooms.form.counter' },
            { count: codePointLength(form.description), max: DESCRIPTION_MAX },
          )}
          rows={3}
        />
        <FloorSelect value={floor.chosen} onChange={(chosen) => setFloor((before) => ({ ...before, chosen }))} isDisabled={form.isSaving} />
        <SymbolPicker kind="room" name={form.name} value={form.symbol} onChange={form.setSymbol} isDisabled={form.isSaving} error={form.fieldErrors.symbol} />
      </div>
      {removal.question}
    </ConfirmDialog>
  );
}
