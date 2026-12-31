import { useCallback, useDeferredValue, useEffect, useRef, useState, type ReactElement, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { useNavigate } from 'react-router';
import { callApi, noClient, type MusicAlbum, type MusicArtist, type MusicGenres, type MusicOverview, type MusicSearch, type MusicSelection, type MusicSongPage, type MusicSort } from '../../api';
import { Button, EmptyState, ErrorAlert, Link, Pane, RowMenu, Segments, TextField, ConfirmDialog, useErrorToast, useToast } from '../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import type { Load } from '../../hooks/useResource';
import { PlusIcon, SearchIcon, ShuffleIcon } from '../../icons';
import { DiscIcon, PlaylistIcon } from '../../icons/library';
import { useSession } from '../../session/SessionContext';
import { LoadingTiles } from '../library-files/LoadingTiles';
import { Letters } from './Letters';
import styles from './Music.module.css';
import { MusicSongs } from './MusicSongs';
import { useMusic } from './musicContext';
import { lengthText, songKey } from './musicText';
import { PLAYLIST_FILE_TYPES, readPlaylistFile } from './playlistFile';
import { MusicTile, Shelf, TileGrid, useTileModels } from './Tiles';
import { type MusicPages, type Page, useMusicPages, useMusicRead } from './useMusicData';
import { RulesDialog } from './RulesDialog';
import { usePlaylists } from './usePlaylists';
import { useMusicSongs } from './useMusicSongs';

/** Loading, failed or empty; else what `children` draw. */
export function LoadedMusic<T>({ state, retry, isEmpty, empty, children }: {
  readonly state: Load<T>;
  readonly retry: () => void;
  readonly isEmpty?: (data: T) => boolean;
  readonly empty?: ReactNode;
  readonly children: (data: T) => ReactNode;
}) {
  const intl = useIntl();
  if (state.status === 'loading') return <LoadingTiles statusText={intl.formatMessage({ id: 'music.loading' })} onRetry={retry} />;
  if (state.status === 'error') return <ErrorAlert error={state.error} onRetry={retry} fills />;
  if (isEmpty?.(state.data)) return <>{empty}</>;
  return <>{children(state.data)}</>;
}

function NoMusic({ title, icon = <DiscIcon />, action }: { readonly title: string; readonly icon?: ReactNode; readonly action?: ReactElement }) {
  return <EmptyState icon={icon} title={title} {...(action ? { action } : {})} />;
}

const READ_AGAIN_MS = 2500;

export function Overview() {
  const intl = useIntl();
  const { api } = useSession();
  const { play } = useMusic();
  const models = useTileModels();
  const resource = useMusicRead<MusicOverview>('overview', async (signal) =>
    api ? callApi(() => api.client.GET('/music', { signal })) : noClient(),
  );
  const { state: shown, refresh } = resource;
  useEffect(() => {
    // Songs come in while the libraries are read: look again.
    if (shown.status !== 'ready' || !shown.data.reading) return undefined;
    const timer = window.setTimeout(() => void refresh(), READ_AGAIN_MS);
    return () => window.clearTimeout(timer);
  }, [shown, refresh]);
  const everything = play.playAction({ kind: 'music', name: intl.formatMessage({ id: 'music.mix.allSongs' }), selection: { view: 'allSongs' }, shuffle: true });
  return (
    <LoadedMusic
      state={resource.state}
      retry={resource.retry}
      isEmpty={({ songs, reading }) => songs === 0 && !reading}
      empty={<NoMusic title={intl.formatMessage({ id: 'music.empty' })} action={<Link variant="button" href="/libraries">{intl.formatMessage({ id: 'music.tab.folders' })}</Link>} />}
    >
      {({ reading, read = 0, songs, mixes, newestAlbums, lastAlbums }) => (
        <>
          {reading ? (
            <p className={styles.note} role="status">
              {intl.formatMessage({ id: 'music.reading' }, { count: read })}
            </p>
          ) : null}
          {songs > 0 ? (
            <Shelf
              title={intl.formatMessage({ id: 'music.mixes' })}
              action={
                everything ? (
                  <Button variant="onPane" aria-label={everything.label} isDisabled={everything.isDisabled ?? false} isPending={everything.isPending ?? false} onPress={everything.onPress}>
                    <ShuffleIcon size="sm" />
                    {intl.formatMessage({ id: 'music.shuffleAll' })}
                  </Button>
                ) : null
              }
            >
              {mixes.filter((mix) => mix.songs > 0).map((mix) => {
                const model = models.mix(mix);
                return <MusicTile key={model.id} model={model} />;
              })}
            </Shelf>
          ) : null}
          <Later>
          {lastAlbums.length > 0 ? (
            <Shelf title={intl.formatMessage({ id: 'music.lastAlbums' })} action={<Link href="/music/listening">{intl.formatMessage({ id: 'music.listening' })}</Link>}>
              {lastAlbums.map((album) => <MusicTile key={album.id} model={models.album(album)} />)}
            </Shelf>
          ) : null}
          {newestAlbums.length > 0 ? (
            <Shelf title={intl.formatMessage({ id: 'music.newestAlbums' })} action={<Link href="/music/albums?sort=added">{intl.formatMessage({ id: 'music.all' })}</Link>}>
              {newestAlbums.map((album) => <MusicTile key={album.id} model={models.album(album)} />)}
            </Shelf>
          ) : null}
          </Later>
        </>
      )}
    </LoadedMusic>
  );
}

/** What stands below the top of a page: drawn once the top is there, so a slow phone shows that sooner. */
function Later({ children }: { readonly children: ReactNode }) {
  return useDeferredValue(true, false) ? children : null;
}

const ALBUM_SORTS = ['artist', 'title', 'year', 'added'] as const;
export type AlbumSort = (typeof ALBUM_SORTS)[number];
export const albumSortOf = (value: string | null): AlbumSort => ALBUM_SORTS.find((sort) => sort === value) ?? 'artist';

const albumLetters = (sort: AlbumSort = 'artist') => (sort === 'artist' || sort === 'title' ? sort : null);
const songLetters = (sort: MusicSort = 'title') => (sort === 'title' || sort === 'artist' || sort === 'album' ? sort : null);

export interface AlbumsOf {
  readonly sort?: AlbumSort;
  readonly artist?: string;
  readonly genre?: string;
}

/** Albums as covers; key the component by what it asks for. */
export function Albums({ label, sort, artist, genre, empty }: AlbumsOf & { readonly label: string; readonly empty?: ReactNode }) {
  const { api } = useSession();
  const models = useTileModels();
  const read = useCallback(
    async (page: { readonly limit: number; readonly offset: number }, signal?: AbortSignal) =>
      api
        ? callApi(() =>
            api.client.GET('/music/albums', {
              params: { query: { ...(sort ? { sort } : {}), ...(artist ? { artist } : {}), ...(genre ? { genre } : {}), ...page } },
              ...(signal ? { signal } : {}),
            }),
          )
        : noClient(),
    [api, sort, artist, genre],
  );
  const albums = useMusicPages<MusicAlbum, Page<MusicAlbum>>(JSON.stringify(['albums', sort, artist, genre]), read);
  return (
    <LoadedMusic state={albums.state} retry={albums.retry} isEmpty={({ total }) => total === 0} empty={empty}>
      {({ items, total }) => (
        <Letters list="albums" keys={items.map(({ id }) => id)} sort={artist || genre ? null : albumLetters(sort)} total={total} reach={albums.reach}>
          <TileGrid aria-label={label} items={items} modelOf={models.album} onEnd={albums.more} />
        </Letters>
      )}
    </LoadedMusic>
  );
}

export function SortBar<T extends string>({ sorts, value, onChange }: { readonly sorts: readonly T[]; readonly value: T; readonly onChange: (sort: T) => void }) {
  const intl = useIntl();
  return (
    <Segments
      label={intl.formatMessage({ id: 'components.sort.label' })}
      value={value}
      onChange={onChange}
      options={sorts.map((sort) => ({ value: sort, label: intl.formatMessage({ id: `music.sort.${sort as MusicSort}` }) }))}
    />
  );
}

export function AlbumsView({ sort, onSort }: { readonly sort: AlbumSort; readonly onSort: (sort: AlbumSort) => void }) {
  const intl = useIntl();
  return (
    <>
      <div className={styles.bar}>
        <SortBar sorts={ALBUM_SORTS} value={sort} onChange={onSort} />
      </div>
      <Albums key={sort} sort={sort} label={intl.formatMessage({ id: 'music.tab.albums' })} empty={<NoMusic title={intl.formatMessage({ id: 'music.noAlbums' })} />} />
    </>
  );
}

export function ArtistsView() {
  const intl = useIntl();
  const { api } = useSession();
  const models = useTileModels();
  const read = useCallback(
    async (query: { readonly limit: number; readonly offset: number }, signal?: AbortSignal) =>
      api ? callApi(() => api.client.GET('/music/artists', { params: { query }, ...(signal ? { signal } : {}) })) : noClient(),
    [api],
  );
  const artists = useMusicPages<MusicArtist, Page<MusicArtist>>('artists', read);
  return (
    <LoadedMusic state={artists.state} retry={artists.retry} isEmpty={({ total }) => total === 0} empty={<NoMusic title={intl.formatMessage({ id: 'music.noArtists' })} />}>
      {({ items, total }) => (
        <Letters list="artists" keys={items.map(({ id }) => id)} sort="artist" total={total} reach={artists.reach}>
          <TileGrid aria-label={intl.formatMessage({ id: 'music.tab.artists' })} items={items} modelOf={models.artist} onEnd={artists.more} />
        </Letters>
      )}
    </LoadedMusic>
  );
}

const SONG_SORTS = ['title', 'artist', 'album', 'added', 'plays'] as const;
export type SongSort = (typeof SONG_SORTS)[number];
export const songSortOf = (value: string | null): SongSort => SONG_SORTS.find((sort) => sort === value) ?? 'title';

export function SongsView({ sort, onSort }: { readonly sort: SongSort; readonly onSort: (sort: SongSort) => void }) {
  return (
    <>
      <div className={styles.bar}>
        <SortBar sorts={SONG_SORTS} value={sort} onChange={onSort} />
      </div>
      <SongsOf key={sort} selection={{ view: 'allSongs', sort }} />
    </>
  );
}

interface SongsCardProps {
  readonly selection: MusicSelection;
  readonly isAlbum?: boolean;
  readonly showsArtist?: boolean;
  readonly title?: string;
  readonly empty?: ReactNode;
}

/** The songs of a view on one card. */
export function SongsOf(props: SongsCardProps) {
  return <SongsCard {...props} songs={useMusicSongs(props.selection)} />;
}

/** The same card for a page that reads the songs itself. */
export function SongsCard({ songs, selection, isAlbum, showsArtist, title, empty }: SongsCardProps & { readonly songs: MusicPages<MusicSongPage> }) {
  const intl = useIntl();
  const label = title ?? intl.formatMessage({ id: 'music.tab.songs' });
  return (
    <LoadedMusic state={songs.state} retry={songs.retry} isEmpty={({ total }) => total === 0} empty={empty ?? <NoMusic title={intl.formatMessage({ id: 'music.noSongs' })} />}>
      {({ items, total, durationMs }) => (
        <Letters list="songs" keys={items.map(songKey)} sort={selection.view === 'allSongs' ? songLetters(selection.sort) : null} total={total} reach={songs.reach}>
          <Pane as="section" aria-label={label} className={styles.songsPane}>
            <MusicSongs
              head={<p className={styles.count}>{intl.formatMessage({ id: 'music.count' }, { count: total, length: lengthText(intl, durationMs) })}</p>}
              aria-label={label} songs={items} selection={selection} isAlbum={isAlbum ?? false} showsArtist={showsArtist ?? true} onEnd={songs.more} />
          </Pane>
        </Letters>
      )}
    </LoadedMusic>
  );
}

export function GenresView() {
  const intl = useIntl();
  const { api } = useSession();
  const models = useTileModels();
  const { state, retry } = useMusicRead<MusicGenres>('genres', async (signal) => (api ? callApi(() => api.client.GET('/music/genres', { signal })) : noClient()));
  return (
    <LoadedMusic state={state} retry={retry} isEmpty={({ genres, decades }) => genres.length + decades.length === 0} empty={<NoMusic title={intl.formatMessage({ id: 'music.noGenres' })} />}>
      {({ genres, decades }) => (
        <>
          {genres.length > 0 ? <TileGrid aria-label={intl.formatMessage({ id: 'music.tab.genres' })} items={genres} modelOf={models.genre} /> : null}
          {decades.length > 0 ? (
            <>
              <h2 className={styles.heading}>{intl.formatMessage({ id: 'music.decades' })}</h2>
              <TileGrid aria-label={intl.formatMessage({ id: 'music.decades' })} items={decades} modelOf={models.decade} />
            </>
          ) : null}
        </>
      )}
    </LoadedMusic>
  );
}

export function PlaylistsView() {
  const intl = useIntl();
  const { api } = useSession();
  const navigate = useNavigate();
  const { changed } = useMusic();
  const models = useTileModels();
  const { state, retry } = usePlaylists();
  const [making, setMaking] = useState<'plain' | 'rules' | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const [isReading, setIsReading] = useState(false);
  const { addToast } = useToast();
  const failed = useErrorToast();
  const made = (id: string) => {
    changed();
    setMaking(null);
    void navigate(`/music/playlists/${id}`);
  };
  const takeIn = async (file: File) => {
    if (!api) return;
    setIsReading(true);
    const body = await readPlaylistFile(file);
    const result = await callApi(() => api.client.POST('/music/playlists/file', { body }));
    setIsReading(false);
    if (!result.ok) {
      failed(result.error);
      return;
    }
    const { playlist, missing, missingTotal } = result.data;
    if (missingTotal > 0) {
      const title = intl.formatMessage({ id: playlist ? 'music.playlist.missing' : 'music.playlist.noneFound' }, { name: body.name, count: missingTotal });
      addToast({ variant: 'warning', title, body: intl.formatList(missing.slice(0, 3), { type: 'unit' }), ...(missing.length > 3 ? { details: missing.join('\n') } : {}) });
    } else if (!playlist) {
      addToast({ variant: 'warning', title: intl.formatMessage({ id: 'music.playlist.noSongs' }, { name: file.name }) });
    }
    if (playlist) made(playlist.id);
  };
  const button = (
    <span className={styles.bar}>
      <RowMenu
        isWorded
        icon={<PlusIcon size="sm" />}
        label={intl.formatMessage({ id: 'music.playlist.new' })}
        items={[
          { id: 'plain', label: intl.formatMessage({ id: 'music.playlist.plain' }) },
          { id: 'rules', label: intl.formatMessage({ id: 'music.playlist.byRules' }), description: intl.formatMessage({ id: 'music.rules.kind' }) },
          { id: 'file', label: intl.formatMessage({ id: 'music.playlist.fromFile' }), description: intl.formatMessage({ id: 'music.playlist.fromFileHint' }), isDisabled: isReading },
        ]}
        onAction={(id) => (id === 'file' ? fileRef.current?.click() : setMaking(id as 'plain' | 'rules'))}
      />
      <input
        ref={fileRef}
        type="file"
        hidden
        accept={PLAYLIST_FILE_TYPES}
        onChange={(event) => {
          const file = event.target.files?.[0];
          if (file) void takeIn(file);
          event.target.value = '';
        }}
      />
    </span>
  );
  return (
    <>
      <LoadedMusic state={state} retry={retry} isEmpty={({ items }) => items.length === 0} empty={<NoMusic icon={<PlaylistIcon />} title={intl.formatMessage({ id: 'music.noPlaylists' })} action={button} />}>
        {({ items }) => (
          <>
            {button}
            <TileGrid aria-label={intl.formatMessage({ id: 'music.tab.playlists' })} items={items} modelOf={models.playlist} />
          </>
        )}
      </LoadedMusic>
      {making === 'rules' ? <RulesDialog onClose={() => setMaking(null)} onSaved={({ id }) => made(id)} /> : null}
      {making === 'plain' ? (
        <NameDialog
          title={intl.formatMessage({ id: 'music.playlist.new' })}
          confirm={intl.formatMessage({ id: 'music.playlist.create' })}
          onClose={() => setMaking(null)}
          onSave={async (name) => {
            const result = api ? await callApi(() => api.client.POST('/music/playlists', { body: { name } })) : noClient();
            if (!result.ok) return result.error;
            made(result.data.id);
            return null;
          }}
        />
      ) : null}
    </>
  );
}

/** Asks for one name. */
export function NameDialog({ title, confirm, initial = '', onClose, onSave, children }: {
  readonly title: string;
  readonly confirm: string;
  readonly initial?: string;
  readonly onClose: () => void;
  readonly onSave: (name: string) => Promise<NormalizedApiError | null>;
  readonly children?: ReactNode;
}) {
  const intl = useIntl();
  const [name, setName] = useState(initial);
  const [error, setError] = useState<NormalizedApiError | null>(null);
  const [isBusy, setIsBusy] = useState(false);
  const nameRef = useRef<HTMLInputElement>(null);
  return (
    <ConfirmDialog
      isOpen
      initialFocusRef={nameRef}
      title={title}
      description=""
      confirmLabel={confirm}
      confirmVariant="primary"
      isConfirming={isBusy}
      isConfirmDisabled={name.trim() === ''}
      error={error ? { message: apiErrorTexts(intl, error).message } : null}
      onCancel={onClose}
      onConfirm={() => {
        if (name.trim() === '') return;
        setIsBusy(true);
        void onSave(name.trim()).then((failure) => {
          setIsBusy(false);
          setError(failure);
        });
      }}
    >
      <TextField label={intl.formatMessage({ id: 'music.playlist.name' })} value={name} onChange={setName} maxLength={100} ref={nameRef} />
      {children}
    </ConfirmDialog>
  );
}

/** Everything that holds the words typed. */
export function SearchResults({ query }: { readonly query: string }) {
  const intl = useIntl();
  const { api } = useSession();
  const models = useTileModels();
  const { state, retry } = useMusicRead<MusicSearch>(`search:${query}`, async (signal) =>
    api ? callApi(() => api.client.GET('/music/search', { params: { query: { q: query } }, signal })) : noClient(),
  );
  return (
    <LoadedMusic
      state={state}
      retry={retry}
      isEmpty={({ songs, albums, artists, playlists }) => songs.length + albums.length + artists.length + playlists.length === 0}
      empty={<NoMusic icon={<SearchIcon />} title={intl.formatMessage({ id: 'music.search.none' }, { query })} />}
    >
      {({ songs, albums, artists, playlists, searched }) => (
        <>
          {searched ? <p className={styles.instead}>{intl.formatMessage({ id: 'music.search.instead' }, { query, searched })}</p> : null}
          {artists.length > 0 ? (
            <Shelf title={intl.formatMessage({ id: 'music.tab.artists' })}>{artists.map((artist) => <MusicTile key={artist.id} model={models.artist(artist)} />)}</Shelf>
          ) : null}
          {albums.length > 0 ? (
            <Shelf title={intl.formatMessage({ id: 'music.tab.albums' })}>{albums.map((album) => <MusicTile key={album.id} model={models.album(album)} />)}</Shelf>
          ) : null}
          {playlists.length > 0 ? (
            <Shelf title={intl.formatMessage({ id: 'music.tab.playlists' })}>{playlists.map((playlist) => <MusicTile key={playlist.id} model={models.playlist(playlist)} />)}</Shelf>
          ) : null}
          {songs.length > 0 ? (
            <section>
              <h2 className={styles.heading}>{intl.formatMessage({ id: 'music.tab.songs' })}</h2>
              <Pane className={styles.songsPane}>
                <MusicSongs aria-label={intl.formatMessage({ id: 'music.tab.songs' })} songs={songs} selection={{ view: 'allSongs', search: searched ?? query }} />
              </Pane>
            </section>
          ) : null}
        </>
      )}
    </LoadedMusic>
  );
}
