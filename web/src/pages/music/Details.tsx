import { useState, type ReactNode, type Ref } from 'react';
import { useIntl } from 'react-intl';
import { useLocation, useNavigate } from 'react-router';
import { callApi, type MusicSelection, type MusicSpelling, type Playlist } from '../../api';
import { Button, ConfirmDialog, EmptyState, IconButton, Link, Pane, type RowMenuItem, Switch, useErrorToast, useToast } from '../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { usePageTitle } from '../../hooks/usePageTitle';
import { PlayIcon, ShuffleIcon } from '../../icons';
import { PlaylistIcon } from '../../icons/library';
import { useSession } from '../../session/SessionContext';
import type { MusicItem } from '../libraries/play';
import { FolderHeader, type FolderHeaderProps } from '../library-files/FolderHeader';
import { LoadingTiles } from '../library-files/LoadingTiles';
import { NotFoundPage } from '../NotFoundPage';
import { CoverMosaic } from './CoverMosaic';
import styles from './Music.module.css';
import { MusicSongs } from './MusicSongs';
import { useMusic } from './musicContext';
import { artistHref, lengthText, mixHref, mixName } from './musicText';
import { savePlaylistFile } from './playlistFile';
import { mixSymbol, SelectionMenu } from './Tiles';
import { usePlaylists } from './usePlaylists';
import type { AlbumAhead } from './openAlbum';
import { useRename } from './useRename';
import { useMusicSongs } from './useMusicSongs';
import { RulesDialog } from './RulesDialog';
import { Albums, NameDialog, SongsCard, SongsOf } from './Views';

export interface DetailProps {
  readonly headingRef: Ref<HTMLHeadingElement>;
  /** Where the music plays: stands below the head. */
  readonly children: ReactNode;
}

/** The head of a page with songs: Play and Shuffle, and a menu. A phone has room for Play; its menu shuffles. */
function DetailHead({ selection, menu, isEmpty = false, ...head }: Omit<FolderHeaderProps, 'actions' | 'tools'> & {
  readonly selection: MusicSelection;
  readonly menu?: ReactNode;
  readonly isEmpty?: boolean;
}) {
  const isPhone = useMediaQuery('(max-width: 700px)');
  const all = menu ?? <SelectionMenu name={head.title} selection={selection} />;
  const buttons = isEmpty ? null : <PlayButtons name={head.title} selection={selection} hasShuffle={!isPhone} />;
  return isPhone ? <FolderHeader {...head} tools={all} actions={buttons} /> : <FolderHeader {...head} actions={<>{buttons}{all}</>} />;
}

function PlayButtons({ name, selection, hasShuffle }: { readonly name: string; readonly selection: MusicSelection; readonly hasShuffle: boolean }) {
  const intl = useIntl();
  const { play } = useMusic();
  const item: MusicItem = { kind: 'music', name, selection };
  const all = play.playAction(item);
  const shuffled = play.playAction({ ...item, shuffle: true });
  if (!all || !shuffled) return null;
  return (
    <>
      {hasShuffle ? <IconButton
        variant="onPane"
        aria-label={intl.formatMessage({ id: 'music.shuffleName' }, { name })}
        isDisabled={shuffled.isDisabled ?? false}
        isPending={shuffled.isPending ?? false}
        onPress={shuffled.onPress}
      >
        <ShuffleIcon />
      </IconButton> : null}
      <Button variant="onPaneMain" aria-label={all.label} isDisabled={all.isDisabled ?? false} isPending={all.isPending ?? false} onPress={all.onPress}>
        {all.isPending ? null : <PlayIcon size="sm" />}
        <span data-word="">{intl.formatMessage({ id: 'common.action.play' })}</span>
      </Button>
    </>
  );
}

function useTitle(name: string | undefined) {
  const intl = useIntl();
  usePageTitle(name === undefined ? null : intl.formatMessage({ id: 'shell.title.format' }, { screen: name }));
}

const MOST_CORRECTED = 500;

