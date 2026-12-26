import { useEffect, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, codePointLength, type components, type Speaker, type SpeakerGroup } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  ConfirmDialog,
  MemberPicker,
  SkeletonList,
  SpeakerConnectionBadge,
  TextArea,
  TextField,
  type MemberPickerItem,
} from '../../components';
import { apiErrorTexts, catalogueRecovery } from '../../errors';
import { DESCRIPTION_MAX, NAME_MAX } from '../shared/limits';
import {
  useNameDescriptionDialog,
  type NameDescriptionLimits,
  type NameDescriptionMessages,
} from '../shared/useNameDescriptionDialog';
import fieldStyles from '../shared/DialogFields.module.css';
import { SymbolPicker } from '../shared/SymbolPicker';
import type { Resource } from '../../hooks/useResource';
import styles from './SpeakerGroups.module.css';

export const GROUP_LIMITS: NameDescriptionLimits = {
  nameMax: NAME_MAX,
  descriptionMax: DESCRIPTION_MAX,
};

/** The message ids of the speaker group dialogs (shared by the create and the edit dialog). */
export const GROUP_MESSAGES: NameDescriptionMessages = {
  nameEmpty: 'speakerGroups.form.nameEmpty',
  nameTooLong: 'speakerGroups.form.nameTooLong',
  descriptionTooLong: 'speakerGroups.form.descriptionTooLong',
  nameTaken: 'speakerGroups.form.nameTaken',
};

export interface SpeakerGroupCreateDialogProps {
  readonly isOpen: boolean;
  /** The page's own `listSpeakers` read (SG-2); the picker offers its `rights.manage` speakers. */
  readonly speakers: Resource<readonly Speaker[]>;
  readonly onClose: () => void;
  /** The server-confirmed group (201). */
  readonly onCreated: (group: SpeakerGroup) => void;
}

/**
 * "Create speaker group" (CD4 SG-4): name, description and the member picker. An administrator may
 * create an empty group; a standard user must choose at least one speaker (client check, then the
 * server's refusal). E2 name_taken on the Name field, E3 speaker gone with a re-read of the
 * speakers, E4 and E7 forbidden as a dialog alert with a getMe re-read. Text and selection are
 * kept on every failure.
 */
