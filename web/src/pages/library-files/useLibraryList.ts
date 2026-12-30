import { callApi, type Library, noClient } from '../../api';
import { useSession } from '../../session/SessionContext';
import { useResource, type Resource } from '../../hooks/useResource';

/** `listLibraries` as a resource: the file pages read the rights and `canUpload` of the caller from it. */
export function useLibraryList(): Resource<readonly Library[]> {
  const { api, held } = useSession();
  return useResource<readonly Library[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/libraries', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  }, held.list('libraries'));
}
