import { useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog, TextField } from '../../components';
import { actionErrorText, nameCheck, nameErrorCode, rightsOrWritabilityLost } from './libraryFilesText';

export interface NewFolderDialogProps {
  readonly libraryId: string;
  /** The open folder; null for the library root. */
  readonly parentFolderId: string | null;
  /** The names of the folders from the library root to the open folder (empty at the root), for the 192-byte path check. */
  readonly parentPath?: readonly string[];
  readonly onClose: () => void;
  /** The server created the folder. */
  readonly onCreated: (itemId: string, name: string) => void;
  /** A refusal after which the page re-reads the library (read-only, rights, gone). */
  readonly onReload: (rightsChanged: boolean) => void;
}

/** "New folder" (LF-10, E1, E5, E8, E9, E10, E11). Mount it while open. */
export function NewFolderDialog({ libraryId, parentFolderId, parentPath = [], onClose, onCreated, onReload }: NewFolderDialogProps) {
  const intl = useIntl();
  const { api } = useSession();
  const inputRef = useRef<HTMLInputElement>(null);
  const [name, setName] = useState('');
  const [fieldError, setFieldError] = useState<string | undefined>();
  const [failure, setFailure] = useState<{ message: string; details?: string } | null>(null);
  const [isPending, setIsPending] = useState(false);

  async function create() {
    const trimmed = name.trim();
    const problem = nameCheck(intl, trimmed, parentPath);
    if (problem) {
      setFieldError(problem);
      inputRef.current?.focus();
      return;
    }
    if (!api || isPending) {
      return;
    }
    setIsPending(true);
    setFieldError(undefined);
    setFailure(null);
    const result = await callApi(() =>
      api.client.POST('/libraries/{libraryId}/folders', {
        params: { path: { libraryId } },
        body: { parentFolderId, name: trimmed },
      }),
    );
    setIsPending(false);
    if (result.ok) {
      onCreated(result.data.itemId, result.data.name);
      return;
    }
    const { error } = result;
    if (error.kind !== 'network' && error.code === 'name_taken') {
      setFieldError(intl.formatMessage({ id: 'libraries.files.nameTaken' }, { name: trimmed }));
      inputRef.current?.focus();
      return;
    }
    const problemCode = nameErrorCode(error);
    if (problemCode !== null) {
      setFieldError(
        // A refusal the client did not predict covers both E8 cases (characters and length).
        intl.formatMessage({ id: problemCode === 'required' ? 'libraries.files.nameEmpty' : 'libraries.files.nameRefused' }),
      );
      inputRef.current?.focus();
      return;
    }
    setFailure(actionErrorText(intl, error));
    if (rightsOrWritabilityLost(error) || (error.kind !== 'network' && error.code === 'not_found')) {
      onReload(rightsOrWritabilityLost(error));
    }
  }

  return (
    <ConfirmDialog
      isOpen
      title={intl.formatMessage({ id: 'libraries.files.newFolderTitle' })}
      description=""
      confirmLabel={intl.formatMessage({ id: isPending ? 'libraries.files.creating' : 'libraries.files.create' })}
      confirmVariant="primary"
      isConfirming={isPending}
      error={failure}
      initialFocusRef={inputRef}
      onConfirm={() => void create()}
      onCancel={onClose}
    >
      <TextField
        ref={inputRef}
        label={intl.formatMessage({ id: 'libraries.files.nameLabel' })}
        help={intl.formatMessage({ id: 'libraries.files.nameHint' })}
        value={name}
        onChange={(value) => {
          setName(value);
          setFieldError(undefined);
        }}
        error={fieldError}
        autoComplete="off"
        isDisabled={isPending}
      />
    </ConfirmDialog>
  );
}
