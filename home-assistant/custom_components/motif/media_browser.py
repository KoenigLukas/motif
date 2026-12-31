"""The music and the libraries of motif in the media browser."""

from collections.abc import Awaitable, Callable
from functools import wraps
from typing import Any

from homeassistant.components.media_player import (
    BrowseError,
    BrowseMedia,
    MediaClass,
    MediaPlayerEntity,
    MediaType,
    SearchError,
    SearchMedia,
    SearchMediaQuery,
)

from .api import MotifClient, MotifError, MotifOutdatedError
from .const import DOMAIN
from .media_ids import (
    LIBRARY_ROOT,
    LISTS,
    MUSIC_ROOT,
    PLAIN_VIEWS,
    MediaId,
    MusicId,
    parse_media,
)

# The media browser takes titles, not keys of a translation.
_TITLES = {
    "en": {
        "playlists": "Playlists",
        "favourites": "Favourites",
        "artists": "Artists",
        "albums": "Albums",
        "genres": "Genres",
        "recentlyAdded": "Recently added",
        "recentlyPlayed": "Recently played",
        "mostPlayed": "Most played",
    },
    "de": {
        "playlists": "Playlists",
        "favourites": "Favoriten",
        "artists": "Interpreten",
        "albums": "Alben",
        "genres": "Genres",
        "recentlyAdded": "Neu hinzugefügt",
        "recentlyPlayed": "Zuletzt gehört",
        "mostPlayed": "Am meisten gehört",
    },
}
_CLASSES = {
    "playlists": MediaClass.PLAYLIST,
    "artists": MediaClass.ARTIST,
    "albums": MediaClass.ALBUM,
    "genres": MediaClass.GENRE,
}


def _explained[**P, R](
    error: type[BrowseError | SearchError],
) -> Callable[[Callable[P, Awaitable[R]]], Callable[P, Awaitable[R]]]:
    """Say in the media browser why there is nothing to see."""

    def decorate(func: Callable[P, Awaitable[R]]) -> Callable[P, Awaitable[R]]:
        @wraps(func)
        async def wrapper(*args: P.args, **kwargs: P.kwargs) -> R:
            try:
                return await func(*args, **kwargs)
            except ValueError as err:
                raise error(
                    translation_domain=DOMAIN, translation_key="media_not_supported"
                ) from err
            except MotifOutdatedError as err:
                raise error(
                    translation_domain=DOMAIN, translation_key="outdated"
                ) from err
            except MotifError as err:
                raise error(
                    translation_domain=DOMAIN,
                    translation_key="request_failed",
                    translation_placeholders={"error": str(err)},
                ) from err

        return wrapper

    return decorate


@_explained(BrowseError)
async def async_browse(
    client: MotifClient, player: MediaPlayerEntity, media_id: str | None
) -> BrowseMedia:
    """Show the start, a list of the music, or one folder of a library."""
    # The former start has the ID of the libraries.
    if media_id in (None, "", LIBRARY_ROOT, MUSIC_ROOT):
        return await _start(client, player)
    view = media_id.removeprefix(f"{MUSIC_ROOT}/")
    if view in LISTS:
        return await _list(client, player, view)
    media = parse_media(media_id)
    if isinstance(media, MusicId):
        return await _music(client, player, media)
    return await _folder(client, player, media)


@_explained(SearchError)
async def async_search(
    client: MotifClient, player: MediaPlayerEntity, query: SearchMediaQuery
) -> SearchMedia:
    """Search the music; what is named exactly so comes first.

    A voice assistant plays the first result.
    """
    words = query.search_query.strip()
    if not words:
        return SearchMedia(result=[])
    found = await client.search(words)
    named = [
        *((item["name"], _artist(player, item)) for item in found["artists"]),
        *((item["title"], _album(player, item)) for item in found["albums"]),
        *((item["name"], _playlist(player, item)) for item in found["playlists"]),
        *((item["title"], _found_song(player, item)) for item in found["songs"]),
    ]
    named.sort(key=lambda result: result[0].casefold() != words.casefold())
    wanted = query.media_filter_classes
    return SearchMedia(
        result=[
            media for _, media in named if not wanted or media.media_class in wanted
        ]
    )


# ---- The music ---------------------------------------------------------------------


