"""Playing music in rooms."""

import asyncio
from typing import Any

from conftest import HomeAssistant
from fake_motif import ALBUM, COVER, LIBRARY, SONGS, FakeMotif, make_id
import pytest

ROOT = f"motif://library/{LIBRARY}"
FOLDER = {"media_content_id": f"{ROOT}/{ALBUM}", "media_content_type": "music"}
SONG = {
    "media_content_id": f"{ROOT}/{SONGS[3]['itemId']}",
    "media_content_type": "music",
}


async def _play(ha: HomeAssistant, room: str) -> dict[str, Any]:
    await ha.call("play_media", room, **FOLDER)
    return (await ha.until(lambda p: p[room]["state"] == "playing"))[room]


# Verifies: FR-PLAY-001, FR-PLAY-002, FR-AUDIO-017
async def test_play_and_control_a_folder(ha: HomeAssistant, motif: FakeMotif) -> None:
    kitchen = await _play(ha, "kitchen")
    assert kitchen["media_title"] == "Song 1"
    assert kitchen["media_artist"] == "Artist"
    assert kitchen["media_duration"] == 180
    assert "group_members" not in kitchen or not kitchen["group_members"]

    await ha.call("media_next_track", "kitchen")
    await ha.until(lambda p: p["kitchen"]["media_title"] == "Song 2")
    await ha.call("media_previous_track", "kitchen")
    await ha.until(lambda p: p["kitchen"]["media_title"] == "Song 1")
    await ha.call("media_seek", "kitchen", seek_position=70)
    await ha.until(lambda p: p["kitchen"]["media_position"] == 70)
    await ha.call("media_pause", "kitchen")
    await ha.until(lambda p: p["kitchen"]["state"] == "paused")
    await ha.call("media_play", "kitchen")
    await ha.until(lambda p: p["kitchen"]["state"] == "playing")
    await ha.call("repeat_set", "kitchen", repeat="all")
    await ha.until(lambda p: p["kitchen"]["repeat"] == "all")
    await ha.call("shuffle_set", "kitchen", shuffle=True)
    await ha.until(lambda p: p["kitchen"]["shuffle"] is True)
    await ha.call("media_stop", "kitchen")
    await ha.until(lambda p: p["kitchen"]["state"] == "idle")
    assert motif.sessions == {}


