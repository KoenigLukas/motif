"""What a room has beside its player, and the file for a bug report."""

import asyncio
from datetime import UTC, datetime, timedelta
import json

from conftest import HomeAssistant
from fake_motif import ALBUM, LIBRARY, FakeMotif, make_id
import pytest

FOLDER = {
    "media_content_id": f"motif://library/{LIBRARY}/{ALBUM}",
    "media_content_type": "music",
}


# Verifies: FR-PLAY-002, FR-PLAY-013
async def test_the_sleep_timer_is_set_shown_and_cleared(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await ha.until_state("sensor.kitchen_sleep_timer", "unknown")
    await ha.call("play_media", "kitchen", **FOLDER)
    await ha.call("join", "kitchen", group_members=["media_player.bedroom"])

    before = datetime.now(UTC)
    await ha.call("set_sleep_timer", "kitchen", domain="motif", minutes=30)
    # The timer belongs to the playback, so each of its rooms shows it.
    for room in ("kitchen", "bedroom"):
        for _ in range(200):
            shown = await ha.rest("GET", f"/api/states/sensor.{room}_sleep_timer")
            if shown["state"] != "unknown":
                break
            await asyncio.sleep(0.05)
        left = datetime.fromisoformat(shown["state"]) - before
        assert abs(left - timedelta(minutes=30)) < timedelta(seconds=10)
    await ha.until_state("sensor.living_room_sleep_timer", "unknown")

    await ha.call("clear_sleep_timer", "bedroom", domain="motif")
    await ha.until_state("sensor.kitchen_sleep_timer", "unknown")
    assert "sleepAt" not in motif.session_of("Kitchen")


# Verifies: FR-PLAY-002, FR-APP-006
async def test_a_sleep_timer_needs_music_and_clearing_it_does_not(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    with pytest.raises(RuntimeError, match="Nothing is playing"):
        await ha.call("set_sleep_timer", "kitchen", domain="motif", minutes=30)
    await ha.call("clear_sleep_timer", "kitchen", domain="motif")
    assert "setSleepTimer" not in motif.requests


# Verifies: FR-ROOM-004
async def test_an_offline_speaker_is_a_problem_of_its_room(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await ha.until_state("binary_sensor.living_room_speakers", "off")
    speaker = motif.rooms[make_id("Living room")]["members"][1]
    speaker["online"] = False
    motif.publish("speaker", speaker["id"])
    attributes = await ha.until_state("binary_sensor.living_room_speakers", "on")
    assert attributes["offline"] == ["Living room 1"]
    await ha.until_state("binary_sensor.kitchen_speakers", "off")

    speaker["online"] = True
    motif.publish("speaker", speaker["id"])
    await ha.until_state("binary_sensor.living_room_speakers", "off")


# Verifies: FR-AUTH-017, FR-PLAY-007
async def test_the_diagnostics_hold_no_secret_and_no_name(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await ha.call("play_media", "kitchen", **FOLDER)
    motif.play_phone("Bedroom")
    await ha.until(lambda p: p["bedroom"]["state"] == "playing")

    [entry] = await ha.entries()
    path = f"/api/diagnostics/config_entry/{entry['entry_id']}"
    data = (await ha.rest("GET", path))["data"]
    assert len(data["rooms"]) == 3
    assert len(data["playbacks"]) == 2
    assert data["last_read_worked"] is True
    text = json.dumps(data)
    [token] = motif.tokens
    for private in (
        *(token, motif.url, motif.fingerprint, "BEGIN CERTIFICATE"),
        *("Kitchen", "Living room", ': "Song', ': "Artist', ': "Album', "Phone"),
    ):
        assert private not in text
