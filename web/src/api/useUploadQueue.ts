import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { UploadQueue, type UploadItem, type UploadQueueOptions } from './uploadQueue';

export interface UploadQueueApi {
  readonly items: readonly UploadItem[];
  /** True while a file waits, uploads or waits to be sent again. */
  readonly hasActive: boolean;
  readonly add: UploadQueue['add'];
  readonly addFolders: UploadQueue['addFolders'];
  readonly addFailed: UploadQueue['addFailed'];
  readonly cancel: UploadQueue['cancel'];
  readonly cancelAll: UploadQueue['cancelAll'];
  readonly retry: UploadQueue['retry'];
  readonly clearFinished: UploadQueue['clearFinished'];
}

/**
 * One upload queue for the life of the component. The callbacks in `options` may change on every
 * render. Unmounting does not cancel running uploads: the page decides (its leave guard calls
 * `cancelAll`).
 */
export function useUploadQueue(options: UploadQueueOptions = {}): UploadQueueApi {
  const [queue] = useState(() => new UploadQueue(options));
  useEffect(() => {
    queue.setOptions(options);
  });
  const items = useSyncExternalStore(queue.subscribe, queue.getSnapshot);
  return useMemo(
    () => ({
      items,
      hasActive: items.some((item) => item.state.kind === 'waiting' || item.state.kind === 'uploading' || item.state.kind === 'rateWait'),
      add: queue.add.bind(queue),
      addFolders: queue.addFolders.bind(queue),
      addFailed: queue.addFailed.bind(queue),
      cancel: queue.cancel.bind(queue),
      cancelAll: queue.cancelAll.bind(queue),
      retry: queue.retry.bind(queue),
      clearFinished: queue.clearFinished.bind(queue),
    }),
    [items, queue],
  );
}
