import { useState } from 'react';
import { useIntl } from 'react-intl';
import { type ApiResult, callApi, type Library } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Checkbox, ConfirmDialog } from '../../components';
import { blockingSessionIds, LibraryInUseSessions } from './LibraryInUseSessions';
import { apiErrorTexts } from '../../errors';
import { errorTextFor } from '../shared/errorText';
import styles from './LibraryDialogs.module.css';
import {
  deleteText,
  isForeignClientError,
  libraryInUseMessage,
  libraryRefusedText,
  libraryFieldText,
  libraryBlockedTexts,
  publishAudienceText,
  publishExtraText,
  unpublishText,
} from './libraryText';

export type LibraryAction = 'publish' | 'unpublish' | 'delete';

export interface LibraryActionDialogProps {
  readonly action: LibraryAction;
  /** The library as it was when the dialog opened. */
  readonly library: Library;
  /** The library has left the list (another administrator deleted it, E4). */
  readonly isGone: boolean;
  readonly onClose: () => void;
  /** The server confirmed: the changed library (publish, unpublish) or null (delete). */
  readonly onDone: (library: Library | null) => void;
  /** Re-reads the list: after a 404, a 403, and before a retry after a failure that may have applied (C6, C8). */
  readonly onReload: () => void;
}

const TEXT = {
  publish: {
    title: 'admin.libraries.action.publishTitle',
    confirm: 'admin.libraries.action.publishConfirm',
    pending: 'admin.libraries.action.publishing',
    confirmVariant: 'primary',
  },
  unpublish: {
    title: 'admin.libraries.action.unpublishTitle',
    confirm: 'admin.libraries.action.unpublishConfirm',
    pending: 'admin.libraries.action.unpublishing',
    confirmVariant: 'primary',
  },
  delete: {
    title: 'admin.libraries.action.deleteTitle',
    confirm: 'admin.libraries.action.deleteConfirm',
    pending: 'admin.libraries.action.deleting',
    confirmVariant: 'destructive',
  },
} as const;

/** "Publish library Music?" (LB-11), "Unpublish library Music?" (LB-12), "Delete library Music?" (LB-13). Mount it while open. */
export function LibraryActionDialog({
  action,
  library,
  isGone,
  onClose,
  onDone,
  onReload,
}: LibraryActionDialogProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const [opened] = useState(library);
  const [isPending, setIsPending] = useState(false);
  const [gone, setGone] = useState(false);
  const [forbidden, setForbidden] = useState(false);
  /** The blocking sessions of the last `library_in_use` refusal (D-207), or null without one. */
  const [inUse, setInUse] = useState<readonly string[] | null>(null);
  const [filesConfirmed, setFilesConfirmed] = useState(false);
  // The server asked for the confirmation of a library the list showed as a typed path: show it in place.
  const [serverAsked, setServerAsked] = useState(false);
  const [failure, setFailure] = useState<{ message: string; details?: string; lost: boolean } | null>(
    null,
  );
  const text = TEXT[action];
  const name = opened.name;
  const needsFilesCheck = action === 'delete' && (opened.serverCreated === true || serverAsked);

  async function run() {
    if (!api || isPending) {
      return;
    }
    setIsPending(true);
    setFailure(null);
    setInUse(null);
    let result: ApiResult<Library | null>;
    if (action === 'publish') {
      result = await callApi(() =>
        api.client.POST('/libraries/{libraryId}/publish', {
          params: { path: { libraryId: opened.id } },
          body: { audienceAcknowledged: true },
        }),
      );
    } else if (action === 'unpublish') {
      result = await callApi(() =>
        api.client.PATCH('/libraries/{libraryId}', {
          params: { path: { libraryId: opened.id } },
          body: { published: false },
        }),
      );
    } else {
      const deleted = await callApi(() =>
        api.client.DELETE('/libraries/{libraryId}', {
          // Only a server-created library takes the parameter; the other kind never sends it (LB-13).
          params: { path: { libraryId: opened.id }, ...(needsFilesCheck ? { query: { deleteFiles: true } } : {}) },
        }),
      );
      result = deleted.ok ? { ok: true, data: null, status: deleted.status } : deleted;
    }
    setIsPending(false);
    if (result.ok) {
      onDone(result.data);
      return;
    }
    const { error } = result;
    const code = error.kind === 'network' ? undefined : error.code;
    if (code === 'not_found') {
      setGone(true);
      onReload();
      return;
    }
    if (code === 'forbidden') {
      void refreshMe();
      setForbidden(true);
      onReload();
      return;
    }
    if (code === 'library_in_use') {
      setInUse(blockingSessionIds(error));
      return;
    }
    if (error.kind !== 'network' && code === 'validation_failed' && error.details.fields?.some((entry) => entry.field === 'deleteFiles')) {
      // The server says the files need the confirmation: re-read the list and show the checkbox in place.
      setServerAsked(true);
      onReload();
      setFailure({ message: libraryFieldText(intl, 'deleteFilesRequired'), lost: false });
      return;
    }
    // No answer, 5xx and others: the call may have been applied, so re-read before a retry.
    onReload();
    setFailure({
      message: isForeignClientError(error) ? libraryRefusedText(intl) : errorTextFor(intl, error),
      details: apiErrorTexts(intl, error).detailsText ?? undefined,
      lost: error.kind === 'network',
    });
  }

  const blocked = libraryBlockedTexts(intl);
  const blockedAlert = isGone || gone
    ? { title: blocked.gone, body: intl.formatMessage({ id: 'admin.libraries.closeBody' }) }
    : forbidden
      ? { title: blocked.forbidden, body: blocked.forbiddenAction }
      : null;

  const extra = action === 'publish' ? publishExtraText(intl, opened) : null;
  const retryLabel = inUse
    ? intl.formatMessage({ id: 'common.action.tryAgain' })
    : failure
      ? intl.formatMessage({ id: failure.lost ? 'common.action.retry' : 'common.action.tryAgain' })
      : null;

  return (
    <ConfirmDialog
      isOpen
      title={intl.formatMessage({ id: text.title }, { name })}
      description={
        <>
          <p className={styles.paragraph}>
            {action === 'publish'
              ? publishAudienceText(intl, name)
              : action === 'unpublish'
                ? unpublishText(intl, name)
                : deleteText(intl, name, needsFilesCheck)}
          </p>
          {extra ? <p className={styles.paragraph}>{extra}</p> : null}
        </>
      }
      confirmLabel={isPending ? intl.formatMessage({ id: text.pending }) : (retryLabel ?? intl.formatMessage({ id: text.confirm }))}
      cancelLabel={intl.formatMessage({ id: blockedAlert || inUse ? 'common.action.close' : 'common.action.cancel' })}
      confirmVariant={text.confirmVariant}
      isConfirmDisabled={needsFilesCheck && !filesConfirmed}
      isConfirming={isPending}
      blockedAlert={blockedAlert}
      error={
        blockedAlert
          ? null
          : inUse
            ? { message: libraryInUseMessage(intl, name) }
            : failure
      }
      onConfirm={() => void run()}
      onCancel={onClose}
    >
      {needsFilesCheck && !blockedAlert ? (
        <Checkbox isSelected={filesConfirmed} onChange={setFilesConfirmed} isDisabled={isPending}>
          {intl.formatMessage({ id: 'admin.libraries.action.deleteFilesCheck' }, { name })}
        </Checkbox>
      ) : null}
      {inUse && !blockedAlert ? (
        <LibraryInUseSessions key={inUse.join()} name={name} sessionIds={inUse} />
      ) : null}
    </ConfirmDialog>
  );
}
