import { createContext, useContext, useEffect, useRef, type ReactNode } from 'react';
import { callApi, noClient } from '../../../api';
import { useLiveRead } from '../../../hooks/useLiveRead';
import { useResource } from '../../../hooks/useResource';
import { useSession } from '../../../session/SessionContext';

const SeesLibraryContext = createContext<boolean | null>(null);

/**
 * Whether this user has the Library (FR-APP-017, D-244): administrators always; everyone else when they
 * may use at least one library of `listLibraries`. The list is read only for non-administrators and
 * again on `library` and `rights` events, so a lost right takes the Library away. The shell renders it.
 */
export function SeesLibraryProvider({ isAdmin, children }: { readonly isAdmin: boolean; readonly children: ReactNode }) {
  const { api } = useSession();
  const resource = useResource<boolean>(async (signal) => {
    if (isAdmin) {
      return { ok: true, data: true, status: 200 };
    }
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/libraries', { signal }));
    if (!result.ok) {
      // With the last right to a library and to a place the list itself is refused: there is none left.
      return result.error.code === 'forbidden' ? { ok: true, data: false, status: 200 } : result;
    }
    return { ...result, data: result.data.items.some((library) => library.rights.use) };
  });
  useLiveRead({ resourceTypes: ['library', 'rights'], read: resource.refresh });
  // A change of the role (a demoted administrator) re-reads, so the entry follows the list (LF-1).
  const { refresh } = resource;
  const previousAdmin = useRef(isAdmin);
  useEffect(() => {
    if (previousAdmin.current !== isAdmin) {
      previousAdmin.current = isAdmin;
      void refresh();
    }
  }, [isAdmin, refresh]);
  const sees = isAdmin || (resource.state.status === 'ready' ? resource.state.data : null);
  return <SeesLibraryContext.Provider value={sees}>{children}</SeesLibraryContext.Provider>;
}

/** Whether this user has the Library; null while that is not known (not read yet, or the read failed). */
export function useSeesLibrary(): boolean | null {
  return useContext(SeesLibraryContext);
}
