import { useEffect, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { callApi, noClient, type UserGroup } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, TextField } from '../../components';
import {
  apiErrorTexts,
  catalogueMessage,
  catalogueRecovery,
  type NormalizedApiError,
} from '../../errors';
import { errorTextFor } from '../shared/errorText';
import type { RefreshResult } from '../../hooks/useResource';
import styles from './UserGroups.module.css';
import { nameProblem, nameTakenText, serverNameProblem, userGroupDeletionDescription } from './userGroupText';

function blockedTexts(intl: IntlShape, code: 'forbidden' | 'not_found' | 'default_group_protected') {
  return {
    title: catalogueMessage(intl, code),
    body: catalogueRecovery(intl, code) ?? undefined,
  };
}

/** The refusal of a name by the server as a field error, or null when it is not about the name. */
function nameFieldError(intl: IntlShape, error: NormalizedApiError, trimmed: string): string | null {
  if (error.kind === 'network') {
    return null;
  }
  if (error.code === 'name_taken') {
    return nameTakenText(intl, trimmed);
  }
  if (error.code === 'validation_failed') {
    const entry = error.details.fields?.find((field) => field.field === '/name');
    return entry ? serverNameProblem(intl, entry.problem) : null;
  }
  return null;
}

interface NameFormProps {
  readonly title: string;
  readonly description: string;
  readonly help?: string;
  readonly confirmLabel: string;
  readonly pendingLabel: string;
  readonly initialName: string;
  readonly isGone?: boolean;
  readonly onClose: () => void;
  /** Resolves the call for the trimmed name. */
  readonly submit: (trimmed: string) => Promise<
    { ok: true; done: () => void } | { ok: false; error: NormalizedApiError }
  >;
  /** Called with an unchanged name: closes without a request. */
  readonly isUnchanged?: (trimmed: string) => boolean;
  /** After a failure that other state depends on (forbidden, no answer, 5xx): re-read before Retry. */
  readonly onRefused: (error: NormalizedApiError) => void;
  /** The server answered 404. */
  readonly onGone?: () => void;
}

/**
 * The one-field name dialog behind "Create user group" and "Rename user group" (UL-5, UD-2). It is
 * mounted only while open, so the draft and the "unchanged" comparison start from the values the
 * dialog opened with, whatever a live re-read does to the page behind it.
 */
function NameForm({
  title,
  description,
  help,
  confirmLabel,
  pendingLabel,
  initialName,
  isGone = false,
  onClose,
  submit,
  isUnchanged,
  onRefused,
  onGone,
}: NameFormProps) {
  const { refreshMe } = useSession();
  const intl = useIntl();
  const [name, setName] = useState(initialName);
  const [fieldError, setFieldError] = useState<string | undefined>();
  const [formError, setFormError] = useState<NormalizedApiError | null>(null);
  const [forbidden, setForbidden] = useState(false);
  const [isSaving, setIsSaving] = useState(false);
  const nameRef = useRef<HTMLInputElement>(null);
  const [errorRound, setErrorRound] = useState(0);
  useEffect(() => {
    if (errorRound > 0) {
      nameRef.current?.focus();
    }
  }, [errorRound]);

  async function save() {
    if (isSaving) {
      return;
    }
    const trimmed = name.trim();
    const problem = nameProblem(intl, name);
    setFormError(null);
    setFieldError(problem ?? undefined);
    if (problem) {
      setErrorRound((round) => round + 1);
      return;
    }
    if (isUnchanged?.(trimmed)) {
      onClose();
      return;
    }
    setIsSaving(true);
    const result = await submit(trimmed);
    setIsSaving(false);
    if (result.ok) {
      result.done();
      return;
    }
    const { error } = result;
    if (error.kind !== 'network' && error.code === 'not_found' && onGone) {
      onGone();
      return;
    }
    const field = nameFieldError(intl, error, trimmed);
    if (field) {
      setFieldError(field);
      setErrorRound((round) => round + 1);
      return;
    }
    if (error.kind !== 'network' && error.code === 'forbidden') {
      void refreshMe();
      setForbidden(true);
    }
    onRefused(error);
    setFormError(error);
  }

  const blockedAlert = isGone
    ? blockedTexts(intl, 'not_found')
    : forbidden
      ? blockedTexts(intl, 'forbidden')
      : null;

  return (
    <ConfirmDialog
      isOpen
      title={title}
      description={description}
      confirmLabel={isSaving ? pendingLabel : confirmLabel}
      cancelLabel={intl.formatMessage({ id: blockedAlert ? 'common.action.close' : 'common.action.cancel' })}
      confirmVariant="primary"
      isConfirming={isSaving}
      blockedAlert={blockedAlert}
      error={
        formError && !forbidden
          ? {
              message: errorTextFor(intl, formError),
              details: apiErrorTexts(intl, formError).detailsText ?? undefined,
            }
          : null
      }
      initialFocusRef={nameRef}
      onConfirm={() => void save()}
      onCancel={onClose}
    >
      <div className={styles.fields}>
        <TextField
          ref={nameRef}
          label={intl.formatMessage({ id: 'common.field.name' })}
          value={name}
          onChange={setName}
          isDisabled={isSaving}
          error={fieldError}
          help={help}
          autoComplete="off"
        />
      </div>
    </ConfirmDialog>
  );
}

