import { callApi, noClient, type Playlist } from '../../api';
import type { Resource } from '../../hooks/useResource';
import { useSession } from '../../session/SessionContext';
import { useMusicRead } from './useMusicData';

export function usePlaylists(): Resource<{ readonly items: readonly Playlist[] }> {
  const { api } = useSession();
  return useMusicRead<{ readonly items: readonly Playlist[] }>('playlists', async (signal) => (api ? callApi(() => api.client.GET('/music/playlists', { signal })) : noClient()));
}
