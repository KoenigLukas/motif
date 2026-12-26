import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type LibraryEntry, type LibraryFolder, type LibrarySort } from '../../api';
import { useLatest } from '../../hooks/useTimers';
import { useSession } from '../../session/SessionContext';
import { normalizeNetworkError } from '../../errors';
import { actionErrorText, rightsOrWritabilityLost, type ActionErrorText } from './libraryFilesText';

export interface OrderError extends ActionErrorText {
  /** The mount is unavailable (E10): the same order can be sent again. */
  readonly retryable: boolean;
}

export interface FolderOrder {
  /** The open folder as the user arranged it: the read one, in the order on its way to the server. */
  readonly folder: LibraryFolder | null;
  /** A save or a reset is in flight. */
  readonly isSaving: boolean;
  /** A reset is in flight: moves wait for its order. */
  readonly isResetting: boolean;
  readonly error: OrderError | null;
  readonly clearError: () => void;
  /**
   * Shows the folder in the given order at once and saves it whole (LF-12, LF-13). A move made during a save
   * goes out after it; only the newest order is sent. Resolves the folder of the last answer; a refusal
   * brings the read order back and resolves null. `onLateFailure` tells it once another folder is open.
   */
  readonly save: (next: readonly LibraryEntry[], onLateFailure: (failure: ActionErrorText) => void) => Promise<LibraryFolder | null>;
  /** Sends an empty list: the folder follows names again (LF-14). Resolves the failure text or null. */
  readonly reset: () => Promise<ActionErrorText | null>;
}

/** The folder with its entries in the order of `ids`; as it is when it holds other entries by now. */
function arranged(folder: LibraryFolder, ids: readonly string[]): LibraryFolder {
  const byId = new Map(folder.entries.map((entry) => [entry.itemId, entry]));
  const entries = ids.flatMap((id) => byId.get(id) ?? []);
  return entries.length === folder.entries.length && ids.length === entries.length ? { ...folder, entries } : folder;
}

interface Options {
  readonly libraryId: string;
  readonly folderId: string | null;
  /** The sort the page shows; the answer to a move belongs to `default` only. */
  readonly sort: LibrarySort;
  /** The open folder as last read. */
  readonly folder: LibraryFolder | null;
  /** Puts the folder the server answered with in place of the rows shown. */
  readonly replace: (folder: LibraryFolder) => void;
  /** A refusal after which the page re-reads the library and the folder. */
  readonly onReload: (rightsChanged: boolean) => void;
}

/**
 * `setLibraryFolderOrder` for the open folder. A move shows at once and the returned `LibraryFolder` takes
 * its place with the answer (ADR 0145). Every save sends the whole folder (design open question 2), so of
 * the moves made during a save only the last order goes out.
 */
