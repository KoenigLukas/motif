import { useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, codePointLength, type components, type Room } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, TextArea, TextField } from '../../components';
import { blockedAlertFor } from '../shared/errorText';
import { DESCRIPTION_MAX, NAME_MAX } from '../shared/limits';
import {
  useNameDescriptionDialog,
  type NameDescriptionLimits,
  type NameDescriptionMessages,
} from '../shared/useNameDescriptionDialog';
import fieldStyles from '../shared/DialogFields.module.css';
import { SymbolPicker } from '../shared/SymbolPicker';

export const ROOM_LIMITS: NameDescriptionLimits = {
  nameMax: NAME_MAX,
  descriptionMax: DESCRIPTION_MAX,
};

/** The message ids of the room dialogs (shared by the create and the edit dialog). */
export const ROOM_MESSAGES: NameDescriptionMessages = {
  nameEmpty: 'rooms.form.nameEmpty',
  nameTooLong: 'rooms.form.tooLong',
  descriptionTooLong: 'rooms.form.tooLong',
  nameTaken: 'rooms.form.nameTaken',
};

export interface RoomCreateDialogProps {
  readonly isOpen: boolean;
  readonly onClose: () => void;
  /** The server-confirmed room (201). */
  readonly onCreated: (room: Room) => void;
}

/**
 * "Create room" (CD4 RM-5, administrators only): name and description via createRoom. Client
 * checks first (E1), then the server's refusals: name_taken on the Name field (E2), forbidden as
 * a dialog alert with Close and a getMe re-read (E4). The text is kept on every failure.
 */
export function RoomCreateDialog({ isOpen, onClose, onCreated }: RoomCreateDialogProps) {
  const { api } = useSession();
  const intl = useIntl();
  const [isForbidden, setIsForbidden] = useState(false);
  const { nameRef, descriptionRef, ...form } = useNameDescriptionDialog<Room, components['schemas']['RoomCreate']>({
    isOpen,
    initial: { name: '', description: '', symbol: null },
    mode: 'create',
    limits: ROOM_LIMITS,
    messages: ROOM_MESSAGES,
    update: api ? (body) => callApi(() => api.client.POST('/rooms', { body })) : null,
    onSaved: (room) => onCreated(room),
    onClose,
    onOpen: () => setIsForbidden(false),
    // The right is gone: say so here; the Create room control then disappears (E4).
    onForbidden: () => setIsForbidden(true),
  });

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'rooms.create.title' })}
      description={intl.formatMessage({ id: 'rooms.create.description' })}
      confirmLabel={intl.formatMessage({ id: form.isSaving ? 'rooms.create.creating' : 'common.action.create' })}
      cancelLabel={intl.formatMessage({ id: isForbidden ? 'common.action.close' : 'common.action.cancel' })}
      confirmVariant="primary"
      isConfirming={form.isSaving}
      blockedAlert={blockedAlertFor(intl, { isGone: false, canManage: !isForbidden })}
      error={form.formError && !isForbidden ? form.formError : null}
      initialFocusRef={nameRef}
      onConfirm={() => void form.submit()}
      onCancel={onClose}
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
        <SymbolPicker kind="room" name={form.name} value={form.symbol} onChange={form.setSymbol} isDisabled={form.isSaving} error={form.fieldErrors.symbol} />
      </div>
    </ConfirmDialog>
  );
}