async def _start(client: MotifClient, player: MediaPlayerEntity) -> BrowseMedia:
    """List what the music offers, then the libraries with their folders."""
    libraries = [_library(player, x) for x in await client.libraries() if _usable(x)]
    try:
        playlists = await client.playlists()
    except MotifOutdatedError:
        return _node("motif", LIBRARY_ROOT, libraries)
    order = ["playlists", "favourites", "artists", "albums", "genres"]
    order += [view for view in PLAIN_VIEWS if view not in order]
    if not playlists:
        order.remove("playlists")
    views = [
        _node(_title(player, view), f"{MUSIC_ROOT}/{view}", can_play=view not in LISTS)
        for view in order
    ]
    return _node("motif", MUSIC_ROOT, [*views, *libraries])


async def _list(
    client: MotifClient, player: MediaPlayerEntity, view: str
) -> BrowseMedia:
    match view:
        case "playlists":
            children = [_playlist(player, x) for x in await client.playlists()]
        case "artists":
            children = [_artist(player, x) for x in await client.artists()]
        case "albums":
            children = [_album(player, x) for x in await client.albums()]
        case _:
            children = [_genre(player, x) for x in await client.genres()]
    node = _node(_title(player, view), f"{MUSIC_ROOT}/{view}", children)
    node.children_media_class = _CLASSES[view]
    return node


async def _music(
    client: MotifClient, player: MediaPlayerEntity, media: MusicId
) -> BrowseMedia:
    """List the albums of an artist or genre, or the songs of anything else."""
    # Some IDs come from an automation: nothing names what they stand for.
    title = media.key if media.view == "genre" else _title(player, media.view)
    if media.view in ("artist", "genre") and media.key:
        albums = await client.albums(**{media.view: media.key})
        songs = await client.songs(media.all)
        children = [
            *(_album(player, album) for album in albums),
            # No album leads to these.
            *(_song(player, media, song) for song in songs if not song["albumId"]),
        ]
        if media.view == "artist":
            title = next(
                (x["artist"] for x in [*albums, *songs] if x["artistId"] == media.key),
                title,
            )
    else:
        songs = await client.songs(media.all)
        children = [_song(player, media, song) for song in songs]
        if media.view == "album" and songs:
            title = songs[0]["album"]
        elif media.view == "playlist":
            playlists = await client.playlists()
            title = next((x["name"] for x in playlists if x["id"] == media.key), title)
    return _node(title or "motif", str(media), children, can_play=bool(children))


def _title(player: MediaPlayerEntity, view: str) -> str:
    titles = _TITLES.get(player.hass.config.language.partition("-")[0], _TITLES["en"])
    return titles.get(view, "motif")


def _node(
    title: str,
    media_id: str,
    children: list[BrowseMedia] | None = None,
    *,
    media_class: MediaClass = MediaClass.DIRECTORY,
    can_play: bool = False,
    can_expand: bool = True,
    thumbnail: str | None = None,
) -> BrowseMedia:
    return BrowseMedia(
        title=title,
        media_class=media_class,
        media_content_type=MediaType.MUSIC,
        media_content_id=media_id,
        can_play=can_play,
        can_expand=can_expand,
        thumbnail=thumbnail,
        children=children,
    )


def _playlist(player: MediaPlayerEntity, playlist: dict[str, Any]) -> BrowseMedia:
    media = str(MusicId("playlist", playlist["id"]))
    return _node(
        playlist["name"],
        media,
        media_class=MediaClass.PLAYLIST,
        can_play=playlist["songs"] > 0,
        thumbnail=_first_cover(player, media, playlist),
    )


def _artist(player: MediaPlayerEntity, artist: dict[str, Any]) -> BrowseMedia:
    media = str(MusicId("artist", artist["id"]))
    return _node(
        artist["name"],
        media,
        media_class=MediaClass.ARTIST,
        can_play=True,
        thumbnail=_first_cover(player, media, artist),
    )


def _genre(player: MediaPlayerEntity, genre: dict[str, Any]) -> BrowseMedia:
    media = str(MusicId("genre", genre["name"]))
    return _node(
        genre["name"],
        media,
        media_class=MediaClass.GENRE,
        can_play=True,
        thumbnail=_first_cover(player, media, genre),
    )


