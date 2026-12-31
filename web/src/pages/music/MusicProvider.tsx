import { useCallback, useMemo, useState, type ReactNode } from 'react';
import type { MusicSelection, MusicSong } from '../../api';
import { useSession } from '../../session/SessionContext';
import { type Places, playsIn, useLibraryPlay } from '../libraries/play';
import { useCurrentSong } from '../library-files/useCurrentSong';
import { useLibraryList } from '../library-files/useLibraryList';
import { sessionWave } from '../playback/playbackPresentation';
import { useSwitchPlayback } from '../playback/player/ChosenPlayback';
import { AddToPlaylistDialog } from './AddToPlaylistDialog';
import { CorrectTagsDialog } from './CorrectTagsDialog';
import { SongDialog } from './SongDialog';
import { MusicChangesContext, MusicContext, type Music } from './musicContext';
import { useFavourites } from './useFavourites';

export interface MusicProviderProps {
  readonly places: Places;
  readonly children: (music: Music) => ReactNode;
}

/** Holds what the views of the music share (`Music`) and draws its dialogs. */
export function MusicProvider({ places, children }: MusicProviderProps) {
  const { sessions } = useSession();
  const switchPlayback = useSwitchPlayback();
  const play = useLibraryPlay({ places, library: 'music', onStarted: switchPlayback });
  const { chosen: place } = places;
  const session = place ? sessions.find((each) => playsIn(each, place)) : undefined;
  const current = useCurrentSong(session);
  const sounds = session !== undefined && sessionWave(session) === 'moving';
  const list = useLibraryList();
  const libraries = useMemo(() => (list.state.status === 'ready' ? list.state.data.filter(({ rights }) => rights.use) : []), [list.state]);
  const managed = useMemo(() => new Set(libraries.filter(({ rights }) => rights.manage).map(({ id }) => id)), [libraries]);

  const [changes, setChanges] = useState(0);
  const changed = useCallback(() => setChanges((count) => count + 1), []);
  const { isFavourite, setFavourite } = useFavourites(changed);

  const [adding, setAdding] = useState<{ readonly selection: MusicSelection; readonly name: string } | null>(null);
  const [correcting, setCorrecting] = useState<readonly MusicSong[] | null>(null);
  const [about, setAbout] = useState<MusicSong | null>(null);
  const music: Music = {
    play,
    current,
    sounds,
    isFavourite,
    setFavourite,
    addTo: (selection, name) => setAdding({ selection, name }),
    correct: setCorrecting,
    about: setAbout,
    managed,
    libraries,
    changed,
  };
  return (
    <MusicContext.Provider value={music}>
      <MusicChangesContext.Provider value={changes}>
        {children(music)}
        {play.dialog}
        {adding ? <AddToPlaylistDialog selection={adding.selection} name={adding.name} onClose={() => setAdding(null)} onAdded={changed} /> : null}
        {about ? <SongDialog song={about} onClose={() => setAbout(null)} /> : null}
        {correcting ? <CorrectTagsDialog songs={correcting} onClose={() => setCorrecting(null)} onSaved={changed} /> : null}
      </MusicChangesContext.Provider>
    </MusicContext.Provider>
  );
}
