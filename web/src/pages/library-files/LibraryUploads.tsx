import { useMemo } from 'react';
import { type UploadQueue, useUploadItems } from '../../api';
import { UploadList } from '../../components';

interface LibraryUploadsProps {
  readonly queue: UploadQueue;
  readonly libraryId: string;
  /** The finished rows were taken away. */
  readonly onCleared: () => void;
}

/** The uploads into one library: only this part of the page follows each step of a file. */
export function LibraryUploads({ queue, libraryId, onCleared }: LibraryUploadsProps) {
  const items = useUploadItems(queue);
  // The finished rows of another library stay with it.
  const own = useMemo(() => items.filter((item) => item.target.libraryId === libraryId), [items, libraryId]);
  return (
    <UploadList
      items={own}
      onCancel={queue.cancel}
      onRetry={queue.retry}
      onClearFinished={() => {
        queue.clearFinished();
        onCleared();
      }}
    />
  );
}
