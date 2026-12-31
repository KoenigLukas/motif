import { http, HttpResponse, type HttpHandler } from 'msw';
import type {
  MusicListening,
  ErrorResponse,
  MusicAlbum,
  MusicArtist,
  MusicGenres,
  MusicLyrics,
  MusicOverview,
  MusicSearch,
  MusicSelection,
  MusicSong,
  MusicSongPage,
  MusicSongRef,
  MusicSettings,
  MusicLetters,
  MusicTidy,
  Playlist,
  PlaylistCreate,
  PlaylistFile,
  PlaylistImport,
  PlaylistRules,
  PlaylistUpdate,
} from '../../api';
import { newId } from '../ids';
import type { MockLibrary } from '../libraries';
import type { MockAccount } from '../world';
import { createErrorResponse, emptyNoContent, guard, type RouteContext } from './common';

/**
 * The music by its tags (app-api.yaml 2.5.0), made of the mock's libraries: the folder of a song is its album. It keeps
 * favourites and playlists; genres, years, songs heard, words and corrections it does not know. Starting music and the queue
 * edit `add` are not mocked either: they are tried against the server.
 */
interface List {
  readonly id: string;
  readonly owner: string;
  readonly ownerName: string;
  name: string;
  shared: boolean;
  songs: MusicSongRef[];
  rules?: PlaylistRules;
}

const songRefKey = ({ libraryId, itemId }: MusicSongRef) => `${libraryId}|${itemId}`;
const nameId = (name: string) => name.toLowerCase().replace(/[^a-z0-9]+/g, '-');
const byText = (a: string, b: string) => a.localeCompare(b, 'en');
const has = (text: string, search: string) => text.toLowerCase().includes(search.toLowerCase());

/** The songs by one of their IDs; those without one are left out. */
function grouped(songs: readonly MusicSong[], idOf: (song: MusicSong) => string): Map<string, MusicSong[]> {
  const out = new Map<string, MusicSong[]>();
  for (const song of songs) {
    const id = idOf(song);
    if (id !== '') out.set(id, [...(out.get(id) ?? []), song]);
  }
  return out;
}

