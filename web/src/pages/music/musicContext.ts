import { createContext, useContext } from 'react';
import type { Library, MusicSelection, MusicSong, QueueItem } from '../../api';
import type { LibraryPlay } from '../libraries/play';

/** What every view of the music shares: where it plays, the favourites, and the dialogs. */
export interface Music {
  readonly play: LibraryPlay;
  /** What plays in the chosen place, and whether it is heard now. */
  readonly current: QueueItem | null;
  readonly sounds: boolean;
  readonly isFavourite: (song: MusicSong) => boolean;
  readonly setFavourite: (songs: readonly MusicSong[], favourite: boolean) => void;
  /** Asks for the playlist these songs go into. */
  readonly addTo: (selection: MusicSelection, name: string) => void;
  /** Corrects what a list says about these songs. */
  readonly correct: (songs: readonly MusicSong[]) => void;
  /** Shows what is known of a song and its file. */
  readonly about: (song: MusicSong) => void;
  /** The libraries this user manages. */
  readonly managed: ReadonlySet<string>;
  readonly libraries: readonly Library[];
  /** Something changed on the server: every view reads anew. */
  readonly changed: () => void;
}

export const MusicContext = createContext<Music | null>(null);
/** Goes up with every change made here. */
export const MusicChangesContext = createContext(0);

export function useMusic(): Music {
  const music = useContext(MusicContext);
  if (music === null) throw new Error('useMusic needs a MusicProvider');
  return music;
}
