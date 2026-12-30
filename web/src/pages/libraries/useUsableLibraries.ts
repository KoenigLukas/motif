import { useCallback, useState } from 'react';
import { callApi, type Library, noClient } from '../../api';
import { useSession } from '../../session/SessionContext';
import { type NormalizedApiError } from '../../errors';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';

/**
 * A library a user can start from (browse-library BL-1): published and, when the field is
 * present (administrators), enabled. Decided by the data, never by `Me.isAdmin`.
 */
export function isUsableLibrary(library: Library): boolean {
  if (library.published) {
    return library.enabled !== false;
  }
  // FEAT-021: a caller with Use through a grant also starts from an unpublished library. The
  // administrator's view (`enabled` present) keeps listing the published ones only.
  return library.enabled === undefined && library.rights.use;
}

/**
 * An unpublished library an administrator can publish where music is chosen (browse-library BL-4a): nothing
 * plays from it yet, so it is shown but not usable. Decided by the data: only administrators get `enabled`.
 */
export function isPublishableLibrary(library: Library): boolean {
  return !library.published && library.enabled === true;
}

export type UsableLibrariesStatus =
  /** The first read is running. The Files source is not offered yet and shows nothing. */
  | 'loading'
  /** At least one usable or publishable library: offer the Files source. */
  | 'offered'
  /** `403`, or none usable or publishable, or an empty list: no Files option and no message. */
  | 'not-offered'
  /** No answer or `5xx`: the Files option shows disabled with "Libraries could not be loaded." and Retry. */
  | 'failed';

export interface UsableLibraries {
  readonly status: UsableLibrariesStatus;
  /** Every library the call returned (administrators: all of them), in server order. */
  readonly libraries: readonly Library[];
  /** The usable ones, in server order. */
  readonly usable: readonly Library[];
  /** The usable and the publishable ones, in server order: what a switch between libraries shows. */
  readonly listed: readonly Library[];
  /** True once a read answered `403 forbidden`: the user lost the library right (E3). */
  readonly forbidden: boolean;
  /** The error of a failed first read. */
  readonly error: NormalizedApiError | null;
  /** Reads again with the loading state (Retry). */
  readonly retry: () => void;
  /** Reads again silently (no loading state); the fresh list, or null when the read failed (the old list stays). */
  readonly refresh: () => Promise<readonly Library[] | null>;
}

const NONE: readonly Library[] = [];

/**
 * "Usable libraries" for the Files source (FR-AUDIO-013, browse-library BL-1, E4, E5): reads
 * `listLibraries` once when the host mounts and again on `library` and `rights` events and on a
 * resync. The host decides what to show from `status`.
 */
export function useUsableLibraries(): UsableLibraries {
  const { api, held } = useSession();
  const [forbidden, setForbidden] = useState(false);
  const resource = useResource<readonly Library[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/libraries', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  }, held.list('libraries'));
  const { refresh: read, retry: retryRead, state } = resource;

  const track = useCallback(async () => {
    const result = await read();
    if (!('superseded' in result && result.superseded)) {
      setForbidden(!result.ok && result.error.code === 'forbidden');
    }
    return result;
  }, [read]);

  useLiveRead({ resourceTypes: ['library', 'rights'], read: track });

  const retry = useCallback(() => {
    setForbidden(false);
    retryRead();
  }, [retryRead]);
  const refresh = useCallback(async () => {
    const result = await track();
    return result.ok ? result.data : null;
  }, [track]);

  const libraries = state.status === 'ready' ? state.data : NONE;
  const usable = libraries.filter(isUsableLibrary);
  const listed = libraries.filter((library) => isUsableLibrary(library) || isPublishableLibrary(library));
  const firstForbidden =
    state.status === 'error' && state.error.code === 'forbidden';
  const status: UsableLibrariesStatus =
    forbidden || firstForbidden
      ? 'not-offered'
      : state.status === 'loading'
        ? 'loading'
        : state.status === 'error'
          ? 'failed'
          : listed.length > 0
            ? 'offered'
            : 'not-offered';
  return {
    status,
    libraries,
    usable,
    listed,
    forbidden: forbidden || firstForbidden,
    error: state.status === 'error' ? state.error : null,
    retry,
    refresh,
  };
}
