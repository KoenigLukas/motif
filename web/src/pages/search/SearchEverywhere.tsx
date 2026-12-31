import { useEffect, useState, type ReactNode } from 'react';
import { Autocomplete, Collection, Header, ListBox, ListBoxItem, ListBoxSection, Text, useFilter } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { useNavigate } from 'react-router';
import { callApi, type MusicSearch } from '../../api';
import { CoverImage, DialogSurface, EntityIcon, ErrorAlert, SearchField } from '../../components';
import type { NormalizedApiError } from '../../errors';
import { AdminIcon } from '../../icons';
import { ArtistIcon, DiscIcon, PlaylistIcon } from '../../icons/library';
import { useSession } from '../../session/SessionContext';
import { usePlaces, useLibraryPlay, type Place } from '../libraries/play';
import { albumHref, albumLine, artistHref, playlistHref, refOf, songKey } from '../music/musicText';
import { useChosenPlayback, useSwitchPlayback } from '../playback/player/ChosenPlayback';
import styles from './SearchEverywhere.module.css';

export interface SearchEverywhereProps {
  readonly isOpen: boolean;
  readonly hasLibrary: boolean;
  readonly isAdmin: boolean;
  readonly onClose: () => void;
}

interface FoundEntry {
  readonly id: string;
  readonly name: string;
  readonly second?: string;
  readonly picture: ReactNode;
  readonly run: () => void;
}

interface FoundGroup {
  readonly id: string;
  readonly title: string;
  readonly entries: readonly FoundEntry[];
}

/** So many of each kind: the Library's own search shows more. */
const SHOWN = { songs: 6, others: 3 };

interface Found {
  readonly words: string;
  readonly music: MusicSearch | null;
  readonly error: NormalizedApiError | null;
}
const NOTHING: Found = { words: '', music: null, error: null };

/** What the Library has for these words. The answer before stays until the next one is there. */
function useFoundMusic(words: string): Found {
  const { api } = useSession();
  const [found, setFound] = useState(NOTHING);
  useEffect(() => {
    if (!api || words === '') return undefined;
    const abort = new AbortController();
    void callApi(() => api.client.GET('/music/search', { params: { query: { q: words } }, signal: abort.signal })).then((result) => {
      if (abort.signal.aborted) return;
      setFound(result.ok ? { words, music: result.data, error: null } : { words, music: null, error: result.error });
    });
    return () => abort.abort();
  }, [api, words]);
  return words === '' ? NOTHING : found;
}

const placeHref = ({ kind, id }: Place) => `/${kind === 'room' ? 'rooms' : kind === 'speakerGroup' ? 'speaker-groups' : 'speakers'}/${id}`;

/**
 * One search over everything: rooms, pages and the music. A song plays at once in the chosen place, everything else
 * opens. It stays in place while closed, so the question of a start ("ends what plays there") outlives the panel.
 */
