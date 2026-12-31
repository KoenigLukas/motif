"""The media content IDs that automations store."""

from dataclasses import dataclass
from typing import Any
from urllib.parse import quote, unquote

LIBRARY_ROOT = "motif://library"
MUSIC_ROOT = "motif://music"

# Lists to look into, and what holds songs: by itself, or with a key (MusicView).
LISTS = ("playlists", "artists", "albums", "genres")
PLAIN_VIEWS = ("favourites", "recentlyAdded", "recentlyPlayed", "mostPlayed")
KEYED_VIEWS = ("playlist", "artist", "album", "genre")


@dataclass(frozen=True)
class MediaId:
    """A library, or a file or folder in one."""

    library_id: str
    item_id: str | None = None

    def __str__(self) -> str:
        """Return the form that automations store."""
        return "/".join(filter(None, (LIBRARY_ROOT, self.library_id, self.item_id)))

    @classmethod
    def parse(cls, value: str) -> MediaId:
        """Read a media content ID; raises ValueError for another program's."""
        parts = _parts(LIBRARY_ROOT, value)
        if len(parts) > 2:
            raise ValueError(value)
        return cls(*parts)

    def source(self, *, go_on: bool) -> dict[str, Any]:
        """Return what startPlayback plays: with go_on also the songs after a file."""
        source = {
            "kind": "file",
            "libraryId": self.library_id,
            "continueFolder": go_on,
        }
        return {**source, "itemId": self.item_id} if self.item_id else source


@dataclass(frozen=True)
class MusicId:
    """Songs of the music library as one of its lists shows them, or one of them."""

    view: str
    key: str | None = None
    # The library and the item of one song in it.
    song: tuple[str, str] | None = None

    def __str__(self) -> str:
        """Return the form that automations store."""
        key = [quote(self.key, safe="")] if self.key else []
        return "/".join([MUSIC_ROOT, self.view, *key, *(self.song or ())])

    @classmethod
    def parse(cls, value: str) -> MusicId:
        """Read a media content ID; raises ValueError for another one."""
        view, *rest = _parts(MUSIC_ROOT, value)
        key = None
        if view in KEYED_VIEWS and rest:
            key = unquote(rest.pop(0))
        elif view not in PLAIN_VIEWS:
            raise ValueError(value)
        if len(rest) not in (0, 2):
            raise ValueError(value)
        return cls(view, key, (rest[0], rest[1]) if rest else None)

    @property
    def all(self) -> dict[str, str]:
        """The whole list, as a MusicSelection."""
        return {"view": self.view, **({"key": self.key} if self.key else {})}

    def selection(self) -> dict[str, Any]:
        """Return what is meant: the list, or only its song."""
        if self.song:
            return {"view": "songs", "songs": [_reference(self.song)]}
        return self.all

    def source(self, *, go_on: bool) -> dict[str, Any]:
        """Return what startPlayback plays: with go_on also the songs after a song."""
        if self.song and go_on:
            start = _reference(self.song)
            return {"kind": "music", "selection": self.all, "startAt": start}
        return {"kind": "music", "selection": self.selection()}


def parse_media(value: str) -> MediaId | MusicId:
    """Read any media content ID that plays; raises ValueError for another one."""
    if value.startswith(f"{MUSIC_ROOT}/"):
        return MusicId.parse(value)
    return MediaId.parse(value)


def _parts(root: str, value: str) -> list[str]:
    head, _, rest = value.partition(f"{root}/")
    parts = rest.split("/")
    if head or not all(parts):
        raise ValueError(value)
    return parts


def _reference(song: tuple[str, str]) -> dict[str, str]:
    return {"libraryId": song[0], "itemId": song[1]}
