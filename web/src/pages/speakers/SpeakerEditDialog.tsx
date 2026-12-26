import { useIntl } from 'react-intl';
import { callApi, codePointLength, type components, type Speaker } from '../../api';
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
import { useDeleteInEdit } from '../rooms/RoomEditDelete';

const LIMITS: NameDescriptionLimits = { nameMax: NAME_MAX, descriptionMax: DESCRIPTION_MAX };

const MESSAGES: NameDescriptionMessages = {
  nameEmpty: 'speakers.edit.nameRequired',
  nameTooLong: 'speakers.edit.tooLong',
  descriptionTooLong: 'speakers.edit.tooLong',
  nameTaken: 'speakers.edit.nameTaken',
};

export interface SpeakerEditDialogProps {
  readonly speaker: Speaker;
  readonly isOpen: boolean;
  /** The speaker is gone (404): the dialog stays with a not-found alert and "Close" (E5). */
  readonly isGone: boolean;
  readonly onClose: () => void;
  /** The server-confirmed speaker and what changed. */
  readonly onSaved: (speaker: Speaker, changed: { name: boolean }) => void;
  /** The server answered 404 for the update. */
  readonly onGone: () => void;
  /** Remove speaker, at the start of the foot: the owner closes this dialog and opens the confirmation. */
  readonly onRemove: () => void;
}

/**
 * "Edit details" (CD3 SK-11, SK-12): name and description via updateSpeaker, changed fields
 * only. The drafts live here, never in the speaker data, so a live re-read cannot overwrite
 * what the user is typing (live-updates section 7).
 */
export function SpeakerEditDialog({
  speaker,
  isOpen,
  isGone,
  onClose,
  onSaved,
  onGone,
  onRemove,
}: SpeakerEditDialogProps) {
  const { api } = useSession();
  const intl = useIntl();
  const initial = { name: speaker.name, description: speaker.description ?? '' };
  const { nameRef, descriptionRef, ...form } = useNameDescriptionDialog<Speaker, components['schemas']['SpeakerUpdate']>({
    isOpen,
    initial,
    mode: 'update',
    // "Changed" is measured against the speaker as shown when the save is made.
    compareWith: 'live',
    limits: LIMITS,
    messages: MESSAGES,
    update: api
      ? (body) =>
          callApi(() =>
            api.client.PATCH('/speakers/{speakerId}', {
              params: { path: { speakerId: speaker.id } },
              body,
            }),
          )
      : null,
    onSaved,
    onClose,
    onGone,
  });
  // Rights lost while the dialog is open: the save is replaced by the alert (live-updates P6).
  const blockedAlert = blockedAlertFor(intl, { isGone, canManage: speaker.rights.manage });
  const removal = useDeleteInEdit({
    isOpen,
    label: intl.formatMessage({ id: 'speakers.remove.action' }),
    initial,
    draft: form,
    isHidden: form.isSaving || blockedAlert !== null,
    onDelete: onRemove,
  });

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'speakers.edit.title' })}
      description={intl.formatMessage({ id: 'speakers.edit.description' })}
      confirmLabel={intl.formatMessage({
        id: form.isSaving ? 'speakers.edit.saving' : 'common.action.save',
      })}
      cancelLabel={intl.formatMessage({
        id: isGone ? 'common.action.close' : 'common.action.cancel',
      })}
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
            { id: 'speakers.edit.charCount' },
            { count: codePointLength(form.description), max: DESCRIPTION_MAX },
          )}
          rows={3}
        />
      </div>
      {removal.question}
    </ConfirmDialog>
  );
}
