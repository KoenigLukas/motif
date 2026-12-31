import { useEffect, useState } from 'react';
import { callApi, type MusicSong } from '../../api';
import { useSession } from '../../session/SessionContext';
import { songKey } from './musicText';

/** What the library knows of a song; null: nothing, or not known yet. */
export function useMusicSong(libraryId: string | undefined, itemId: string | undefined): MusicSong | null {
  const { api } = useSession();
  const [song, setSong] = useState<MusicSong | null>(null);
  useEffect(() => {
    if (!api || libraryId === undefined || itemId === undefined) return undefined;
    const abort = new AbortController();
    void callApi(() => api.client.GET('/music/song', { params: { query: { libraryId, itemId } }, signal: abort.signal })).then((result) => {
      // Without an answer there are no keys for it: nothing is missing that was promised.
      if (result.ok && !abort.signal.aborted) setSong(result.data);
    });
    return () => abort.abort();
  }, [api, libraryId, itemId]);
  const isThis = song !== null && libraryId !== undefined && itemId !== undefined && songKey(song) === songKey({ libraryId, itemId });
  return isThis ? song : null;
}