export function AlbumPage({ id, headingRef, children }: DetailProps & { readonly id: string }) {
  const intl = useIntl();
  const music = useMusic();
  const failed = useErrorToast();
  const [isReading, setIsReading] = useState(false);
  const selection: MusicSelection = { view: 'album', key: id };
  const songs = useMusicSongs(selection);
  const data = songs.state.status === 'ready' ? songs.state.data : undefined;
  const first = data?.items[0];
  // The tile that led here knows the name and the cover: they stand before the songs are read.
  const { ahead } = (useLocation().state ?? {}) as { readonly ahead?: AlbumAhead };
  const title = first?.album ?? ahead?.title;
  useTitle(title);
  if (data?.total === 0) return <NotFoundPage variant="item" recovery="libraries" />;
  const isOneArtist = data !== undefined && data.items.every(({ artistId }) => artistId === first?.artistId);
  const cover = data?.items.find(({ coverItemId }) => coverItemId !== undefined);
  const loading = intl.formatMessage({ id: 'music.loading' });
  // One correction takes a limited number of songs (MusicTagChange); a longer album is corrected in parts, from its list.
  const canCorrect = data !== undefined && data.total <= MOST_CORRECTED && first !== undefined && music.managed.has(first.libraryId);
  const correct = async () => {
    setIsReading(true);
    const all = await songs.all();
    setIsReading(false);
    if (all.ok) music.correct(all.data);
    else failed(all.error);
  };
  return (
    <>
      <DetailHead
        headingRef={headingRef}
        title={title ?? loading}
        above={[{ name: intl.formatMessage({ id: 'music.tab.albums' }), href: '/music/albums' }]}
        cover={cover ? { libraryId: cover.libraryId, itemId: cover.coverItemId! } : (data ? null : (ahead?.cover ?? null))}
        line={
          first ? (
            <>
              {isOneArtist && first.artist ? <Link href={artistHref(first.artistId)}>{first.artist}</Link> : intl.formatMessage({ id: 'music.severalArtists' })}
              {[first.year ? String(first.year) : '', first.genre ?? '', lengthText(intl, data!.durationMs)].filter(Boolean).map((word) => ` · ${word}`)}
            </>
          ) : undefined
        }
        isEmpty={!first}
        selection={selection}
      />
      {children}
      <SongsCard songs={songs} selection={selection} isAlbum showsArtist={!isOneArtist} title={title ?? loading} />
      {canCorrect ? (
        <div>
          <Button variant="quiet" isPending={isReading} onPress={() => void correct()}>
            {intl.formatMessage({ id: 'music.correct.album' })}
          </Button>
        </div>
      ) : null}
    </>
  );
}

/** The menu of an artist or a genre: who manages a library can give it another name. */
function NameMenu({ kind, name, selection }: { readonly kind: MusicSpelling['kind']; readonly name: string; readonly selection: MusicSelection }) {
  const intl = useIntl();
  const navigate = useNavigate();
  const { managed } = useMusic();
  const rename = useRename();
  const [isOpen, setIsOpen] = useState(false);
  const more: RowMenuItem[] = managed.size > 0 ? [{ id: 'rename', label: intl.formatMessage({ id: kind === 'artist' ? 'music.rename.artist' : 'music.rename.genre' }), separatorBefore: true }] : [];
  return (
    <>
      <SelectionMenu name={name} selection={selection} more={more} onMore={() => setIsOpen(true)} />
      {isOpen ? (
        <NameDialog
          title={intl.formatMessage({ id: 'music.rename.title' }, { name })}
          confirm={intl.formatMessage({ id: 'common.action.save' })}
          initial={name}
          onClose={() => setIsOpen(false)}
          onSave={async (next) => {
            const pageOf = (key: string) => (kind === 'artist' ? artistHref(key) : mixHref({ view: 'genre', key }));
            let there = '';
            const result = await rename(kind, [name], next, () => {
              if (window.location.pathname === there) void navigate(pageOf(selection.key!), { replace: true });
            });
            if (!result.ok) return result.error;
            setIsOpen(false);
            there = pageOf(result.data.key);
            void navigate(there, { replace: true });
            return null;
          }}
        >
          <p className={styles.note}>{intl.formatMessage({ id: 'music.rename.note' })}</p>
        </NameDialog>
      ) : null}
    </>
  );
}

export function ArtistPage({ id, headingRef, children }: DetailProps & { readonly id: string }) {
  const intl = useIntl();
  const selection: MusicSelection = { view: 'artist', key: id };
  const songs = useMusicSongs(selection);
  const data = songs.state.status === 'ready' ? songs.state.data : undefined;
  // A song with guests names them too: the shortest name is the artist's own.
  const names = data?.items.filter(({ artistId }) => artistId === id).map(({ artist }) => artist);
  const name = names?.sort((a, b) => a.length - b.length)[0] ?? data?.items[0]?.artist;
  useTitle(name);
  if (data?.total === 0) return <NotFoundPage variant="item" recovery="libraries" />;
  const cover = data?.items.find(({ coverItemId }) => coverItemId !== undefined);
  return (
    <>
      <DetailHead
        headingRef={headingRef}
        title={name ?? intl.formatMessage({ id: 'music.loading' })}
        above={[{ name: intl.formatMessage({ id: 'music.tab.artists' }), href: '/music/artists' }]}
        cover={cover ? { libraryId: cover.libraryId, itemId: cover.coverItemId! } : null}
        isEmpty={!name}
        selection={selection}
        {...(name ? { menu: <NameMenu kind="artist" name={name} selection={selection} /> } : {})}
      />
      {children}
      <Albums artist={id} sort="year" label={intl.formatMessage({ id: 'music.tab.albums' })} />
      <SongsCard songs={songs} selection={selection} title={intl.formatMessage({ id: 'music.tab.songs' })} />
    </>
  );
}

