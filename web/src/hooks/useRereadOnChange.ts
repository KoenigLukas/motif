import { useEffect, useRef } from 'react';

/** Reads again when what is asked for changes; the first read is the resource's own. */
export function useRereadOnChange(asked: string, refresh: () => Promise<unknown>): void {
  const last = useRef(asked);
  useEffect(() => {
    if (last.current === asked) return;
    last.current = asked;
    void refresh();
  }, [asked, refresh]);
}
