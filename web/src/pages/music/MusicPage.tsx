import { useDeferredValue, useEffect, useRef, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { useLocation, useNavigate, useParams, useSearchParams } from 'react-router';
import type { MusicView } from '../../api';
import { useKeptPlace } from '../../components';
import { PlaceChips, usePlaces } from '../libraries/play';
import libraryStyles from '../library-files/LibraryFiles.module.css';
import { FolderHeader } from '../library-files/FolderHeader';
import { LibrarySearch } from '../library-files/LibrarySearch';
import { NotFoundPage } from '../NotFoundPage';
import { useChosenPlayback } from '../playback/player/ChosenPlayback';
import { NowPane } from '../shared/NowPane';
import { AlbumPage, ArtistPage, MixPage, PlaylistPage } from './Details';
import { type LibraryTab, LibraryTabs } from './LibraryTabs';
import { ListeningPage } from './Listening';
import { MusicProvider } from './MusicProvider';
import { TidyView } from './TidyView';
import { albumSortOf, AlbumsView, ArtistsView, GenresView, Overview, PlaylistsView, SearchResults, songSortOf, SongsView } from './Views';

const MIXES: readonly string[] = ['favourites', 'recentlyAdded', 'recentlyPlayed', 'mostPlayed', 'neverPlayed', 'forgotten'] satisfies readonly MusicView[];

/**
 * /music and below it (FR-AUDIO-013, ADR 0182): the music by what its files say, over all libraries the reader may
 * use. A detail page has the way back above its name; the others share the search and the row of views.
 */
export function MusicPage() {
  const intl = useIntl();
  const { section, key } = useParams();
  const navigate = useNavigate();
  const [search, setSearch] = useSearchParams();
  const { chosen } = useChosenPlayback();
  const places = usePlaces(chosen);
  const goesOn = (useLocation().state as { readonly goesOn?: boolean } | null)?.goesOn === true;
  const headingRef = useRef<HTMLHeadingElement>(null);
  const kept = useKeptPlace();
  const query = search.get('q') ?? '';
  const words = useDeferredValue(query.trim());

  const sort = search.get('sort');
  const setParam = (name: string, value: string) =>
    setSearch(
      (previous) => {
        const next = new URLSearchParams(previous);
        if (value === '') next.delete(name);
        else next.set(name, value);
        return next;
      },
      { replace: true },
    );
  // Another page below /music is another page for the reader: its name takes the focus.
  const address = `${section ?? ''}/${key ?? ''}`;
  const shown = useRef(address);
  const isTyping = useRef(false);
  useEffect(() => {
    if (shown.current === address) return;
    shown.current = address;
    // The search that led here is still being written in.
    if (isTyping.current) isTyping.current = false;
    else headingRef.current?.focus({ preventScroll: true });
    if (kept.read().top === 0) headingRef.current?.closest('main')?.scrollTo?.({ top: 0 });
  }, [address, kept]);

  return (
    <div className={libraryStyles.layout}>
      <div className={libraryStyles.page}>
        <MusicProvider places={places}>
          {(music) => {
            const chips = <PlaceChips places={places} reason={music.play.reason} reasonId={music.play.reasonId} />;
            const detail = { headingRef, children: chips };
            if (key !== undefined) {
              if (section === 'albums') return <AlbumPage key={address} id={key} {...detail} />;
              if (section === 'artists') return <ArtistPage key={address} id={key} {...detail} />;
              if (section === 'playlists') return <PlaylistPage key={address} id={key} {...detail} />;
              if (section === 'genres') return <MixPage key={address} view="genre" value={key} {...detail} />;
              if (section === 'decades') return <MixPage key={address} view="decade" value={key} {...detail} />;
              if (section === 'mixes' && MIXES.includes(key)) return <MixPage key={address} view={key as MusicView} {...detail} />;
              return <NotFoundPage />;
            }
            if (section === 'listening') return <ListeningPage {...detail} />;
            const views: Record<string, () => ReactNode> = {
              overview: () => <Overview />,
              albums: () => <AlbumsView sort={albumSortOf(sort)} onSort={(next) => setParam('sort', next === 'artist' ? '' : next)} />,
              artists: () => <ArtistsView />,
              songs: () => <SongsView sort={songSortOf(sort)} onSort={(next) => setParam('sort', next === 'title' ? '' : next)} />,
              genres: () => <GenresView />,
              playlists: () => <PlaylistsView />,
              tidy: () => <TidyView />,
            };
            const tab = section ?? 'overview';
            const view = views[tab];
            if (!view) return <NotFoundPage />;
            return (
              <>
                <FolderHeader
                  headingRef={headingRef}
                  title={intl.formatMessage({ id: 'shell.nav.library' })}
                  search={
                    <LibrarySearch
                      value={query}
                      goesOn={goesOn}
                      onChange={(next) => {
                        // Typed anywhere in the Library, the search looks through all of it.
                        if (next !== '' && tab !== 'overview' && query === '') {
                          isTyping.current = true;
                          void navigate(`/music?q=${encodeURIComponent(next)}`);
                        } else setParam('q', next);
                      }}
                    />
                  }
                />
                {words === '' ? <LibraryTabs current={tab as LibraryTab} canTidy={music.managed.size > 0} /> : null}
                {tab === 'tidy' ? null : chips}
                {words === '' ? view() : <SearchResults key={words} query={words} />}
              </>
            );
          }}
        </MusicProvider>
      </div>
      <NowPane />
    </div>
  );
}
