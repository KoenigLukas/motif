import { useCallback, useEffect, useRef } from 'react';

/** The least time between two reads for stored files. */
const PACE_MS = 1_000;

/**
 * Reads the folder after a stored file: at once for the first, and for those stored meanwhile one more time when
 * that read is done and a second has passed. Many small files would otherwise start a read each, and each would
 * stop the one before.
 */
export function usePacedReread(read: () => Promise<unknown>): () => void {
  const latest = useRef(read);
  const isBusy = useRef(false);
  const isAsked = useRef(false);
  useEffect(() => {
    latest.current = read;
  });
  useEffect(
    () => () => {
      isAsked.current = false;
    },
    [],
  );
  return useCallback(() => {
    isAsked.current = true;
    if (isBusy.current) return;
    isBusy.current = true;
    void (async () => {
      while (isAsked.current) {
        isAsked.current = false;
        await Promise.all([latest.current(), new Promise((resolve) => window.setTimeout(resolve, PACE_MS))]);
      }
      isBusy.current = false;
    })();
  }, []);
}
