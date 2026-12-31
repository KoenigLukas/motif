import { useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type LibraryEntry } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, Link } from '../../components';
import { actionErrorText, rightsOrWritabilityLost } from './libraryFilesText';

export interface DeleteEntryDialogProps {
  readonly libraryId: string;
  readonly entry: Pick<LibraryEntry, 'itemId' | 'name' | 'type'>;
  /** Said in place of the general words, for example where the file lies. */
  readonly description?: string;
  readonly onClose: () => void;
  readonly onDeleted: () => void;
  /** A refusal after which the page re-reads the library and the folder. */
  readonly onReload: (rightsChanged: boolean) => void;
}

/** "Delete So What.flac?" for a file, an unsupported entry or an empty folder (LF-11, E5, E9, E11, E14, E15). Mount it while open. */
export function DeleteEntryDialog({ libraryId, entry, description, onClose, onDeleted, onReload }: DeleteEntryDialogProps) {
  const intl = useIntl();
  const { api } = useSession();
  const [isPending, setIsPending] = useState(false);
  const [inUse, setInUse] = useState(false);
  const [failure, setFailure] = useState<{ message: string; details?: string } | null>(null);
  const isFolder = entry.type === 'folder';
  const name = entry.name;

  async function run() {
    if (!api || isPending) {
      return;
    }
    setIsPending(true);
    setFailure(null);
    setInUse(false);
    const result = await callApi(() =>
      api.client.DELETE('/libraries/{libraryId}/items/{itemId}', {
        params: { path: { libraryId, itemId: entry.itemId } },
      }),
    );
    setIsPending(false);
    if (result.ok) {
      onDeleted();
      return;
    }
    const { error } = result;
    const code = error.kind === 'network' ? null : error.code;
    if (code === 'library_in_use') {
      setInUse(true);
      setFailure({ message: intl.formatMessage({ id: 'libraries.files.inUse' }, { name }) });
      return;
    }
    if (code === 'validation_failed' && error.kind !== 'network' && error.details.fields?.some((f) => f.field.replace(/^\//, '') === 'itemId' && f.problem === 'not_empty')) {
      setFailure({ message: intl.formatMessage({ id: 'libraries.files.notEmpty' }, { name }) });
      return;
    }
    setFailure(actionErrorText(intl, error));
    if (rightsOrWritabilityLost(error) || code === 'not_found') {
      onReload(rightsOrWritabilityLost(error));
    }
  }

  return (
    <ConfirmDialog
      isOpen
      title={intl.formatMessage({ id: 'libraries.files.deleteTitle' }, { name })}
      description={description ?? intl.formatMessage({ id: isFolder ? 'libraries.files.deleteFolderBody' : 'libraries.files.deleteFileBody' })}
      confirmLabel={intl.formatMessage({
        id: isPending ? 'libraries.files.deleting' : isFolder ? 'libraries.files.deleteFolder' : 'libraries.files.deleteFile',
      })}
      cancelLabel={intl.formatMessage({ id: failure && !inUse ? 'common.action.close' : 'common.action.cancel' })}
      isConfirming={isPending}
      error={failure}
      onConfirm={() => void run()}
      onCancel={onClose}
    >
      {inUse ? (
        <p>
          {intl.formatMessage({ id: 'libraries.files.inUseAction' })}{' '}
          <Link variant="inline" href="/playback">
            {intl.formatMessage({ id: 'libraries.files.openPlayback' })}
          </Link>
        </p>
      ) : null}
    </ConfirmDialog>
  );
}