/** A mix, a genre or a decade. */
export function MixPage({ view, value, headingRef, children }: DetailProps & { readonly view: MusicSelection['view']; readonly value?: string }) {
  const intl = useIntl();
  const mix = { view, ...(value === undefined ? {} : { key: value }) };
  const name = mixName(intl, mix);
  useTitle(name);
  const isGenre = view === 'genre' || view === 'decade';
  return (
    <>
      <DetailHead
        headingRef={headingRef}
        title={name}
        above={[isGenre ? { name: intl.formatMessage({ id: 'music.tab.genres' }), href: '/music/genres' } : { name: intl.formatMessage({ id: 'shell.nav.library' }), href: '/music' }]}
        selection={mix}
        {...(view === 'genre' && value ? { menu: <NameMenu kind="genre" name={value} selection={mix} /> } : {})}
      />
      {children}
      {view === 'genre' && value ? <Albums genre={value} label={intl.formatMessage({ id: 'music.tab.albums' })} /> : null}
      <SongsOf selection={mix} title={name} empty={<EmptyState icon={mixSymbol(view)} title={intl.formatMessage({ id: view === 'favourites' ? 'music.noFavourites' : 'music.noSongs' })} />} />
    </>
  );
}

type PlaylistDialog = 'edit' | 'delete';

export function PlaylistPage({ id, headingRef, children }: DetailProps & { readonly id: string }) {
  const intl = useIntl();
  const navigate = useNavigate();
  const { api } = useSession();
  const { addToast } = useToast();
  const failed = useErrorToast();
  const { changed } = useMusic();
  const playlists = usePlaylists();
  const playlist = playlists.state.status === 'ready' ? playlists.state.data.items.find((each) => each.id === id) : undefined;
  const [dialog, setDialog] = useState<PlaylistDialog | null>(null);
  const [error, setError] = useState<NormalizedApiError | null>(null);
  useTitle(playlist?.name);
  if (playlists.state.status === 'loading') return <LoadingTiles statusText={intl.formatMessage({ id: 'music.loading' })} />;
  if (!playlist) return <NotFoundPage variant="item" recovery="libraries" />;
  const selection: MusicSelection = { view: 'playlist', key: id };
  const manage: RowMenuItem[] = [
    ...(playlist.songs > 0 ? [{ id: 'save', label: intl.formatMessage({ id: 'music.playlist.save' }) }] : []),
    { id: 'edit', label: intl.formatMessage({ id: 'music.playlist.edit' }), separatorBefore: playlist.songs > 0 },
    { id: 'delete', label: intl.formatMessage({ id: 'music.playlist.delete' }), destructive: true, separatorBefore: true },
  ];
  const save = async () => {
    if (!api) return;
    const result = await callApi(() => api.client.GET('/music/playlists/{playlistId}/file', { params: { path: { playlistId: id } } }));
    if (result.ok) savePlaylistFile(result.data);
    else failed(result.error);
  };
  return (
    <>
      <DetailHead
        headingRef={headingRef}
        title={playlist.name}
        above={[{ name: intl.formatMessage({ id: 'music.tab.playlists' }), href: '/music/playlists' }]}
        art={<CoverMosaic covers={playlist.covers} symbol={<PlaylistIcon />} />}
        line={[
          playlist.rules ? intl.formatMessage({ id: 'music.rules.kind' }) : '',
          playlist.own ? (playlist.shared ? intl.formatMessage({ id: 'music.playlist.forAll' }) : '') : intl.formatMessage({ id: 'music.playlist.by' }, { name: playlist.ownerName ?? '' }),
        ].filter(Boolean).join(' · ') || undefined}
        isEmpty={playlist.songs === 0}
        selection={selection}
        menu={
          <SelectionMenu
            name={playlist.name}
            selection={selection}
            more={playlist.own ? manage : manage.filter((each) => each.id === 'save')}
            onMore={(action) => (action === 'save' ? void save() : setDialog(action as PlaylistDialog))}
          />
        }
      />
      {children}
      <PlaylistSongs playlist={playlist} />
      {dialog === 'edit' && playlist.rules ? (
        <RulesDialog
          playlist={playlist}
          onClose={() => setDialog(null)}
          onSaved={() => {
            changed();
            setDialog(null);
          }}
        />
      ) : null}
      {dialog === 'edit' && !playlist.rules ? <EditPlaylist playlist={playlist} onClose={() => setDialog(null)} onSaved={changed} /> : null}
      {dialog === 'delete' ? (
        <ConfirmDialog
          isOpen
          title={intl.formatMessage({ id: 'music.playlist.deleteTitle' }, { name: playlist.name })}
          description={intl.formatMessage({ id: 'music.playlist.deleteBody' })}
          confirmLabel={intl.formatMessage({ id: 'music.playlist.delete' })}
          error={error ? { message: apiErrorTexts(intl, error).message } : null}
          onCancel={() => setDialog(null)}
          onConfirm={() => {
            if (!api) return;
            void callApi(() => api.client.DELETE('/music/playlists/{playlistId}', { params: { path: { playlistId: id } } })).then((result) => {
              if (!result.ok) {
                setError(result.error);
                return;
              }
              addToast({ variant: 'success', title: intl.formatMessage({ id: 'music.playlist.deleted' }, { name: playlist.name }) });
              void navigate('/music/playlists', { replace: true, flushSync: true });
              changed();
            });
          }}
        />
      ) : null}
    </>
  );
}

