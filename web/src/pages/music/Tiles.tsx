import type { ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { useNavigate, type NavigateFunction } from 'react-router';
import type { MusicAlbum, MusicArtist, MusicGenre, MusicMix, MusicSelection, Playlist } from '../../api';
import { CoverGrid, CoverTile, RowMenu, type RowMenuItem } from '../../components';
import { ClockIcon } from '../../icons';
import { ArtistIcon, DiscIcon, HeartIcon, HistoryIcon, NewIcon, PlaylistIcon } from '../../icons/library';
import type { MusicItem } from '../libraries/play';
import { CoverMosaic } from './CoverMosaic';
import { End } from './End';
import styles from './Music.module.css';
import { useMusic } from './musicContext';
import { openAlbum } from './openAlbum';
import { albumHref, albumLine, albumSelection, artistHref, mixHref, mixName, playlistHref } from './musicText';

/** One tile of any kind: what it shows, where it leads and what it plays. */
export interface TileModel {
  readonly id: string;
  readonly name: string;
  readonly second?: string | undefined;
  readonly href: string;
  readonly selection: MusicSelection;
  readonly isEmpty?: boolean;
  readonly isRound?: boolean;
  /** One cover, or a picture made of several. */
  readonly cover?: { readonly libraryId: string; readonly itemId: string } | undefined;
  readonly art?: ReactNode;
  readonly symbol: ReactNode;
}

export function useTileModels() {
  const intl = useIntl();
  return {
    album: (album: MusicAlbum): TileModel => ({
      id: album.id,
      name: album.title,
      second: albumLine(intl, album),
      href: albumHref(album.id),
      selection: albumSelection(album),
      cover: album.coverItemId === undefined ? undefined : { libraryId: album.libraryId, itemId: album.coverItemId },
      symbol: <DiscIcon />,
    }),
    artist: (artist: MusicArtist): TileModel => ({
      id: artist.id,
      name: artist.name,
      href: artistHref(artist.id),
      selection: { view: 'artist', key: artist.id },
      isRound: true,
      cover: artist.covers[0],
      symbol: <ArtistIcon />,
    }),
    genre: (genre: MusicGenre): TileModel => ({
      id: genre.name,
      name: genre.name,
      href: mixHref({ view: 'genre', key: genre.name }),
      selection: { view: 'genre', key: genre.name },
      art: <CoverMosaic covers={genre.covers} symbol={<DiscIcon />} />,
      symbol: <DiscIcon />,
    }),
    decade: (decade: MusicGenre): TileModel => ({
      id: decade.name,
      name: mixName(intl, { view: 'decade', key: decade.name }),
      href: mixHref({ view: 'decade', key: decade.name }),
      selection: { view: 'decade', key: decade.name },
      art: <CoverMosaic covers={decade.covers} symbol={<ClockIcon />} />,
      symbol: <ClockIcon />,
    }),
    playlist: (playlist: Playlist): TileModel => ({
      id: playlist.id,
      name: playlist.name,
      second: playlist.own ? undefined : playlist.ownerName,
      href: playlistHref(playlist.id),
      selection: { view: 'playlist', key: playlist.id },
      isEmpty: playlist.songs === 0,
      art: <CoverMosaic covers={playlist.covers} symbol={<PlaylistIcon />} />,
      symbol: <PlaylistIcon />,
    }),
    mix: (mix: MusicMix): TileModel => ({
      id: `${mix.view}${mix.key ?? ''}`,
      name: mixName(intl, mix),
      href: mixHref(mix),
      selection: { view: mix.view, ...(mix.key === undefined ? {} : { key: mix.key }) },
      isEmpty: mix.songs === 0,
      art: <CoverMosaic covers={mix.covers} symbol={mixSymbol(mix.view)} />,
      symbol: mixSymbol(mix.view),
    }),
  };
}

export function mixSymbol(view: MusicMix['view']): ReactNode {
  if (view === 'favourites') return <HeartIcon />;
  if (view === 'recentlyAdded' || view === 'neverPlayed') return <NewIcon />;
  return view === 'genre' ? <DiscIcon /> : <HistoryIcon />;
}

function openTile(navigate: NavigateFunction, { name, href, selection, cover }: TileModel): void {
  if (selection.view === 'album' && cover) openAlbum(navigate, href, { title: name, cover });
  else void navigate(href);
}

/** A tile that opens, plays and offers its menu. */
export function MusicTile({ model, isInGrid = false }: { readonly model: TileModel; readonly isInGrid?: boolean }) {
  const navigate = useNavigate();
  const { play } = useMusic();
  const item: MusicItem = { kind: 'music', name: model.name, selection: model.selection };
  return (
    <CoverTile
      isInGrid={isInGrid}
      libraryId={model.cover?.libraryId ?? ''}
      coverItemId={model.cover?.itemId}
      name={model.name}
      second={model.second}
      art={model.art}
      symbol={model.symbol}
      isRound={model.isRound ?? false}
      onOpen={() => openTile(navigate, model)}
      play={model.isEmpty ? undefined : play.playAction(item)}
      menu={model.isEmpty ? undefined : <SelectionMenu name={model.name} selection={model.selection} />}
    />
  );
}

/** What can be done with all songs of a view beside playing it. */
export function SelectionMenu({ name, selection, more = [], onMore }: {
  readonly name: string;
  readonly selection: MusicSelection;
  /** What only this page can do with them. */
  readonly more?: readonly RowMenuItem[];
  readonly onMore?: (id: string) => void;
}) {
  const intl = useIntl();
  const { play, addTo } = useMusic();
  const item: MusicItem = { kind: 'music', name, selection };
  const next = play.nextAction(item);
  const append = play.appendAction(item);
  const shuffle = play.playAction({ ...item, shuffle: true });
  const items = [
    ...(shuffle ? [{ id: 'shuffle', label: intl.formatMessage({ id: 'music.shuffle' }), isDisabled: Boolean(shuffle.isDisabled), run: shuffle.onPress }] : []),
    ...(next ? [{ id: 'next', label: intl.formatMessage({ id: 'libraryPlay.playNext' }), isDisabled: Boolean(next.isDisabled), run: next.onPress }] : []),
    ...(append ? [{ id: 'append', label: intl.formatMessage({ id: 'libraryPlay.addToQueue' }), isDisabled: Boolean(append.isDisabled), run: append.onPress }] : []),
    { id: 'addTo', label: intl.formatMessage({ id: 'music.addTo.action' }), isDisabled: false, run: () => addTo(selection, name) },
  ];
  return <RowMenu label={intl.formatMessage({ id: 'libraries.files.actions' }, { name })} items={[...items, ...more]} onAction={(id) => (more.some((each) => each.id === id) ? onMore?.(id) : items.find((each) => each.id === id)?.run())} />;
}

/** Tiles in as many columns as fit, windowed when there are many. */
export function TileGrid<T extends object>({ 'aria-label': label, items, modelOf, onEnd }: { readonly 'aria-label': string; readonly items: readonly T[]; readonly modelOf: (item: T) => TileModel; readonly onEnd?: () => void }) {
  const navigate = useNavigate();
  return (
    <>
      <CoverGrid
        aria-label={label}
        items={items}
        idOf={(item) => modelOf(item).id}
        textOf={(item) => modelOf(item).name}
        onOpen={(item) => openTile(navigate, modelOf(item))}
        tile={(item) => <MusicTile isInGrid model={modelOf(item)} />}
      />
      {onEnd ? <End onReached={onEnd} /> : null}
    </>
  );
}

/** One row of tiles under a heading; it scrolls sideways. */
export function Shelf({ title, action, children }: { readonly title: string; readonly action?: ReactNode; readonly children: ReactNode }) {
  return (
    <section className={styles.shelf} aria-label={title}>
      <div className={styles.shelfHead}>
        <h2>{title}</h2>
        {action}
      </div>
      <div className={styles.shelfRow}>{children}</div>
    </section>
  );
}