def _album(player: MediaPlayerEntity, album: dict[str, Any]) -> BrowseMedia:
    media = str(MusicId("album", album["id"]))
    return _node(
        _with_artist(album),
        media,
        media_class=MediaClass.ALBUM,
        can_play=True,
        thumbnail=_thumbnail(
            player, media, album["libraryId"], album.get("coverItemId")
        ),
    )


def _song(
    player: MediaPlayerEntity, selection: MusicId, song: dict[str, Any]
) -> BrowseMedia:
    """Return a song that goes on with the list it is shown in."""
    place = (song["libraryId"], song["itemId"])
    media = str(MusicId(selection.view, selection.key, place))
    return _track(player, media, song)


def _found_song(player: MediaPlayerEntity, song: dict[str, Any]) -> BrowseMedia:
    """Return a song that goes on with its album."""
    place = (song["libraryId"], song["itemId"])
    if album := song["albumId"]:
        return _track(player, str(MusicId("album", album, place)), song)
    return _track(player, str(MediaId(*place)), song)


def _track(player: MediaPlayerEntity, media: str, song: dict[str, Any]) -> BrowseMedia:
    return _node(
        _with_artist(song),
        media,
        media_class=MediaClass.TRACK,
        can_play=True,
        can_expand=False,
        thumbnail=_thumbnail(player, media, song["libraryId"], song.get("coverItemId")),
    )


def _with_artist(item: dict[str, Any]) -> str:
    artist = item.get("artist")
    # A tile cuts off a long line: what it is comes first.
    return f"{item['title']} · {artist}" if artist else item["title"]


# ---- The libraries, one folder at a time ---------------------------------------------


async def _folder(
    client: MotifClient, player: MediaPlayerEntity, media: MediaId
) -> BrowseMedia:
    libraries = await client.libraries()
    library = next((x for x in libraries if x["id"] == media.library_id), None)
    if library is None:
        raise BrowseError(translation_domain=DOMAIN, translation_key="library_missing")
    folder = await client.folder(media.library_id, media.item_id)
    return _node(
        # The listing of a folder does not name it (LibraryFolder).
        library["name"],
        str(media),
        [
            _entry(player, media.library_id, entry)
            for entry in folder["entries"]
            if entry["type"] == "folder" or entry.get("supported", True)
        ],
        can_play=bool(folder["entries"]),
        thumbnail=_thumbnail(
            player, str(media), media.library_id, folder.get("coverItemId")
        ),
    )


def _usable(library: dict[str, Any]) -> bool:
    """Leave out what cannot be started; `enabled` is told to administrators only."""
    return (
        library["rights"]["use"]
        and library.get("enabled", True)
        and library["availability"] != "unavailable"
    )


def _library(player: MediaPlayerEntity, library: dict[str, Any]) -> BrowseMedia:
    media = str(MediaId(library["id"]))
    cover = next(iter(library.get("newestCovers", [])), None)
    return _node(
        library["name"],
        media,
        can_play=True,
        thumbnail=_thumbnail(player, media, library["id"], cover),
    )


def _entry(
    player: MediaPlayerEntity, library_id: str, entry: dict[str, Any]
) -> BrowseMedia:
    media = str(MediaId(library_id, entry["itemId"]))
    is_folder = entry["type"] == "folder"
    return _node(
        _with_artist({**entry, "title": entry.get("title") or entry["name"]}),
        media,
        media_class=MediaClass.DIRECTORY if is_folder else MediaClass.TRACK,
        can_play=True,
        can_expand=is_folder,
        thumbnail=_thumbnail(player, media, library_id, entry.get("coverItemId")),
    )


# ---- Pictures --------------------------------------------------------------------------


def _first_cover(
    player: MediaPlayerEntity, media: str, item: dict[str, Any]
) -> str | None:
    if not item["covers"]:
        return None
    cover = item["covers"][0]
    return _thumbnail(player, media, cover["libraryId"], cover["itemId"])


def _thumbnail(
    player: MediaPlayerEntity, media: str, library_id: str, cover: str | None
) -> str | None:
    """Return an address on Home Assistant: a browser has no sign-in on motif."""
    if cover is None:
        return None
    return player.get_browse_image_url(MediaType.MUSIC, media, f"{library_id}/{cover}")