export interface UserGroupCreateDialogProps {
  readonly onClose: () => void;
  /** The server-confirmed group (201). */
  readonly onCreated: (group: UserGroup) => void;
  /** Re-reads the list after a refusal that leaves the outcome open (E7). */
  readonly onReload: () => void;
}

/** "Create user group" (UL-5, E1, E2, E3, E7). Mount it while it is open. */
export function UserGroupCreateDialog({ onClose, onCreated, onReload }: UserGroupCreateDialogProps) {
  const { api } = useSession();
  const intl = useIntl();
  return (
    <NameForm
      title={intl.formatMessage({ id: 'admin.userGroups.dialog.createTitle' })}
      description={intl.formatMessage({ id: 'admin.userGroups.dialog.createDescription' })}
      confirmLabel={intl.formatMessage({ id: 'common.action.create' })}
      pendingLabel={intl.formatMessage({ id: 'admin.userGroups.dialog.creating' })}
      initialName=""
      onClose={onClose}
      onRefused={onReload}
      submit={async (name) => {
        if (!api) {
          return noClient();
        }
        const result = await callApi(() => api.client.POST('/user-groups', { body: { name } }));
        return result.ok
          ? { ok: true, done: () => onCreated(result.data) }
          : { ok: false, error: result.error };
      }}
    />
  );
}

export interface UserGroupRenameDialogProps {
  readonly group: UserGroup;
  readonly isGone: boolean;
  readonly onClose: () => void;
  /** The server-confirmed group (200). */
  readonly onSaved: (group: UserGroup) => void;
  readonly onGone: () => void;
  /** Re-reads the group after a refusal (E3, E7). */
  readonly onReload: () => void;
}

/** "Rename user group" (UD-2, E1, E2, E3, E5, E7). Mount it while it is open. */
export function UserGroupRenameDialog({
  group,
  isGone,
  onClose,
  onSaved,
  onGone,
  onReload,
}: UserGroupRenameDialogProps) {
  const { api } = useSession();
  const intl = useIntl();
  // Held from the moment the dialog opened: a live re-read never moves what counts as unchanged.
  const [opened] = useState(group);
  return (
    <NameForm
      title={intl.formatMessage({ id: 'admin.userGroups.dialog.renameTitle' })}
      description={intl.formatMessage({ id: 'admin.userGroups.dialog.renameDescription' })}
      help={
        opened.isDefault
          ? intl.formatMessage({ id: 'admin.userGroups.dialog.defaultHelp' })
          : undefined
      }
      confirmLabel={intl.formatMessage({ id: 'common.action.save' })}
      pendingLabel={intl.formatMessage({ id: 'admin.userGroups.dialog.saving' })}
      initialName={opened.name}
      isGone={isGone}
      onClose={onClose}
      isUnchanged={(trimmed) => trimmed === opened.name}
      onRefused={onReload}
      onGone={onGone}
      submit={async (name) => {
        if (!api) {
          return noClient();
        }
        const result = await callApi(() =>
          api.client.PATCH('/user-groups/{userGroupId}', {
            params: { path: { userGroupId: opened.id } },
            body: { name },
          }),
        );
        return result.ok
          ? { ok: true, done: () => onSaved(result.data) }
          : { ok: false, error: result.error };
      }}
    />
  );
}