export function createMusicRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;
  const favourites = new Map<string, Set<string>>();
  const lists: List[] = [];

  function songsOf(library: MockLibrary, liked: ReadonlySet<string>): MusicSong[] {
    const out: MusicSong[] = [];
    for (const node of library.nodes.values()) {
      if (node.type !== 'file' || node.supported === false || node.folderImage) continue;
      const folder = node.parentId === null ? undefined : library.nodes.get(node.parentId);
      const cover = store.libraries.fileCoverOf(library, node);
      out.push({
        libraryId: library.id,
        itemId: node.id,
        title: node.title ?? node.name.replace(/\.[^.]+$/, ''),
        artist: node.artist ?? '',
        artistId: node.artist ? nameId(node.artist) : '',
        album: folder?.name ?? '',
        albumId: folder?.id ?? '',
        ...(cover ? { coverItemId: cover.itemId } : {}),
        favourite: liked.has(songRefKey({ libraryId: library.id, itemId: node.id })),
        plays: 0,
        addedAt: new Date(node.modifiedAt).toISOString(),
      });
    }
    return out;
  }

  function songsFor(account: MockAccount): MusicSong[] {
    const liked = favourites.get(account.id) ?? new Set<string>();
    return store.libraries
      .visibleTo(account)
      .map(({ id }) => store.libraries.find(id))
      .filter((library) => library !== undefined && library.published && library.enabled && library.availability === 'available')
      .flatMap((library) => (library ? songsOf(library, liked) : []))
      .sort((a, b) => byText(a.title, b.title));
  }

  const coversOf = (songs: readonly MusicSong[]) =>
    songs.flatMap(({ libraryId, coverItemId }) => (coverItemId ? [{ libraryId, itemId: coverItemId }] : [])).slice(0, 4);

  const seen = (account: MockAccount, id: string) => lists.find((list) => list.id === id && (list.shared || list.owner === account.id));

  function byRules(account: MockAccount, { words = '', favourites = false, most }: PlaylistRules): MusicSong[] {
    return select(account, { view: favourites ? 'favourites' : 'allSongs', search: words }).slice(0, most);
  }

  function select(account: MockAccount, { view, key = '', search = '', songs: named = [] }: MusicSelection): MusicSong[] {
    const all = songsFor(account);
    const inOrder = (refs: readonly MusicSongRef[]) =>
      refs.flatMap((ref) => all.find((song) => songRefKey(song) === songRefKey(ref)) ?? []);
    const shown = {
      allSongs: () => all,
      songs: () => inOrder(named),
      album: () => all.filter((song) => song.albumId === key),
      artist: () => all.filter((song) => song.artistId === key),
      favourites: () => all.filter((song) => song.favourite),
      recentlyAdded: () => [...all].sort((a, b) => byText(b.addedAt, a.addedAt)),
      neverPlayed: () => all,
      playlist: () => {
        const list = seen(account, key);
        return list?.rules ? byRules(account, list.rules) : inOrder(list?.songs ?? []);
      },
      genre: () => [],
      decade: () => [],
      recentlyPlayed: () => [],
      mostPlayed: () => [],
      forgotten: () => [],
    }[view]();
    return search === '' ? shown : shown.filter((song) => has(`${song.title} ${song.artist} ${song.album}`, search));
  }

  function albumsOf(songs: readonly MusicSong[]): MusicAlbum[] {
    const byId = grouped(songs, (song) => song.albumId);
    return [...byId].map(([id, of]) => {
      const artists = new Set(of.map((song) => song.artist));
      const first = of[0]!;
      const cover = of.find((song) => song.coverItemId)?.coverItemId;
      return {
        id,
        libraryId: first.libraryId,
        title: first.album,
        artist: artists.size === 1 ? first.artist : '',
        artistId: artists.size === 1 ? first.artistId : '',
        songs: of.length,
        durationMs: 0,
        ...(cover ? { coverItemId: cover } : {}),
      };
    });
  }

  function artistsOf(songs: readonly MusicSong[]): MusicArtist[] {
    const byId = grouped(songs, (song) => song.artistId);
    return [...byId].map(([id, of]) => ({
      id,
      name: of[0]!.artist,
      albums: new Set(of.map((song) => song.albumId)).size,
      songs: of.length,
      covers: coversOf(of),
    }));
  }

  function view(account: MockAccount, list: List): Playlist {
    const songs = select(account, { view: 'playlist', key: list.id });
    const own = list.owner === account.id;
    return {
      id: list.id,
      name: list.name,
      own,
      shared: list.shared,
      songs: songs.length,
      durationMs: 0,
      covers: coversOf(songs),
      ...(list.rules ? { rules: list.rules } : {}),
      ...(own ? {} : { ownerName: list.ownerName }),
    };
  }

  const listsOf = (account: MockAccount) => lists.filter((list) => list.shared || list.owner === account.id).map((list) => view(account, list));

  type Answer = HttpResponse<ErrorResponse> | HttpResponse<null> | HttpResponse<Playlist> | object;
  interface Asked {
    readonly account: MockAccount;
    readonly query: URLSearchParams;
    readonly body: <T>() => Promise<T>;
    readonly id: string;
  }

  let settings: MusicSettings = { onlineLyrics: false };

  /** The checks every one of them has; a plain object is the body of a 200. */
  const answer =
    (work: (asked: Asked) => Answer | Promise<Answer>) =>
    async ({ request, params }: { request: Request; params: Record<string, string | readonly string[] | undefined> }) => {
      const checked = guard(ctx, request);
      if ('response' in checked) return checked.response;
      const result = await work({
        account: checked.caller.account,
        query: new URL(request.url).searchParams,
        body: async <T>() => (await request.json()) as T,
        id: String(params.playlistId ?? ''),
      });
      return result instanceof Response ? result : HttpResponse.json(result as Record<string, unknown>);
    };

  /** The caller's own playlist, or the refusal. */
  const own = (work: (asked: Asked, list: List) => Answer | Promise<Answer>) =>
    answer((asked) => {
      const list = lists.find(({ id, owner }) => id === asked.id && owner === asked.account.id);
      return list ? work(asked, list) : createErrorResponse('not_found');
    });

  const part = <T>(items: readonly T[], query: URLSearchParams) => {
    const offset = Number(query.get('offset') ?? 0);
    return { items: items.slice(offset, offset + Number(query.get('limit') ?? 100)), total: items.length };
  };

  return [
    http.get(
      endpoint('/music'),
      answer(({ account }): MusicOverview => {
        const songs = songsFor(account);
        const albums = albumsOf(songs);
        const mix = (which: 'favourites' | 'recentlyAdded' | 'neverPlayed') => {
          const of = select(account, { view: which });
          return { view: which, songs: of.length, covers: coversOf(of) };
        };
        return {
          songs: songs.length,
          albums: albums.length,
          artists: artistsOf(songs).length,
          genres: 0,
          playlists: listsOf(account).length,
          reading: false,
          mixes: [mix('favourites'), mix('recentlyAdded'), mix('neverPlayed')],
          newestAlbums: albums.slice(0, 12),
          lastAlbums: [],
        };
      }),
    ),
    http.get(
      endpoint('/music/songs'),
      answer(({ account, query }): MusicSongPage => {
        const songs = select(account, {
          view: (query.get('view') ?? 'allSongs') as MusicSelection['view'],
          key: query.get('key') ?? '',
          search: query.get('search') ?? '',
        });
        return { ...part(songs, query), durationMs: 0 };
      }),
    ),
    http.get(
      endpoint('/music/albums'),
      answer(({ account, query }) => {
        const artist = query.get('artist');
        const albums = albumsOf(songsFor(account).filter((song) => artist === null || song.artistId === artist));
        return part(query.get('genre') ? [] : albums.sort((a, b) => byText(a.title, b.title)), query);
      }),
    ),
    http.get(
      endpoint('/music/artists'),
      answer(({ account, query }) => part(artistsOf(songsFor(account)).sort((a, b) => byText(a.name, b.name)), query)),
    ),
    http.get(endpoint('/music/genres'), answer((): MusicGenres => ({ genres: [], decades: [] }))),
    http.get(
      endpoint('/music/search'),
      answer(({ account, query }): MusicSearch => {
        const search = query.get('q') ?? '';
        const songs = songsFor(account);
        return {
          songs: select(account, { view: 'allSongs', search }).slice(0, 12),
          albums: albumsOf(songs).filter((album) => has(album.title, search)).slice(0, 6),
          artists: artistsOf(songs).filter((artist) => has(artist.name, search)).slice(0, 6),
          playlists: listsOf(account).filter((list) => has(list.name, search)),
        };
      }),
    ),
    http.put(
      endpoint('/music/favourites'),
      answer(async ({ account, body }) => {
        const change = await body<{ songs: MusicSongRef[]; favourite: boolean }>();
        const liked = favourites.get(account.id) ?? new Set<string>();
        favourites.set(account.id, liked);
        for (const song of change.songs) {
          if (change.favourite) liked.add(songRefKey(song));
          else liked.delete(songRefKey(song));
        }
        return emptyNoContent();
      }),
    ),
    http.get(
      endpoint('/music/listening'),
      answer(({ account }): MusicListening => {
        const songs = songsFor(account).slice(0, 5);
        const heard = 180_000;
        return {
          plays: songs.length,
          durationMs: songs.length * heard,
          steps: Array.from({ length: 30 }, (_, day) => ({ day: new Date(Date.now() - (29 - day) * 86_400_000).toISOString().slice(0, 10), durationMs: day === 29 ? songs.length * heard : 0 })),
          hours: Array.from({ length: 24 }, (_, hour) => (hour === 19 ? songs.length * heard : 0)),
          artists: artistsOf(songs).map((artist) => ({ artist, plays: artist.songs })),
          albums: albumsOf(songs).map((album) => ({ album, plays: album.songs })),
          songs: songs.map((song) => ({ ...song, plays: 1 })),
        };
      }),
    ),
    http.get(
      endpoint('/music/song'),
      answer(({ account, query }) => {
        const wanted = songRefKey({ libraryId: query.get('libraryId') ?? '', itemId: query.get('itemId') ?? '' });
        const song = songsFor(account).find((each) => songRefKey(each) === wanted);
        return song ? { ...song, folderNames: [song.artist, song.album, `${song.title}.flac`].filter(Boolean), sizeBytes: 24_000_000 } : createErrorResponse('not_found');
      }),
    ),
    http.get(endpoint('/music/lyrics'), answer((): MusicLyrics => ({ timed: false, lines: [] }))),
    http.put(endpoint('/music/tags'), answer(() => emptyNoContent())),
    http.put(endpoint('/music/tags/each'), answer(() => emptyNoContent())),
    http.post(endpoint('/music/tags/undo'), answer(() => emptyNoContent())),
    http.delete(endpoint('/music/missing'), answer(() => emptyNoContent())),
    http.put(endpoint('/music/copies'), answer(() => emptyNoContent())),
    http.delete(endpoint('/music/copies'), answer(() => emptyNoContent())),
    http.put(
      endpoint('/music/names'),
      answer(async ({ body }) => ({ key: (await body<{ name: string }>()).name, songs: 1 })),
    ),
    http.post(endpoint('/music/rescan'), answer(() => emptyNoContent())),
    http.get(endpoint('/music/settings'), answer(() => settings)),
    http.put(
      endpoint('/music/settings'),
      answer(async ({ body }) => {
        settings = { ...settings, ...(await body<Partial<MusicSettings>>()) };
        return emptyNoContent();
      }),
    ),
    http.get(
      endpoint('/music/letters'),
      answer(({ account, query }): MusicLetters => {
        const of = query.get('list');
        const songs = songsFor(account);
        const names = of === 'songs' ? songs.map(({ title }) => title) : of === 'albums' ? albumsOf(songs).map(({ title }) => title) : [...new Set(songs.map(({ artist }) => artist).filter(Boolean))].sort(byText);
        const letters = names.map((name) => name.charAt(0).toUpperCase());
        return { items: [...new Set(letters)].map((letter) => ({ letter, at: letters.indexOf(letter) })) };
      }),
    ),
    http.get(
      endpoint('/music/tidy'),
      answer(({ account }): MusicTidy => {
        const songs = songsFor(account);
        const untagged = songs.filter((song) => song.artist === '');
        const coverless = albumsOf(songs).filter((album) => album.coverItemId === undefined);
        return {
          spellings: [],
          spellingsTotal: 0,
          untagged: untagged.slice(0, 100),
          untaggedTotal: untagged.length,
          coverless: coverless.slice(0, 100),
          coverlessTotal: coverless.length,
          duplicates: [],
          duplicatesTotal: 0,
          unplayable: [],
          unplayableTotal: 0,
          missing: [],
          missingTotal: 0,
          copies: [],
          copiesTotal: 0,
          gaps: [],
          gapsTotal: 0,
        };
      }),
    ),
    http.get(endpoint('/music/playlists'), answer(({ account }) => ({ items: listsOf(account) }))),
    http.post(
      endpoint('/music/playlists'),
      answer(async ({ account, body }) => {
        const { name, shared = false, selection, rules } = await body<PlaylistCreate>();
        const songs = selection ? select(account, selection) : [];
        const list: List = { id: newId(), owner: account.id, ownerName: account.username, name, shared, songs: songs.map(({ libraryId, itemId }) => ({ libraryId, itemId })), ...(rules ? { rules } : {}) };
        lists.push(list);
        return HttpResponse.json<Playlist>(view(account, list), { status: 201 });
      }),
    ),
    // The mock takes rules as given and finds by their words and favourites only.
    http.post(
      endpoint('/music/playlists/preview'),
      answer(async ({ account, body }) => {
        const songs = byRules(account, await body<PlaylistRules>());
        return { items: songs.slice(0, 5), total: songs.length, durationMs: 0 };
      }),
    ),
    // The mock finds songs by a file name that is their title.
    http.post(
      endpoint('/music/playlists/file'),
      answer(async ({ account, body }): Promise<PlaylistImport> => {
        const { name, text } = await body<PlaylistFile>();
        const all = songsFor(account);
        const names = text.split(/\r?\n/).filter((line) => line !== '' && !line.startsWith('#')).map((line) => line.replace(/^.*[\\/]|\.[^.]+$/g, ''));
        const found = names.flatMap((file) => all.find((song) => song.title === file) ?? []);
        const missing = names.filter((file) => all.every((song) => song.title !== file));
        if (found.length === 0) return { missing, missingTotal: missing.length };
        const list: List = { id: newId(), owner: account.id, ownerName: account.username, name, shared: false, songs: found.map(({ libraryId, itemId }) => ({ libraryId, itemId })) };
        lists.push(list);
        return { playlist: view(account, list), missing, missingTotal: missing.length };
      }),
    ),
    http.get(
      endpoint('/music/playlists/:playlistId/file'),
      own(({ account }, list): PlaylistFile => ({
        name: list.name,
        text: ['#EXTM3U', ...select(account, { view: 'playlist', key: list.id }).map((song) => `${song.title}.flac`), ''].join('\n'),
      })),
    ),
    http.put(
      endpoint('/music/playlists/:playlistId'),
      own(async ({ account, body }, list) => {
        Object.assign(list, await body<PlaylistUpdate>());
        return view(account, list);
      }),
    ),
    http.delete(
      endpoint('/music/playlists/:playlistId'),
      own((_, list) => {
        lists.splice(lists.indexOf(list), 1);
        return emptyNoContent();
      }),
    ),
    http.post(
      endpoint('/music/playlists/:playlistId/songs'),
      own(async ({ account, body }, list) => {
        const { selection } = await body<{ selection: MusicSelection }>();
        const there = new Set(list.songs.map(songRefKey));
        list.songs.push(...select(account, selection).filter((song) => !there.has(songRefKey(song))).map(({ libraryId, itemId }) => ({ libraryId, itemId })));
        return view(account, list);
      }),
    ),
    http.put(
      endpoint('/music/playlists/:playlistId/songs'),
      own(async ({ account, body }, list) => {
        const { order } = await body<{ order: number[] }>();
        list.songs = order.flatMap((place) => list.songs[place] ?? []);
        return view(account, list);
      }),
    ),
  ];
}
