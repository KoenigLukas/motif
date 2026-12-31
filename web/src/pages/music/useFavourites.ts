import { useCallback, useState } from 'react';
import { callApi, type MusicSong } from '../../api';
import { useErrorToast } from '../../components';
import { useSession } from '../../session/SessionContext';
import { refOf, songKey } from './musicText';

interface HeartPress {
  readonly song: MusicSong;
  readonly value: boolean;
}

/** `waits`: the last press without an answer. `saved`: the last one the server took. */
interface Heart {
  readonly waits?: HeartPress | undefined;
  readonly saved?: HeartPress | undefined;
}

/**
 * The hearts of songs. A press shows at once. Refused, each song shows again what it had, also where several songs
 * differed. Once saved, the press holds until the song is read anew. `onSettled` reads anew.
 */
export function useFavourites(onSettled?: () => void) {
  const { api } = useSession();
  const failed = useErrorToast();
  const [hearts, setHearts] = useState<ReadonlyMap<string, Heart>>(new Map());
  const isFavourite = (song: MusicSong) => {
    const { waits, saved } = hearts.get(songKey(song)) ?? {};
    return waits?.value ?? (saved?.song === song ? saved.value : song.favourite);
  };
  const change = useCallback(
    (presses: readonly HeartPress[], to: (held: Heart, press: HeartPress) => Heart) =>
      setHearts((held) => new Map([...held, ...presses.map((press): [string, Heart] => [songKey(press.song), to(held.get(songKey(press.song)) ?? {}, press)])])),
    [],
  );
  const setFavourite = (songs: readonly MusicSong[], favourite: boolean) => {
    if (!api) return;
    const presses = songs.map((song): HeartPress => ({ song, value: favourite }));
    change(presses, (held, press) => ({ ...held, waits: press }));
    void callApi(() => api.client.PUT('/music/favourites', { body: { songs: songs.map(refOf), favourite } })).then((result) => {
      // A later press of the same heart still waits for its own answer.
      change(presses, ({ waits, saved }, press) => ({ waits: waits === press ? undefined : waits, saved: result.ok ? press : saved }));
      if (!result.ok) failed(result.error);
      onSettled?.();
    });
  };
  return { isFavourite, setFavourite };
}
