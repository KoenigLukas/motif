import { useEffect, useState, useSyncExternalStore } from 'react';
import { UploadQueue, type UploadItem, type UploadQueueOptions } from './uploadQueue';

/**
 * One upload queue for the life of the component. The callbacks in `options` may change on every
 * render. The component does not render again while files upload: what shows the rows reads them
 * with `useUploadItems`, so a step of one file draws the list and not the page around it.
 * Unmounting does not cancel running uploads: the page decides (its leave guard calls `cancelAll`).
 */
export function useUploadQueue(options: UploadQueueOptions = {}): UploadQueue {
  const [queue] = useState(() => new UploadQueue(options));
  useEffect(() => {
    queue.setOptions(options);
  });
  return queue;
}

/** The rows of a queue, for the component that shows them. */
export function useUploadItems(queue: UploadQueue): readonly UploadItem[] {
  return useSyncExternalStore(queue.subscribe, queue.getSnapshot);
}

/** True while a file waits, uploads or waits to be sent again; renders only when that changes. */
export function useUploadsActive(queue: UploadQueue): boolean {
  return useSyncExternalStore(queue.subscribe, queue.hasActive);
}
