"""Staying connected and up to date."""

import asyncio

from conftest import HomeAssistant
from fake_motif import ALBUM, LIBRARY, FakeMotif, make_id

FOLDER = {
    "media_content_id": f"motif://library/{LIBRARY}/{ALBUM}",
    "media_content_type": "music",
}


# Verifies: FR-PLAY-010
async def test_rooms_return_after_a_restart_of_the_server(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await motif.stop()
    # Without the stream only the next read notices.
    await ha.command(
        "call_service",
        domain="homeassistant",
        service="update_entity",
        service_data={"entity_id": "media_player.kitchen"},
    )
    await ha.until(lambda players: players["kitchen"]["state"] == "unavailable")
    await motif.start()
    await ha.until(lambda players: players["kitchen"]["state"] == "idle")


# Verifies: FR-AUTH-017
async def test_removing_motif_gives_the_token_back(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await ha.reload()
    assert motif.sign_ins == len(motif.tokens) == 1
    await ha.clean_up()
    assert await ha.players() == {}
    assert motif.tokens == {}


# Verifies: FR-PLAY-010
async def test_a_change_during_a_slow_read_is_not_missed(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await ha.call("play_media", "kitchen", **FOLDER)
    motif.slow_read = 1
    session = motif.session_of("Kitchen")
    motif.changed(session)
    while motif.reading == 0:
        await asyncio.sleep(0.01)
    # The answer under way does not hold it any more.
    session["sourceStatus"] = "paused"
    motif.changed(session)
    await ha.until(lambda players: players["kitchen"]["state"] == "paused", limit=5)


# Verifies: FR-ROOM-001, FR-ROOM-002, FR-ROOM-003
async def test_rooms_come_change_and_go(ha: HomeAssistant, motif: FakeMotif) -> None:
    garden = motif.add_room("Garden")
    await ha.until(lambda players: "garden" in players)

    motif.rooms[garden]["name"] = "Terrace"
    motif.publish("room", garden)
    # Automations keep their ID; only the name follows.
    await ha.until(lambda players: players["garden"]["friendly_name"] == "Terrace")
    motif.rooms[garden]["name"] = "Garden"

    motif.remove_room("Garden")
    await ha.until(lambda players: "garden" not in players)
    devices = await ha.command("config/device_registry/list")
    names = {d["name"] for d in devices if d["manufacturer"] == "motif"}
    assert names == {"Living room", "Kitchen", "Bedroom"}


# Verifies: FR-PLAY-005, FR-PLAY-007
async def test_a_playback_of_somebody_else_is_only_on(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.hidden.add("Kitchen")
    motif.publish("room", make_id("Kitchen"))
    players = await ha.until(lambda players: players["kitchen"]["state"] == "on")
    assert "media_title" not in players["kitchen"]
