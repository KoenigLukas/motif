import { useCallback, useEffect, useRef, useState } from 'react';
import { callApi, type LibraryFolder, type LibrarySort, noClient } from '../../api';
import { useHeldAnswer } from '../../hooks/useHeldAnswer';
import { useSession } from '../../session/SessionContext';
import { bringsCovers, useCoverReread } from '../../hooks/useCoverReread';
import { type NormalizedApiError } from '../../errors';
import type { RefreshResult } from '../../hooks/useResource';

export type FolderState =
  | { readonly status: 'loading' }
  | { readonly status: 'error'; readonly error: NormalizedApiError }
  | { readonly status: 'ready'; readonly folder: LibraryFolder };

export interface FolderListing {
  readonly state: FolderState;
  /** Shows the loading state again and reads (Retry). */
  readonly retry: () => void;
  /** Reads without a loading state; a failed read keeps the rows shown (FR-APP-006). */
  readonly refresh: () => Promise<RefreshResult<LibraryFolder>>;
  /** Puts a folder the server just returned (the answer of a write) in place of the rows shown, without a read. */
  readonly replace: (folder: LibraryFolder) => void;
  /** The last read failed while the rows of an earlier read stay on screen; null after a good read. `sort` is the sort that was asked for. */
  readonly readFailure: { readonly sort: LibrarySort; readonly error: NormalizedApiError } | null;
}

interface Held {
  readonly key: string;
  readonly state: Exclude<FolderState, { status: 'loading' }>;
}

/**
 * One folder of a library (`browseLibrary`, `sort` omitted for the default). Opening another folder
 * or library shows the loading state, or what was last read of it in this tab; `refresh` is the silent re-read for events, after a write and
 * after a sort change (the rows shown meanwhile carry their own `sort`, so the page can tell). While
 * covers are still missing it reads again by itself (`useCoverReread`).
 */
export function useFolderListing(libraryId: string, folderId: string | null, sort: LibrarySort = 'default'): FolderListing {
  const { api, held: heldAnswers } = useSession();
  const key = `${libraryId}|${folderId ?? ''}`;
  const answers = heldAnswers.folders;
  const [held, setHeld] = useState<Held | null>(null);
  const [readFailure, setReadFailure] = useState<FolderListing['readFailure']>(null);
  const epoch = useRef(0);
  const controller = useRef<AbortController | null>(null);
  const running = useRef(0);
  const ask = useHeldAnswer(answers.of(`${key}|${sort}`), key);

  /** `isQuiet`: a read for missing covers, whose failure changes nothing. */
  const run = useCallback(async (isQuiet = false): Promise<RefreshResult<LibraryFolder>> => {
    if (!api) {
      return noClient();
    }
    epoch.current += 1;
    const mine = epoch.current;
    controller.current?.abort();
    const abort = new AbortController();
    controller.current = abort;
    running.current += 1;
    const turn = ask();
    const result = await callApi(() =>
      api.client.GET('/libraries/{libraryId}/items', {
        params: {
          path: { libraryId },
          query: { ...(folderId === null ? {} : { folderId }), ...(sort === 'default' ? {} : { sort }) },
        },
        signal: abort.signal,
      }),
    ).finally(() => (running.current -= 1));
    if (abort.signal.aborted || epoch.current !== mine) {
      return { ...result, superseded: true };
    }
    if (isQuiet && !result.ok) {
      return result;
    }
    setReadFailure(result.ok ? null : { sort, error: result.error });
    if (result.ok) {
      const folder = turn.accept(result.data);
      setHeld((previous) => (previous?.key === key && previous.state.status === 'ready' && previous.state.folder === folder ? previous : { key, state: { status: 'ready', folder } }));
      return result;
    }
    const keeps = turn.keepsAfter(result.error);
    const before = answers.get(`${key}|${sort}`);
    setHeld((previous) => {
      if (keeps && previous?.key === key && previous.state.status === 'ready') return previous;
      return { key, state: before ? { status: 'ready', folder: before } : { status: 'error', error: result.error } };
    });
    return result;
  }, [api, libraryId, folderId, sort, key, answers, ask]);

  useEffect(() => {
    void run();
    return () => {
      epoch.current += 1;
      controller.current?.abort();
    };
  }, [run]);

  const retry = useCallback(() => {
    setHeld(null);
    void run();
  }, [run]);

  const replace = useCallback(
    (folder: LibraryFolder) => {
      // The answer is newer than any read still on its way.
      epoch.current += 1;
      controller.current?.abort();
      setReadFailure(null);
      setHeld({ key, state: { status: 'ready', folder: ask(answers.of(`${key}|${folder.sort}`)).accept(folder) } });
    },
    [key, answers, ask],
  );

  const own = held?.key === key ? held.state : null;
  // Opened before, in this sort: it shows at once and is read again (ADR 0170).
  const before = own === null || (own.status === 'ready' && own.folder.sort !== sort) ? answers.get(`${key}|${sort}`) : undefined;
  const state: FolderState = before ? { status: 'ready', folder: before } : (own ?? { status: 'loading' });
  // Not while another sort is on its way: its own answer says whether covers are missing.
  const incomplete = state.status === 'ready' && state.folder.sort === sort && state.folder.coversIncomplete === true;
  const restartCovers = useCoverReread(`${key}|${sort}`, incomplete, async () => {
    if (running.current > 0) return 'busy';
    const before = state.status === 'ready' ? state.folder : undefined;
    const result = await run(true);
    // A newer read took over: its answer decides.
    if (result.superseded) return 'busy';
    if (!result.ok) return 'failed';
    if (result.data.coversIncomplete !== true) return 'done';
    return bringsCovers(before, result.data) ? 'covers' : 'none';
  });

  const refresh = useCallback(async () => {
    const result = await run();
    if (result.ok && !result.superseded && result.data.coversIncomplete === true) restartCovers();
    return result;
  }, [run, restartCovers]);

  return { state, retry, refresh, replace, readFailure };
}
