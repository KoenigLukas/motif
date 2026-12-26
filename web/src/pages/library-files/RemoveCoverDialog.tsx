import { useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi } from '../../api';
import { useSession } from '../../session/SessionContext';
import { ConfirmDialog } from '../../components';
import { actionErrorText, rightsOrWritabilityLost } from './libraryFilesText';

export interface RemoveCoverDialogProps {
  readonly libraryId: string;
  /** The item ID of the folder image (`coverItemId` of a folder with `coverKind: image`). */
  readonly coverItemId: string;
  readonly folderName: string;
  readonly onClose: () => void;
  readonly onRemoved: () => void;
  /** A refusal after which the page re-reads the library and the folder. */
  readonly onReload: (rightsChanged: boolean) => void;
}

/** "Remove the cover image of Live?" (LF-4; refusals E5, E9, E11). Mount it while open. */
export function RemoveCoverDialog({ libraryId, coverItemId, folderName, onClose, onRemoved, onReload }: RemoveCoverDialogProps) {
  const intl = useIntl();
  const { api } = useSession();
  const [isPending, setIsPending] = useState(false);
  const [failure, setFailure] = useState<{ message: string; details?: string } | null>(null);

  async function run() {
    if (!api || isPending) {
      return;
    }
    setIsPending(true);
    setFailure(null);
    const result = await callApi(() =>
      api.client.DELETE('/libraries/{libraryId}/items/{itemId}', {
        params: { path: { libraryId, itemId: coverItemId } },
      }),
    );
    setIsPending(false);
    if (result.ok) {
      onRemoved();
      return;
    }
    const { error } = result;
    setFailure(actionErrorText(intl, error));
    if (rightsOrWritabilityLost(error) || (error.kind !== 'network' && error.code === 'not_found')) {
      onReload(rightsOrWritabilityLost(error));
    }
  }

  return (
    <ConfirmDialog
      isOpen
      title={intl.formatMessage({ id: 'libraries.files.removeCoverTitle' }, { name: folderName })}
      description={intl.formatMessage({ id: 'libraries.files.removeCoverBody' })}
      confirmLabel={intl.formatMessage({ id: isPending ? 'libraries.files.removingCover' : 'libraries.files.removeCover' })}
      cancelLabel={intl.formatMessage({ id: failure ? 'common.action.close' : 'common.action.cancel' })}
      isConfirming={isPending}
      error={failure}
      onConfirm={() => void run()}
      onCancel={onClose}
    />
  );
}