export interface UserGroupDeleteDialogProps {
  readonly group: UserGroup;
  readonly isGone: boolean;
  readonly onClose: () => void;
  readonly onGone: () => void;
  /** Re-reads the group; the result says whether it still exists. */
  readonly onReload: () => Promise<RefreshResult<unknown>>;
  /** 204: the owner navigates to the list and toasts. */
  readonly onDeleted: (group: UserGroup) => void;
}

/** "Delete user group" confirmation (UD-3, E3, E4, E5, E7). Mount it while it is open. */
export function UserGroupDeleteDialog({
  group,
  isGone,
  onClose,
  onGone,
  onReload,
  onDeleted,
}: UserGroupDeleteDialogProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const [isDeleting, setIsDeleting] = useState(false);
  const [error, setError] = useState<{ message: string; details?: string } | null>(null);
  const [blocked, setBlocked] = useState<'forbidden' | 'protected' | null>(null);
  const held = useRef(group);
  useEffect(() => {
    held.current = group;
  });

  async function remove() {
    if (!api || isDeleting) {
      return;
    }
    const before = held.current;
    setIsDeleting(true);
    setError(null);
    const result = await callApi(() =>
      api.client.DELETE('/user-groups/{userGroupId}', {
        params: { path: { userGroupId: before.id } },
      }),
    );
    if (result.ok) {
      setIsDeleting(false);
      onDeleted(before);
      return;
    }
    const { error: failure } = result;
    if (failure.kind !== 'network' && failure.code === 'not_found') {
      setIsDeleting(false);
      onGone();
      return;
    }
    if (failure.kind !== 'network' && failure.code === 'forbidden') {
      void refreshMe();
      setBlocked('forbidden');
    }
    if (failure.kind !== 'network' && failure.code === 'default_group_protected') {
      setBlocked('protected');
    }
    // A failure leaves the group as it was; the screen shows only what the re-read returns (E7).
    const again = await onReload();
    setIsDeleting(false);
    if (!again.ok && again.error.code === 'not_found') {
      onGone();
      return;
    }
    setError({
      message: errorTextFor(intl, failure),
      details: apiErrorTexts(intl, failure).detailsText ?? undefined,
    });
  }

  const blockedAlert = isGone
    ? blockedTexts(intl, 'not_found')
    : blocked === 'forbidden'
      ? blockedTexts(intl, 'forbidden')
      : blocked === 'protected' || group.isDefault
        ? { title: catalogueMessage(intl, 'default_group_protected') }
        : null;

  return (
    <ConfirmDialog
      isOpen
      title={intl.formatMessage({ id: 'admin.userGroups.dialog.deleteTitle' }, { name: group.name })}
      description={userGroupDeletionDescription(intl, group)}
      confirmLabel={intl.formatMessage({
        id: isDeleting ? 'admin.userGroups.dialog.deleting' : 'admin.userGroups.detail.deleteHeading',
      })}
      cancelLabel={intl.formatMessage({ id: blockedAlert ? 'common.action.close' : 'common.action.cancel' })}
      isConfirming={isDeleting}
      error={blockedAlert ? null : error}
      blockedAlert={blockedAlert}
      onConfirm={() => void remove()}
      onCancel={onClose}
    />
  );
}