# Verifies: FR-PLAY-010
async def test_a_change_made_elsewhere_shows_at_once(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await _play(ha, "kitchen")
    session = motif.session_of("Kitchen")
    session["sourceStatus"] = "paused"
    motif.changed(session)
    await ha.until(lambda p: p["kitchen"]["state"] == "paused", limit=3)


# Verifies: FR-AUDIO-017
async def test_a_control_survives_a_change_it_has_not_seen(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await _play(ha, "kitchen")
    session = motif.session_of("Kitchen")
    session["incarnation"] += 1  # No event: it is still on its way.
    await ha.call("media_pause", "kitchen")
    assert session["sourceStatus"] == "paused"

    # "Next" was meant for the song on screen, not for the one after it.
    await ha.until(lambda p: p["kitchen"]["state"] == "paused")
    session["incarnation"] += 1
    session["file"]["currentPosition"] = 1
    session["file"]["currentFileName"] = "02 Song.flac"
    with pytest.raises(RuntimeError, match="stale_incarnation"):
        await ha.call("media_next_track", "kitchen")
    assert session["file"]["currentPosition"] == 1


# Verifies: FR-AUDIO-014
async def test_queue_a_song_at_the_end_next_or_now(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await _play(ha, "kitchen")
    await ha.call("play_media", "kitchen", enqueue="add", **SONG)
    songs = ["Song 1", "Song 2", "Song 3", "Song 4"]
    assert motif.titles_of("Kitchen") == [*songs, "Song 4"]

    await ha.call("play_media", "kitchen", enqueue="next", **FOLDER)
    assert motif.titles_of("Kitchen") == ["Song 1", *songs, *songs[1:], "Song 4"]

    await ha.call("play_media", "kitchen", enqueue="play", **SONG)
    assert motif.session_of("Kitchen")["file"]["currentPosition"] == 9
    assert len(motif.sessions) == 1


# Verifies: FR-AUDIO-014
async def test_a_song_goes_on_with_its_album_unless_it_replaces_the_queue(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    second = {**SONG, "media_content_id": f"{ROOT}/{SONGS[1]['itemId']}"}
    await ha.call("play_media", "kitchen", **second)
    assert motif.titles_of("Kitchen") == ["Song 2", "Song 3", "Song 4"]

    await ha.call("play_media", "kitchen", enqueue="replace", **second)
    assert motif.titles_of("Kitchen") == ["Song 2"]

    # Added to a silent room it is still only the song.
    await ha.call("play_media", "bedroom", enqueue="add", **second)
    assert motif.titles_of("Bedroom") == ["Song 2"]
    await ha.call("play_media", "living_room", enqueue="play", **second)
    assert motif.titles_of("Living room") == ["Song 2", "Song 3", "Song 4"]


# Verifies: FR-PLAY-013
async def test_rooms_join_and_leave(ha: HomeAssistant, motif: FakeMotif) -> None:
    await _play(ha, "bedroom")
    await _play(ha, "living_room")
    group = ["media_player.living_room", "media_player.bedroom"]
    await ha.call("join", "living_room", group_members=[group[1]])
    players = await ha.until(lambda p: p["bedroom"].get("group_members") == group)
    assert players["living_room"]["group_members"] == group
    assert len(motif.sessions) == 1

    await ha.call("unjoin", "bedroom")
    await ha.until(lambda p: p["bedroom"]["state"] == "idle")
    assert motif.session_of("Living room")

    # Other music in one room leaves the others alone.
    await ha.call("join", "living_room", group_members=[group[1]])
    await _play(ha, "bedroom")
    assert len(motif.sessions) == 2


# Verifies: FR-AUDIO-009, FR-AUDIO-010
async def test_the_volume_of_a_room_leaves_the_others_alone(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    # Without a pause, as in an automation.
    await ha.call("play_media", "living_room", **FOLDER)
    await ha.call("volume_set", "living_room", volume_level=0.4)
    await ha.until(lambda p: p["living_room"]["volume_level"] == 0.4)
    assert motif.session_of("Living room")["masterVolume"] == 40

    await ha.call("join", "living_room", group_members=["media_player.kitchen"])
    await ha.until(lambda p: p["kitchen"].get("volume_level") == 0.4)
    # Louder than the master, then quieter.
    for level in (0.8, 0.2, 0):
        await ha.call("volume_set", "kitchen", volume_level=level)
        assert motif.output_of("Kitchen") == [level * 100]
        assert motif.output_of("Living room") == [40, 40]
        await ha.until(lambda p, v=level: p["kitchen"]["volume_level"] == v)

    # Changed a moment ago by somebody else: the event is not here yet.
    members = motif.session_of("Kitchen")["members"]
    [member] = [m for m in members if m["speaker"]["name"].startswith("Kitchen")]
    member.update(individualVolume=100, outputVolume=40)
    await ha.call("volume_set", "kitchen", volume_level=0)
    assert motif.output_of("Kitchen") == [0]


# Verifies: FR-AUDIO-009, FR-PLAY-011
@pytest.mark.parametrize("known", [True, False])
async def test_the_volume_works_around_an_offline_speaker(
    ha: HomeAssistant, motif: FakeMotif, known: bool
) -> None:
    await ha.call("play_media", "living_room", **FOLDER)
    await ha.call("volume_set", "living_room", volume_level=0.4)
    await ha.call("join", "living_room", group_members=["media_player.kitchen"])
    if known:
        await _take_offline(motif, "Living room", 1)
    else:  # No event: it is still on its way.
        motif.rooms[make_id("Living room")]["members"][1]["online"] = False

    await ha.call("volume_set", "kitchen", volume_level=0.8)
    assert motif.output_of("Kitchen") == [80]
    assert motif.output_of("Living room")[0] == 40
    await ha.call("volume_set", "living_room", volume_level=0.6)
    assert motif.output_of("Living room")[0] == 60
    assert motif.output_of("Kitchen") == [80]

    # Alone, over the master volume. What the room shows is what can be heard.
    motif.changed(motif.session_of("Kitchen"))
    await ha.call("unjoin", "kitchen")
    await ha.call("volume_set", "living_room", volume_level=0.7)
    assert motif.session_of("Living room")["masterVolume"] == 70
    await ha.until(lambda p: p["living_room"]["volume_level"] == 0.7)


async def _take_offline(motif: FakeMotif, room: str, speaker: int) -> None:
    """Take a speaker offline and wait until Home Assistant has read it."""
    motif.rooms[make_id(room)]["members"][speaker]["online"] = False
    reads = motif.requests.count("listPlaybackSessions")
    motif.changed(motif.session_of(room))
    while motif.requests.count("listPlaybackSessions") == reads:
        await asyncio.sleep(0.01)
    await asyncio.sleep(0.1)


# Verifies: FR-AUDIO-010, FR-PLAY-013
async def test_a_room_that_was_turned_down_in_a_group_gets_loud_again_alone(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await ha.call("play_media", "living_room", **FOLDER)
    await ha.call("volume_set", "living_room", volume_level=0.8)
    await ha.call("join", "living_room", group_members=["media_player.kitchen"])
    await ha.call("volume_set", "living_room", volume_level=0.2)
    # One of its speakers is quieter than the other, and stays so.
    quiet = motif.session_of("Living room")["members"][1]
    quiet["individualVolume"] //= 2
    motif.changed(motif.session_of("Living room"))
    await ha.call("unjoin", "kitchen")
    assert await ha.until(lambda p: p["living_room"]["volume_level"] == 0.2)

    await ha.call("volume_set", "living_room", volume_level=0.9)
    assert motif.output_of("Living room") == [90, 43]
    await ha.until(lambda p: p["living_room"]["volume_level"] == 0.9)
    await ha.call("volume_set", "living_room", volume_level=0)
    await ha.call("volume_set", "living_room", volume_level=0.5)
    assert motif.output_of("Living room") == [50, 24]


# Verifies: FR-PLAY-013, FR-PLAY-011
async def test_a_room_leaves_a_group_whose_other_speakers_are_offline(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await ha.call("play_media", "kitchen", **FOLDER)
    await ha.call("join", "kitchen", group_members=["media_player.bedroom"])
    await _take_offline(motif, "Kitchen", 0)
    await ha.call("play_media", "bedroom", **SONG)
    assert motif.titles_of("Bedroom") == ["Song 4"]
    assert len(motif.sessions) == 1


# Verifies: FR-AUDIO-009, FR-APP-006
async def test_a_refused_volume_leaves_every_room_as_it_was(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await ha.call("play_media", "living_room", **FOLDER)
    await ha.call("volume_set", "living_room", volume_level=0.4)
    await ha.call("join", "living_room", group_members=["media_player.kitchen"])
    motif.forbidden.add(make_id("Living room 1"))
    with pytest.raises(RuntimeError, match="forbidden"):
        await ha.call("volume_set", "kitchen", volume_level=0.8)
    assert motif.output_of("Kitchen") == [40]
    assert motif.output_of("Living room") == [40, 40]


# Verifies: FR-PLAY-001, FR-PLAY-002
async def test_play_and_stop_after_the_playback_ended_by_itself(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await _play(ha, "kitchen")
    motif.sessions.clear()  # No event: it is still on its way.
    await ha.call("play_media", "kitchen", **SONG)
    assert motif.titles_of("Kitchen") == ["Song 4"]

    motif.sessions.clear()
    await ha.call("media_stop", "kitchen")
    await ha.until(lambda p: p["kitchen"]["state"] == "idle")


# Verifies: FR-AUDIO-014
async def test_play_next_goes_on_when_the_song_changes_meanwhile(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await _play(ha, "kitchen")
    # The first edit appends; the third moves the second song.
    motif.before_edit = (3, lambda: motif.next_song("Kitchen"))
    await ha.call("play_media", "kitchen", enqueue="next", **FOLDER)
    songs = ["Song 1", "Song 2", "Song 3", "Song 4"]
    assert motif.titles_of("Kitchen") == ["Song 1", *songs, *songs[1:]]


# Verifies: FR-AUDIO-014
async def test_a_song_is_queued_when_the_playing_one_ends_right_then(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await _play(ha, "kitchen")
    motif.before_edit = (1, lambda: motif.next_song("Kitchen"))
    await ha.call("play_media", "kitchen", enqueue="add", **SONG)
    assert motif.titles_of("Kitchen") == [
        "Song 1",
        "Song 2",
        "Song 3",
        "Song 4",
        "Song 4",
    ]


# Verifies: FR-PLAY-010
async def test_an_action_does_not_move_the_position_of_another_room(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await _play(ha, "bedroom")
    before = await _play(ha, "kitchen")
    await asyncio.sleep(3)
    motif.slow_read = 1  # What the action itself shows, not the read after it.
    await ha.call("media_pause", "bedroom")
    kitchen = (await ha.until(lambda p: p["bedroom"]["state"] == "paused"))["kitchen"]
    key = "media_position_updated_at"
    assert kitchen[key] == before[key]


# Verifies: FR-APP-017, FR-AUDIO-021
async def test_browse_the_library_with_covers(ha: HomeAssistant) -> None:
    async def browse(**values: str) -> dict[str, Any]:
        player = "media_player.kitchen"
        return await ha.command("media_player/browse_media", entity_id=player, **values)

    root = await browse()
    # After what the music offers. Without the unavailable library and the one it may only manage.
    assert [child["title"] for child in root["children"]][8:] == ["Library"]

    library = root["children"][8]
    folder = (await browse(**_media(library)))["children"][0]
    assert folder["can_expand"]
    assert await ha.raw(folder["thumbnail"]) == COVER

    songs = (await browse(**_media(folder)))["children"]
    # Without the file motif cannot play.
    assert [song["title"] for song in songs] == [
        f"Song {i} · Artist" for i in range(1, 5)
    ]
    await ha.call("play_media", "kitchen", **_media(songs[1]))
    kitchen = (await ha.until(lambda p: p["kitchen"]["state"] == "playing"))["kitchen"]
    assert kitchen["media_title"] == "Song 2"
    assert await ha.raw(kitchen["entity_picture"]) == COVER


def _media(item: dict[str, Any]) -> dict[str, str]:
    return {key: item[key] for key in ("media_content_id", "media_content_type")}


# Verifies: FR-AUDIO-023
async def test_a_phone_shows_its_song_and_only_its_controls(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.play_phone("Kitchen")
    kitchen = (await ha.until(lambda p: p["kitchen"]["state"] == "playing"))["kitchen"]
    assert kitchen["media_title"] == "Phone song"
    assert await ha.raw(kitchen["entity_picture"]) == COVER + b" of the phone"
    with pytest.raises(RuntimeError, match="does not support"):
        await ha.call("media_previous_track", "kitchen")
    with pytest.raises(RuntimeError, match="Only music from a library has a queue"):
        await ha.call("play_media", "kitchen", enqueue="add", **SONG)


# Verifies: FR-AUDIO-004
async def test_spotify_shows_its_song_sign_and_link(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.play_spotify("Kitchen")
    kitchen = (await ha.until(lambda p: p["kitchen"]["state"] == "playing"))["kitchen"]
    assert kitchen["media_title"] == "Spotify song"
    assert kitchen["media_artist"] == "Spotify artist"
    assert kitchen["media_album_name"] == "Spotify album"
    assert kitchen["icon"] == "mdi:spotify"
    assert kitchen["spotify_url"].startswith("https://open.spotify.com/track/")
    assert await ha.raw(kitchen["entity_picture"]) == COVER + b" of the phone"

    await ha.call("media_stop", "kitchen")
    kitchen = (await ha.until(lambda p: p["kitchen"]["state"] == "idle"))["kitchen"]
    assert "icon" not in kitchen
    assert "spotify_url" not in kitchen


# Verifies: FR-APP-006
async def test_refusals_say_why(ha: HomeAssistant, motif: FakeMotif) -> None:
    async def refused(text: str, service: str, **data: Any) -> None:
        with pytest.raises(RuntimeError, match=text):
            await ha.call(service, "kitchen", **data)

    group = {"group_members": ["media_player.bedroom"]}
    await refused("Nothing is playing", "join", **group)
    await refused("cannot play announcements", "play_media", announce=True, **SONG)
    other = {"media_content_id": "https://example.org/a", "media_content_type": "music"}
    await refused("only plays music from its own", "play_media", **other)
    unknown = {**SONG, "media_content_id": f"motif://library/{make_id('x')}/../../x"}
    await refused("only plays music from its own", "play_media", **unknown)

    await _play(ha, "kitchen")
    library = {"media_content_id": ROOT, "media_content_type": "music"}
    await refused("not a whole library", "play_media", enqueue="add", **library)
    motif.hidden.add("Bedroom")
    await refused("speaker_busy", "join", **group)
    motif.hidden.clear()
