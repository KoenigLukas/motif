import { useIntl } from 'react-intl';
import { callApi, codePointLength, type components, type SpeakerGroup } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, TextArea, TextField } from '../../components';
import { blockedAlertFor } from '../shared/errorText';
import { DESCRIPTION_MAX } from '../shared/limits';
import { useNameDescriptionDialog } from '../shared/useNameDescriptionDialog';
import fieldStyles from '../shared/DialogFields.module.css';
import { SymbolPicker } from '../shared/SymbolPicker';
import { GROUP_LIMITS, GROUP_MESSAGES } from './SpeakerGroupCreateDialog';
import { useDeleteInEdit } from '../rooms/RoomEditDelete';

export interface SpeakerGroupEditDialogProps {
  readonly group: SpeakerGroup;
  readonly isOpen: boolean;
  /** The group is gone (404): the dialog stays with a not-found alert and "Close" (E5). */
  readonly isGone: boolean;
  readonly onClose: () => void;
  /** The server-confirmed group and what changed. */
  readonly onSaved: (group: SpeakerGroup, changed: { name: boolean }) => void;
  /** Re-read the group (after a refusal that shows the rights changed). */
  readonly onReload: () => void;
  /** Delete, at the start of the foot: the owner closes this dialog and opens the confirmation. */
  readonly onDelete: () => void;
  /** The server answered 404 for the update. */
  readonly onGone: () => void;
}

/**
 * "Edit details" (CD4 SG-6): name and description via updateSpeakerGroup, changed fields only.
 * The drafts live here, and "changed" is measured against the values the dialog opened with, so
 * a live re-read neither overwrites what the user types nor changes what counts as an edit.
 */
export function SpeakerGroupEditDialog({
  group,
  isOpen,
  isGone,
  onClose,
  onSaved,
  onGone,
  onReload,
  onDelete,
}: SpeakerGroupEditDialogProps) {
  const { api } = useSession();
  const intl = useIntl();
  const initial = { name: group.name, description: group.description ?? '', symbol: group.symbol ?? null };
  const { nameRef, descriptionRef, ...form } = useNameDescriptionDialog<SpeakerGroup, components['schemas']['SpeakerGroupUpdate']>({
    isOpen,
    initial,
    mode: 'update',
    compareWith: 'opened',
    limits: GROUP_LIMITS,
    messages: GROUP_MESSAGES,
    update: api
      ? (body) =>
          callApi(() =>
            api.client.PATCH('/speaker-groups/{speakerGroupId}', {
              params: { path: { speakerGroupId: group.id } },
              body,
            }),
          )
      : null,
    onSaved,
    onClose,
    onGone,
    // The right is gone: show it here and re-read the group (E4).
    onForbidden: onReload,
  });
  const blockedAlert = blockedAlertFor(intl, { isGone, canManage: group.rights.manage });
  const removal = useDeleteInEdit({
    isOpen,
    label: intl.formatMessage({ id: 'speakerGroups.delete.heading' }),
    initial,
    draft: form,
    isHidden: form.isSaving || blockedAlert !== null,
    onDelete,
  });

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'speakerGroups.edit.title' })}
      description={intl.formatMessage({ id: 'speakerGroups.edit.description' })}
      confirmLabel={intl.formatMessage({
        id: form.isSaving ? 'speakerGroups.edit.saving' : 'common.action.save',
      })}
      cancelLabel={intl.formatMessage({
        id: blockedAlert ? 'common.action.close' : 'common.action.cancel',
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
          label={intl.formatMessage({ id: 'speakerGroups.form.name' })}
          value={form.name}
          onChange={form.setName}
          isDisabled={form.isSaving}
          error={form.fieldErrors.name}
          autoComplete="off"
        />
        <TextArea
          ref={descriptionRef}
          label={intl.formatMessage({ id: 'speakerGroups.form.description' })}
          value={form.description}
          onChange={form.setDescription}
          isDisabled={form.isSaving}
          error={form.fieldErrors.description}
          help={intl.formatMessage(
            { id: 'speakerGroups.form.descriptionCount' },
            { count: codePointLength(form.description), max: DESCRIPTION_MAX },
          )}
          rows={3}
        />
        <SymbolPicker kind="speakerGroup" name={form.name} value={form.symbol} onChange={form.setSymbol} isDisabled={form.isSaving} error={form.fieldErrors.symbol} />
      </div>
      {removal.question}
    </ConfirmDialog>
  );
}
