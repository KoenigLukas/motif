"""The libraries of motif in the media browser, one folder at a time."""

from dataclasses import dataclass
from typing import Any

from homeassistant.components.media_player import (
    BrowseError,
    BrowseMedia,
    MediaClass,
    MediaPlayerEntity,
    MediaType,
)

from .api import MotifClient, MotifError
from .const import DOMAIN

_ROOT = "motif://library"


@dataclass(frozen=True)
class MediaId:
    """A library, or a file or folder in one, as a media content ID."""

    library_id: str
    item_id: str | None = None

    def __str__(self) -> str:
        """Return the form that automations store."""
        return "/".join(filter(None, (_ROOT, self.library_id, self.item_id)))

    @classmethod
    def parse(cls, value: str) -> MediaId:
        """Read a media content ID; raises ValueError for another program's."""
        head, _, rest = value.partition(f"{_ROOT}/")
        parts = rest.split("/")
        if head or not all(parts) or len(parts) > 2:
            raise ValueError(value)
        return cls(*parts)


async def async_browse(
    client: MotifClient, player: MediaPlayerEntity, media_id: str | None
) -> BrowseMedia:
    """List the libraries, or one folder of a library."""
    try:
        libraries = await client.libraries()
        if media_id in (None, "", _ROOT):
            return BrowseMedia(
                title="motif",
                media_class=MediaClass.DIRECTORY,
                media_content_type=MediaType.MUSIC,
                media_content_id=_ROOT,
                can_play=False,
                can_expand=True,
                children=[
                    _library(player, item) for item in libraries if _usable(item)
                ],
            )
        media = MediaId.parse(media_id)
        library = next((x for x in libraries if x["id"] == media.library_id), None)
        if library is None:
            raise BrowseError(
                translation_domain=DOMAIN, translation_key="library_missing"
            )
        folder = await client.folder(media.library_id, media.item_id)
    except ValueError as err:
        raise BrowseError(
            translation_domain=DOMAIN,
            translation_key="media_not_supported",
        ) from err
    except MotifError as err:
        raise BrowseError(
            translation_domain=DOMAIN,
            translation_key="request_failed",
            translation_placeholders={"error": str(err)},
        ) from err
    return BrowseMedia(
        # The listing of a folder does not name it (LibraryFolder).
        title=library["name"],
        media_class=MediaClass.DIRECTORY,
        media_content_type=MediaType.MUSIC,
        media_content_id=str(media),
        can_play=bool(folder["entries"]),
        can_expand=True,
        thumbnail=_thumbnail(player, media, folder.get("coverItemId")),
        children=[
            _entry(player, media.library_id, entry)
            for entry in folder["entries"]
            if entry["type"] == "folder" or entry.get("supported", True)
        ],
    )


def _usable(library: dict[str, Any]) -> bool:
    """Leave out what cannot be started; `enabled` is told to administrators only."""
    return (
        library["rights"]["use"]
        and library.get("enabled", True)
        and library["availability"] != "unavailable"
    )


def _library(player: MediaPlayerEntity, library: dict[str, Any]) -> BrowseMedia:
    media = MediaId(library["id"])
    return BrowseMedia(
        title=library["name"],
        media_class=MediaClass.DIRECTORY,
        media_content_type=MediaType.MUSIC,
        media_content_id=str(media),
        can_play=True,
        can_expand=True,
        thumbnail=_thumbnail(
            player, media, next(iter(library.get("newestCovers", [])), None)
        ),
    )


def _entry(
    player: MediaPlayerEntity, library_id: str, entry: dict[str, Any]
) -> BrowseMedia:
    media = MediaId(library_id, entry["itemId"])
    is_folder = entry["type"] == "folder"
    title = entry.get("title") or entry["name"]
    if artist := entry.get("artist"):
        title = f"{artist} - {title}"
    return BrowseMedia(
        title=title,
        media_class=MediaClass.DIRECTORY if is_folder else MediaClass.TRACK,
        media_content_type=MediaType.MUSIC,
        media_content_id=str(media),
        can_play=True,
        can_expand=is_folder,
        thumbnail=_thumbnail(player, media, entry.get("coverItemId")),
    )


def _thumbnail(
    player: MediaPlayerEntity, media: MediaId, cover: str | None
) -> str | None:
    """Return an address on Home Assistant: a browser has no sign-in on motif."""
    if cover is None:
        return None
    return player.get_browse_image_url(MediaType.MUSIC, str(media), cover)
