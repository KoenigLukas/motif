"""The music library in the media browser."""

from typing import Any

from conftest import HomeAssistant
from fake_motif import (
    COVER,
    GENRE,
    LIBRARY,
    MUSIC_ALBUM,
    PLAYLIST,
    SONGS,
    FakeMotif,
)
import pytest

PLAYER = "media_player.kitchen"


async def _browse(ha: HomeAssistant, item: dict[str, Any] | None = None) -> Any:
    return await ha.command(
        "media_player/browse_media", entity_id=PLAYER, **(_media(item) if item else {})
    )


def _media(item: dict[str, Any]) -> dict[str, str]:
    return {key: item[key] for key in ("media_content_id", "media_content_type")}


def _music(rest: str) -> dict[str, str]:
    return {
        "media_content_id": f"motif://music/{rest}",
        "media_content_type": "music",
    }


def _child(node: dict[str, Any], title: str) -> dict[str, Any]:
    return next(child for child in node["children"] if child["title"] == title)


# Verifies: FR-AUDIO-013, FR-APP-017
async def test_browse_and_play_the_music_by_its_lists(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    root = await _browse(ha)
    assert [child["title"] for child in root["children"]] == [
        *("Playlists", "Favourites", "Artists", "Albums", "Genres"),
        *("Recently added", "Recently played", "Most played", "Library"),
    ]
    for way, name in (("Artists", "Artist"), ("Genres", GENRE)):
        entry = _child(await _browse(ha, _child(root, way)), name)
        assert await ha.raw(entry["thumbnail"]) == COVER
        inside = await _browse(ha, entry)
        assert inside["title"] == name
        album = _child(inside, "Album songs · Artist")
        songs = await _browse(ha, album)
        assert songs["title"] == "Album songs"
        assert len(songs["children"]) == 4
        # The whole artist or genre plays too.
        await ha.call("play_media", "kitchen", **_media(entry))
        assert motif.titles_of("Kitchen") == [song["title"] for song in SONGS]

    playlist = _child(await _browse(ha, _child(root, "Playlists")), "Sunday")
    songs = await _browse(ha, playlist)
    assert songs["title"] == "Sunday"
    await ha.call("play_media", "kitchen", **_media(playlist))
    backwards = ["Song 4", "Song 3", "Song 2", "Song 1"]
    assert motif.titles_of("Kitchen") == backwards

    # A song goes on with the list it was picked from.
    await ha.call("play_media", "kitchen", **_media(songs["children"][2]))
    assert motif.titles_of("Kitchen") == backwards[2:]
    await ha.call(
        "play_media", "kitchen", enqueue="replace", **_media(songs["children"][2])
    )
    assert motif.titles_of("Kitchen") == ["Song 2"]


# Verifies: FR-AUDIO-013
async def test_a_song_without_an_album_is_under_its_artist_and_genre(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.has_single = True
    root = await _browse(ha)
    for way, name in (("Artists", "Artist"), ("Genres", GENRE)):
        entry = _child(await _browse(ha, _child(root, way)), name)
        inside = await _browse(ha, entry)
        assert [child["title"] for child in inside["children"]] == [
            "Album songs · Artist",
            "Song 4 · Artist",
        ]
        assert inside["can_play"]
    await ha.call("play_media", "kitchen", **_media(inside["children"][1]))
    assert motif.titles_of("Kitchen") == ["Song 4"]


# Verifies: FR-AUDIO-014
async def test_lists_join_the_queue_next_now_and_at_the_end(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await ha.call("play_media", "kitchen", **_music(f"album/{MUSIC_ALBUM}"))
    album = ["Song 1", "Song 2", "Song 3", "Song 4"]
    favourites = ["Song 2", "Song 3"]
    await ha.call("play_media", "kitchen", enqueue="add", **_music("favourites"))
    assert motif.titles_of("Kitchen") == [*album, *favourites]
    await ha.call("play_media", "kitchen", enqueue="next", **_music("favourites"))
    assert motif.titles_of("Kitchen") == [
        *(album[0], *favourites, *album[1:], *favourites)
    ]
    one = f"playlist/{PLAYLIST}/{LIBRARY}/{SONGS[3]['itemId']}"
    await ha.call("play_media", "kitchen", enqueue="play", **_music(one))
    assert motif.titles_of("Kitchen")[8:] == ["Song 4"]
    assert motif.session_of("Kitchen")["file"]["currentPosition"] == 8


# Verifies: FR-AUDIO-013
async def test_search_names_the_exact_match_first(ha: HomeAssistant) -> None:
    async def search(words: str, **values: Any) -> list[str]:
        answer = await ha.command(
            "media_player/search_media",
            entity_id=PLAYER,
            search_query=words,
            **values,
        )
        return [item["title"] for item in answer["result"]]

    assert await search("song") == [
        "Album songs · Artist",
        *(f"Song {i} · Artist" for i in range(1, 5)),
    ]
    assert (await search("SONG 3")) == ["Song 3 · Artist"]
    assert (await search("album songs"))[0] == "Album songs · Artist"
    assert await search("sunday", media_filter_classes=["playlist"]) == ["Sunday"]
    assert await search("sunday", media_filter_classes=["artist"]) == []
    assert await search("  ") == []


# Verifies: FR-AUDIO-013
async def test_a_long_list_is_read_in_pages(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.many_albums = 1200
    albums = await _browse(ha, _music("albums"))
    ids = [child["media_content_id"] for child in albums["children"]]
    assert len(ids) == len(set(ids)) == 1201


# Verifies: FR-AUTH-017, FR-APP-006
async def test_an_older_motif_keeps_its_libraries_and_its_sign_in(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.closed_reads = True
    root = await _browse(ha)
    assert [child["title"] for child in root["children"]] == ["Library"]
    with pytest.raises(RuntimeError, match="too old for this"):
        await _browse(ha, _music("albums"))
    with pytest.raises(RuntimeError, match="only plays music from its own"):
        await _browse(ha, _music("albums/nonsense"))
    # Nobody is asked to sign in again.
    assert await ha.flows(motif) == []
    await ha.until(lambda p: p["kitchen"]["state"] == "idle")