export function SpeakerGroupCreateDialog({
  isOpen,
  speakers,
  onClose,
  onCreated,
}: SpeakerGroupCreateDialogProps) {
  const { api, me, refreshMe } = useSession();
  const intl = useIntl();
  const [selected, setSelected] = useState<string[]>([]);
  const [note, setNote] = useState<string | null>(null);
  const [membersError, setMembersError] = useState<string | undefined>(undefined);
  const forbiddenText = intl.formatMessage({ id: 'speakerGroups.create.forbidden' });
  const forbiddenRecovery = catalogueRecovery(intl, 'forbidden');
  const [isForbidden, setIsForbidden] = useState(false);
  const isAdmin = me?.isAdmin === true;

  const { nameRef, descriptionRef, ...form } = useNameDescriptionDialog<SpeakerGroup, components['schemas']['SpeakerGroupCreate']>({
    isOpen,
    initial: { name: '', description: '', symbol: null },
    mode: 'create',
    limits: GROUP_LIMITS,
    messages: GROUP_MESSAGES,
    update: api
      ? (body) =>
          callApi(() =>
            api.client.POST('/speaker-groups', {
              body: selected.length > 0 ? { ...body, speakerIds: selected } : body,
            }),
          )
      : null,
    onSaved: (group) => onCreated(group),
    onClose,
    // A fresh, empty form each time the dialog opens.
    onOpen: () => {
      setSelected([]);
      setNote(null);
      setMembersError(undefined);
      setIsForbidden(false);
    },
    checkMore: () => {
      const problem =
        !isAdmin && selected.length === 0
          ? intl.formatMessage({ id: 'speakerGroups.create.chooseOne' })
          : undefined;
      setMembersError(problem);
      return problem !== undefined;
    },
    onFailure: (error) => {
      const details = apiErrorTexts(intl, error).detailsText ?? undefined;
      if (error.code === 'validation_failed') {
        // E3: a chosen speaker is gone. Re-read the speakers; the selection keeps what is still offered.
        void speakers.refresh();
        form.setFormError({
          message: intl.formatMessage({ id: 'speakerGroups.create.speakerGone' }),
          details,
        });
        return true;
      }
      if (error.code === 'forbidden') {
        // E4, E7: nothing was created. Re-read Me and the speakers; the picker re-offers only what is still manageable.
        setIsForbidden(true);
        void refreshMe();
        void speakers.refresh();
        form.setFormError({
          message: forbiddenRecovery ? `${forbiddenText} ${forbiddenRecovery}` : forbiddenText,
          details,
        });
        return true;
      }
      return false;
    },
  });

  const offered = useMemo(
    () =>
      speakers.state.status === 'ready' ? speakers.state.data.filter((s) => s.rights.manage) : null,
    [speakers.state],
  );

  // E14: keep the checked speakers that are still offered and say so when others dropped.
  const selectedRef = useRef(selected);
  useEffect(() => {
    selectedRef.current = selected;
  });
  useEffect(() => {
    if (!offered) {
      return;
    }
    const valid = new Set(offered.map((s) => s.id));
    const current = selectedRef.current;
    const kept = current.filter((id) => valid.has(id));
    if (kept.length !== current.length) {
      const dropped = current.length - kept.length;
      setSelected(kept);
      setNote(intl.formatMessage({ id: 'speakerGroups.create.noLongerOffered' }, { count: dropped }));
    }
  }, [offered, intl]);

  const items: MemberPickerItem[] = (offered ?? []).map((speaker) => ({
    id: speaker.id,
    name: speaker.name,
    kind: 'speaker',
    searchText: speaker.description ?? undefined,
    badge: <SpeakerConnectionBadge state={speaker.online ? 'online' : 'offline'} />,
  }));

  const loadError = speakers.state.status === 'error' ? speakers.state.error : null;
  // E4, E7: the dialog stays; it is blocked only when the re-read leaves nothing this user may add.
  const isBlocked = isForbidden && !isAdmin && offered !== null && offered.length === 0;
  let picker;
  if (loadError) {
    const loadTexts = apiErrorTexts(intl, loadError);
    picker = (
      <Alert
        variant="danger"
        title={loadTexts.message}
        body={intl.formatMessage({ id: 'speakerGroups.create.speakersLoadFailed' })}
        details={loadTexts.detailsText ?? undefined}
        action={{
          label: intl.formatMessage({ id: 'common.action.retry' }),
          onPress: speakers.retry,
        }}
      />
    );
  } else if (offered === null) {
    picker = (
      <SkeletonList
        statusText={intl.formatMessage({ id: 'speakerGroups.create.loadingSpeakers' })}
        slowMessage={intl.formatMessage({ id: 'speakerGroups.create.slowSpeakers' })}
        rows={3}
        onRetry={speakers.retry}
      />
    );
  } else {
    picker = (
      <>
        <MemberPicker
          label={intl.formatMessage({
            id: isAdmin ? 'speakerGroups.create.pickerLabelAdmin' : 'speakerGroups.create.pickerLabelUser',
          })}
          searchLabel={intl.formatMessage({ id: 'speakerGroups.create.pickerSearch' })}
          items={items}
          selectedIds={selected}
          onChange={(ids) => {
            setNote(null);
            setSelected(ids);
            setMembersError(undefined);
          }}
          emptyText={intl.formatMessage({ id: 'speakerGroups.create.pickerEmpty' })}
          isDisabled={form.isSaving}
        />
        {membersError ? (
          <p className={styles.membersError} role="alert">
            {membersError}
          </p>
        ) : null}
        {note ? (
          <p role="status" className={styles.muted}>
            {note}
          </p>
        ) : null}
      </>
    );
  }

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'speakerGroups.create.title' })}
      description={intl.formatMessage({
        id: isAdmin
          ? 'speakerGroups.create.descriptionAdmin'
          : 'speakerGroups.create.descriptionUser',
      })}
      confirmLabel={intl.formatMessage({
        id: form.isSaving ? 'speakerGroups.create.creating' : 'common.action.create',
      })}
      cancelLabel={intl.formatMessage({
        id: isBlocked ? 'common.action.close' : 'common.action.cancel',
      })}
      confirmVariant="primary"
      isConfirming={form.isSaving}
      isConfirmDisabled={loadError !== null}
      blockedAlert={
        isBlocked
          ? {
              title: forbiddenText,
              body: forbiddenRecovery ?? undefined,
            }
          : null
      }
      error={form.formError && !isBlocked ? form.formError : null}
      initialFocusRef={nameRef}
      onConfirm={() => void form.submit()}
      onCancel={onClose}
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
        {picker}
      </div>
    </ConfirmDialog>
  );
}