function EditPlaylist({ playlist, onClose, onSaved }: { readonly playlist: Playlist; readonly onClose: () => void; readonly onSaved: () => void }) {
  const intl = useIntl();
  const { api } = useSession();
  const [shared, setShared] = useState(playlist.shared);
  return (
    <NameDialog
      title={intl.formatMessage({ id: 'music.playlist.edit' })}
      confirm={intl.formatMessage({ id: 'common.action.save' })}
      initial={playlist.name}
      onClose={onClose}
      onSave={async (name) => {
        if (!api) return null;
        const result = await callApi(() => api.client.PUT('/music/playlists/{playlistId}', { params: { path: { playlistId: playlist.id } }, body: { name, shared } }));
        if (!result.ok) return result.error;
        onSaved();
        onClose();
        return null;
      }}
    >
      <Switch isSelected={shared} onChange={setShared} label={intl.formatMessage({ id: 'music.playlist.share' })} />
    </NameDialog>
  );
}

/** The songs of a playlist in its own order. The owner moves and removes them; the list shows it at once. */
function PlaylistSongs({ playlist }: { readonly playlist: Playlist }) {
  const intl = useIntl();
  const { api } = useSession();
  const failed = useErrorToast();
  const { changed } = useMusic();
  const selection: MusicSelection = { view: 'playlist', key: playlist.id };
  const songs = useMusicSongs(selection);
  if (songs.state.status !== 'ready' || songs.state.data.total === 0) {
    return <SongsCard songs={songs} selection={selection} title={playlist.name} empty={<EmptyState icon={<PlaylistIcon />} title={intl.formatMessage({ id: playlist.rules ? 'music.rules.none' : 'music.playlist.empty' })} />} />;
  }
  const { data } = songs.state;
  const reorder = (order: readonly number[]) => {
    if (!api) return;
    const items = order.map((index) => data.items[index]!);
    songs.setData({ ...data, items, total: items.length });
    void callApi(() => api.client.PUT('/music/playlists/{playlistId}/songs', { params: { path: { playlistId: playlist.id } }, body: { order: [...order] } })).then((result) => {
      if (!result.ok) {
        songs.setData(data);
        failed(result.error);
        return;
      }
      changed();
    });
  };
  const all = data.items.map((_, index) => index);
  const moved = (from: number, to: number) => {
    const order = all.filter((index) => index !== from);
    order.splice(to, 0, from);
    reorder(order);
  };
  // Only a list that is all here can be put in another order.
  const isWhole = data.items.length === data.total;
  return (
    <Pane as="section" aria-label={playlist.name} className={styles.songsPane}>
      <MusicSongs
        head={<p className={styles.count}>{intl.formatMessage({ id: 'music.count' }, { count: data.total, length: lengthText(intl, data.durationMs) })}</p>}
        aria-label={playlist.name}
        songs={data.items}
        selection={selection}
        onEnd={songs.more}
        {...(playlist.own && !playlist.rules && isWhole
          ? {
              onMove: moved,
              extra: (_song, index) => [
                { id: 'up', label: intl.formatMessage({ id: 'libraries.files.moveUp' }), separatorBefore: true, isDisabled: index === 0, onPress: () => moved(index, index - 1) },
                { id: 'down', label: intl.formatMessage({ id: 'libraries.files.moveDown' }), isDisabled: index === all.length - 1, onPress: () => moved(index, index + 1) },
                { id: 'remove', label: intl.formatMessage({ id: 'music.playlist.remove' }), onPress: () => reorder(all.filter((each) => each !== index)) },
              ],
            }
          : {})}
      />
    </Pane>
  );
}