export function useFolderOrder({ libraryId, folderId, sort, folder: read, replace, onReload }: Options): FolderOrder {
  const intl = useIntl();
  const { api } = useSession();
  const [saving, setSaving] = useState<'order' | 'reset' | null>(null);
  const [wanted, setWanted] = useState<readonly string[] | null>(null);
  /** The running save of each folder, with the newest order asked for since; a save goes on when another folder opens. */
  const saves = useRef(new Map<string, { waiting: readonly string[] | null; answer: Promise<LibraryFolder | null> }>());
  const [error, setError] = useState<OrderError | null>(null);
  const sortNow = useLatest(sort);
  const resetting = useRef<string | null>(null);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  // Another folder: nothing of the last one is kept, and an answer for it is not shown.
  const scope = `${libraryId}|${folderId ?? ''}`;
  const scopeNow = useRef(scope);
  useEffect(() => {
    scopeNow.current = scope;
  }, [scope]);
  const [heldScope, setHeldScope] = useState(scope);
  if (heldScope !== scope) {
    setHeldScope(scope);
    setSaving(null);
    setWanted(null);
    setError(null);
  }
  const folder = useMemo(() => (read && wanted && read.sort === 'default' ? arranged(read, wanted) : read), [read, wanted]);

  const send = useCallback(
    async (itemIds: string[]) => {
      if (!api) {
        return null;
      }
      return callApi(() =>
        api.client.PUT('/libraries/{libraryId}/order', {
          params: { path: { libraryId } },
          body: { folderId, itemIds },
        }),
      );
    },
    [api, libraryId, folderId],
  );

  const failureText = useCallback(
    (failure: Parameters<typeof actionErrorText>[1]): ActionErrorText => {
      const changed =
        failure.kind !== 'network' &&
        failure.code === 'validation_failed' &&
        failure.details.fields?.some((f) => f.field.replace(/^\//, '') === 'itemIds');
      if (changed) {
        return { message: intl.formatMessage({ id: 'libraries.files.orderChanged' }) };
      }
      return actionErrorText(intl, failure);
    },
    [intl],
  );

  // No session to send with: the generic connection text.
  const connectionText = useCallback((): ActionErrorText => actionErrorText(intl, normalizeNetworkError()), [intl]);

  const save = useCallback(
    (next: readonly LibraryEntry[], onLateFailure: (failure: ActionErrorText) => void): Promise<LibraryFolder | null> => {
      const startedIn = scopeNow.current;
      const isShown = () => alive.current && scopeNow.current === startedIn;
      const ids = next.map((entry) => entry.itemId);
      if (resetting.current === startedIn) {
        return Promise.resolve(null);
      }
      setWanted(ids);
      setSaving('order');
      const running = saves.current.get(startedIn);
      if (running) {
        running.waiting = ids;
        return running.answer;
      }
      setError(null);
      const own = { waiting: null as readonly string[] | null, answer: Promise.resolve<LibraryFolder | null>(null) };
      const run = async (): Promise<LibraryFolder | null> => {
        let folder: LibraryFolder | null = null;
        for (let order: readonly string[] | null = ids; order; order = own.waiting) {
          own.waiting = null;
          const result = await send([...order]);
          if (result?.ok) {
            folder = result.data;
            if (isShown() && sortNow.current === 'default') replace(result.data);
            continue;
          }
          folder = null;
          const failure = result ? failureText(result.error) : connectionText();
          const code = !result || result.error.kind === 'network' ? null : result.error.code;
          if (!isShown()) {
            onLateFailure(failure);
          } else {
            setError({ ...failure, retryable: code === 'library_unavailable' });
            if (result && (rightsOrWritabilityLost(result.error) || code === 'not_found' || code === 'validation_failed' || code === 'library_unavailable')) {
              onReload(rightsOrWritabilityLost(result.error));
            }
          }
          break;
        }
        saves.current.delete(startedIn);
        if (isShown()) {
          setSaving(null);
          setWanted(null);
        }
        return folder;
      };
      saves.current.set(startedIn, own);
      own.answer = run();
      return own.answer;
    },
    [send, sortNow, replace, failureText, connectionText, onReload],
  );

  const reset = useCallback(async () => {
    const startedIn = scopeNow.current;
    if (saves.current.has(startedIn) || resetting.current !== null) {
      return { message: intl.formatMessage({ id: 'libraries.files.orderBusy' }) };
    }
    if (!api) {
      return connectionText();
    }
    resetting.current = startedIn;
    setSaving('reset');
    const result = await send([]);
    resetting.current = null;
    const isShown = alive.current && scopeNow.current === startedIn;
    if (isShown) {
      setSaving(null);
    }
    if (result?.ok) {
      if (isShown) {
        replace(result.data);
      }
      return null;
    }
    if (!result) {
      return connectionText();
    }
    const text = failureText(result.error);
    const code = result.error.kind === 'network' ? null : result.error.code;
    if (rightsOrWritabilityLost(result.error) || code === 'not_found' || code === 'validation_failed') {
      onReload(rightsOrWritabilityLost(result.error));
    }
    return text;
  }, [api, send, replace, failureText, connectionText, onReload, intl]);

  return {
    folder,
    isSaving: saving !== null,
    isResetting: saving === 'reset',
    error,
    clearError: () => setError(null),
    save,
    reset,
  };
}
