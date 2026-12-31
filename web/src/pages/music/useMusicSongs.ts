import { useCallback } from 'react';
import { callApi, noClient, type MusicSelection, type MusicSong, type MusicSongPage } from '../../api';
import { useSession } from '../../session/SessionContext';
import { useMusicPages } from './useMusicData';

/** The songs of a view, in parts. Give the component the selection as its `key`. */
export function useMusicSongs({ view, key, search, sort }: MusicSelection) {
  const { api } = useSession();
  const read = useCallback(
    async (page: { readonly limit: number; readonly offset: number }, signal?: AbortSignal) =>
      api
        ? callApi(() =>
            api.client.GET('/music/songs', {
              params: { query: { view, ...(key ? { key } : {}), ...(search ? { search } : {}), ...(sort ? { sort } : {}), ...page } },
              ...(signal ? { signal } : {}),
            }),
          )
        : noClient(),
    [api, view, key, search, sort],
  );
  return useMusicPages<MusicSong, MusicSongPage>(JSON.stringify(['songs', view, key, search, sort]), read);
}