export function SearchEverywhere({ isOpen, hasLibrary, isAdmin, onClose }: SearchEverywhereProps) {
  const intl = useIntl();
  const navigate = useNavigate();
  const { contains } = useFilter({ sensitivity: 'base' });
  const [text, setText] = useState('');
  const words = text.trim();
  const { music: found, error, words: answered } = useFoundMusic(hasLibrary && isOpen ? words : '');
  const places = usePlaces(useChosenPlayback().chosen);
  const play = useLibraryPlay({ places, library: 'music', onStarted: useSwitchPlayback() });

  const close = () => {
    setText('');
    onClose();
  };
  const opens = (href: string) => () => void navigate(href);
  const page = (id: string, name: string, href: string, picture: ReactNode): FoundEntry => ({ id: `page:${id}`, name, picture, run: opens(href) });
  const pages = [
    page('home', intl.formatMessage({ id: 'shell.nav.rooms' }), '/rooms', <EntityIcon kind="room" />),
    page('playing', intl.formatMessage({ id: 'shell.nav.playing' }), '/playback', <EntityIcon kind="session" />),
    ...(hasLibrary ? [page('library', intl.formatMessage({ id: 'shell.nav.library' }), '/music', <EntityIcon kind="library" />)] : []),
    page('speakers', intl.formatMessage({ id: 'shell.nav.speakers' }), '/speakers', <EntityIcon kind="speaker" section />),
    ...(isAdmin ? [page('admin', intl.formatMessage({ id: 'shell.nav.administration' }), '/admin', <AdminIcon />)] : []),
    page('profile', intl.formatMessage({ id: 'shell.nav.profile' }), '/profile', <EntityIcon kind="user" />),
  ];
  const rooms = places.places.map((place): FoundEntry => ({
    id: `place:${place.kind}:${place.id}`,
    name: place.name,
    picture: <EntityIcon kind={place.kind} section={place.kind === 'speaker'} entity={place.entity} />,
    run: opens(placeHref(place)),
  }));
  const named = (entries: readonly FoundEntry[]) => (words === '' ? entries : entries.filter(({ name }) => contains(name, words)));

  const isNamed = named([...rooms, ...pages]).length > 0;
  // Other words than those typed are a guess: a room or page that has the name needs none.
  const music = found?.searched && isNamed ? null : found;

  const songs = (music?.songs ?? []).slice(0, SHOWN.songs).map((song): FoundEntry => {
    const action = play.playAction({
      kind: 'music',
      name: song.title,
      artist: song.artist,
      selection: { view: 'allSongs', search: music?.searched ?? answered },
      startAt: refOf(song),
    });
    return {
      id: `song:${songKey(song)}`,
      name: song.title,
      second: song.artist,
      picture: <CoverImage libraryId={song.libraryId} itemId={song.coverItemId} size={40} fallback={<DiscIcon />} />,
      // Where nothing can play now, its album opens.
      run: action && !action.isDisabled ? action.onPress : opens(albumHref(song.albumId)),
    };
  });
  const place = places.chosen;
  const groups: readonly FoundGroup[] = [
    { id: 'rooms', title: intl.formatMessage({ id: 'shell.search.rooms' }), entries: named(rooms) },
    { id: 'pages', title: intl.formatMessage({ id: 'shell.search.pages' }), entries: named(pages) },
    {
      id: 'artists',
      title: intl.formatMessage({ id: 'music.tab.artists' }),
      entries: (music?.artists ?? []).slice(0, SHOWN.others).map((artist) => ({
        id: `artist:${artist.id}`,
        name: artist.name,
        picture: <CoverImage {...artist.covers[0]} size={40} fallback={<ArtistIcon />} className={styles.round ?? ''} />,
        run: opens(artistHref(artist.id)),
      })),
    },
    {
      id: 'albums',
      title: intl.formatMessage({ id: 'music.tab.albums' }),
      entries: (music?.albums ?? []).slice(0, SHOWN.others).map((album) => ({
        id: `album:${album.id}`,
        name: album.title,
        second: albumLine(intl, album),
        picture: <CoverImage libraryId={album.libraryId} itemId={album.coverItemId} size={40} fallback={<DiscIcon />} />,
        run: opens(albumHref(album.id)),
      })),
    },
    {
      id: 'playlists',
      title: intl.formatMessage({ id: 'music.tab.playlists' }),
      entries: (music?.playlists ?? []).slice(0, SHOWN.others).map((playlist) => ({
        id: `playlist:${playlist.id}`,
        name: playlist.name,
        picture: <CoverImage {...playlist.covers[0]} size={40} fallback={<PlaylistIcon />} />,
        run: opens(playlistHref(playlist.id)),
      })),
    },
    {
      id: 'songs',
      title:
        place && play.offer && play.reason === null
          ? intl.formatMessage({ id: 'shell.search.songsIn' }, { place: place.name })
          : intl.formatMessage({ id: 'music.tab.songs' }),
      entries: songs,
    },
  ];
  const shown = groups.filter(({ entries }) => entries.length > 0);
  const isWaiting = hasLibrary && words !== '' && answered !== words;

  return (
    <>
      <DialogSurface
        isOpen={isOpen}
        onOpenChange={(open) => {
          if (!open) close();
        }}
        isDismissable
        aria-label={intl.formatMessage({ id: 'shell.search.title' })}
        className={styles.panel ?? ''}
        surfaceClassName={styles.surface ?? ''}
      >
        <Autocomplete inputValue={text} onInputChange={setText}>
          {/* eslint-disable-next-line jsx-a11y/no-autofocus -- the search was just asked for */}
          <SearchField label={intl.formatMessage({ id: 'shell.search.field' }, { hasLibrary })} autoFocus />
          {error ? <ErrorAlert error={error} /> : null}
          {music?.searched ? <p className={styles.none}>{intl.formatMessage({ id: 'music.search.instead' }, { query: answered, searched: music.searched })}</p> : null}
          <ListBox
            aria-label={intl.formatMessage({ id: 'shell.search.results' })}
            className={styles.list ?? ''}
            items={shown}
            dependencies={[shown]}
            onAction={(key) => {
              const entry = shown.flatMap(({ entries }) => entries).find(({ id }) => id === key);
              close();
              entry?.run();
            }}
            renderEmptyState={() =>
              isWaiting || error ? null : <p className={styles.none}>{intl.formatMessage({ id: 'music.search.none' }, { query: words })}</p>
            }
          >
            {(group) => (
              <ListBoxSection id={group.id}>
                <Header className={styles.heading}>{group.title}</Header>
                <Collection items={group.entries} dependencies={[group.entries]}>
                  {(entry) => (
                    <ListBoxItem id={entry.id} textValue={entry.name} className={styles.entry ?? ''}>
                      <span className={styles.picture} aria-hidden="true">
                        {entry.picture}
                      </span>
                      <Text slot="label" className={styles.name}>
                        {entry.name}
                      </Text>
                      {entry.second ? (
                        <Text slot="description" className={styles.second}>
                          {entry.second}
                        </Text>
                      ) : null}
                    </ListBoxItem>
                  )}
                </Collection>
              </ListBoxSection>
            )}
          </ListBox>
        </Autocomplete>
      </DialogSurface>
      {play.dialog}
    </>
  );
}
