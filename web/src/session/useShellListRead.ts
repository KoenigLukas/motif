import { useCallback } from 'react';
import type { ApiResult } from '../api';
import type { SessionCore, ShellListSlot } from './useSessionStore';

/** Reads the list for a boot epoch; null when superseded. */
export type ShellListRead<TList> = (
  epoch: number,
  silent?: boolean,
) => Promise<ApiResult<TList> | null>;

/**
 * One shell list read (listPlaybackSessions or listPendingSpeakers) for the current epoch. A
 * silent read (live updates, N1) sets no loading state and keeps the held data and error on
 * failure (E14). `refresh` is the visible re-read of a signed-in shell.
 */
export function useShellListRead<TList>(core: SessionCore, slot: ShellListSlot<TList>) {
  const { abortRef, visibleReadRef, lastSilentErrorRef } = slot;
  const read = useCallback<ShellListRead<TList>>(
    async (epoch, silent = false) => {
      const client = core.apiRef.current;
      if (!client) {
        return null;
      }

      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;

      // A silent read that supersedes a visible one takes over its error reporting.
      const visible = !silent || visibleReadRef.current;
      visibleReadRef.current = visible;
      if (!silent) {
        slot.setIsLoading(true);
        slot.setError(null);
      }

      const result = await slot.read(client, controller.signal);
      if (controller.signal.aborted || core.bootEpochRef.current !== epoch) {
        return null;
      }

      slot.setIsLoading(false);
      visibleReadRef.current = false;

      if (result.ok) {
        slot.apply(result.data);
        slot.setError(null);
        return result;
      }

      if (result.error.code === 'database_unavailable') {
        core.enterNotReadyRef.current(result.error.details.retryAfterSeconds);
        return result;
      }
      if (result.error.code === 'unauthenticated') {
        core.handleSessionEndedRef.current('unauthenticated');
        return result;
      }
      if (result.error.code === 'forbidden') {
        core.handleForbiddenRef.current(slot.operationPath);
      }

      if (visible) {
        slot.setError(result.error);
      } else {
        lastSilentErrorRef.current = result.error;
      }
      return result;
    },
    [core, slot, abortRef, visibleReadRef, lastSilentErrorRef],
  );

  const refresh = useCallback(async () => {
    if (core.bootPhaseRef.current !== 'authenticated') {
      return;
    }
    await read(core.bootEpochRef.current);
  }, [core, read]);

  return { read, refresh };
}
