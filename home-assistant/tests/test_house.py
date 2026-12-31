"""The floor plan that the card on the dashboard draws."""

import asyncio
from typing import Any

from conftest import HomeAssistant
from fake_motif import FakeMotif


async def _look(ha: HomeAssistant) -> Any:
    """Subscribe as the card does, and return the first message."""
    await ha.command("motif/house")
    return await ha.event()


def _room(floor: dict[str, Any], name: str) -> dict[str, Any]:
    return next(room for room in floor["rooms"] if room["name"] == name)


# Verifies: FR-ROOM-011, FR-ROOM-012
async def test_the_plan_has_the_floors_with_places_and_sizes(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.arrange("Living room", "Ground floor", (-300, 0), (600, 400))
    motif.arrange("Kitchen", "Ground floor", (200, -50), (400, 300))
    motif.arrange("Bedroom", None)
    lowest, ground = (await _look(ha))["floors"]

    # As in motif, the rooms without a floor are the lowest level.
    assert lowest["name"] is None
    assert [room["name"] for room in lowest["rooms"]] == ["Bedroom"]
    assert (lowest["width"], lowest["depth"]) == (4.2, 3.4)

    assert ground["name"] == "Ground floor"
    assert (ground["width"], ground["depth"]) == (10, 4)
    living, kitchen = (_room(ground, name) for name in ("Living room", "Kitchen"))
    assert (living["x"], living["y"], living["width"], living["depth"]) == (0, 0, 6, 4)
    # The kitchen's middle is 5 m to the right of the living room's and 0.5 m behind.
    assert (kitchen["x"], kitchen["y"]) == (6, 0)
    assert kitchen["entity_id"] == "media_player.kitchen"


# Verifies: FR-APP-016
async def test_a_room_has_the_colour_and_the_hills_it_has_in_motif(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    for number in range(1, 11):
        motif.add_room(f"Room {number}")
    await ha.until(lambda p: "room_10" in p)
    [floor] = (await _look(ha))["floors"]
    # Made by placeHue and placeFigure of web/src/theme/light/placeColour.ts.
    assert {room["name"]: (room["hue"], room["figure"]) for room in floor["rooms"]} == {
        "Living room": (170, [4, 2, 0, 2, 4]),
        "Kitchen": (50, [1, 1, 4, 1, 1]),
        "Bedroom": (145, [4, 1, 3, 0, 2]),
        "Room 1": (5, [0, 0, 2, 4, 4]),
        "Room 2": (145, [4, 0, 3, 0, 4]),
        "Room 3": (190, [0, 3, 4, 2, 3]),
        "Room 4": (290, [2, 4, 2, 0, 2]),
        "Room 5": (50, [4, 1, 3, 0, 2]),
        "Room 6": (325, [0, 4, 4, 4, 0]),
        "Room 7": (215, [0, 4, 4, 1, 1]),
        "Room 8": (5, [4, 4, 2, 0, 0]),
        "Room 9": (250, [0, 2, 4, 2, 0]),
        "Room 10": (25, [2, 0, 2, 4, 2]),
    }


# Verifies: FR-ROOM-012
async def test_rooms_without_a_place_stand_below_and_never_overlap(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.arrange("Living room", "Ground floor", (0, 0), (500, 400))
    motif.arrange("Kitchen", "Ground floor", None, (10000, 100))
    for name in ("Bedroom", "Bath", "Study"):
        if name != "Bedroom":
            motif.add_room(name)
        motif.arrange(name, "Ground floor")
    await ha.until(lambda p: "study" in p)
    [ground] = (await _look(ha))["floors"]
    # A hall does not make the others tiny, and a corridor stays wide enough to tap.
    hall = _room(ground, "Kitchen")
    assert (hall["width"], hall["depth"]) == (13, 1.2)
    rooms = ground["rooms"]
    assert len(rooms) == 5
    for room in rooms:
        assert 0 <= room["x"] <= ground["width"] - room["width"] + 0.01
        assert 0 <= room["y"] <= ground["depth"] - room["depth"] + 0.01
        for other in rooms:
            assert (
                room is other
                or room["x"] + room["width"] <= other["x"] + 0.01
                or other["x"] + other["width"] <= room["x"] + 0.01
                or room["y"] + room["depth"] <= other["y"] + 0.01
                or other["y"] + other["depth"] <= room["y"] + 0.01
            )


# Verifies: FR-ROOM-012, FR-PLAY-010
async def test_a_card_follows_changes_and_costs_nothing_when_closed(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    assert "listFloors" not in motif.requests
    subscription = await ha.subscribe("motif/house")
    assert len((await ha.event())["floors"]) == 1
    motif.arrange("Kitchen", "Attic")
    while [f["name"] for f in (await ha.event())["floors"]] != [None, "Attic"]:
        pass

    # A server that restarts: the card hears of it and of the way back.
    entry = (await ha.entries())[0]["entry_id"]
    await ha.rest("POST", f"/api/config/config_entries/entry/{entry}/reload")
    while await ha.event() != {"ended": True}:
        pass
    subscription = await ha.subscribe("motif/house")
    await ha.event()
    await ha.command("unsubscribe_events", subscription=subscription)
    motif.requests.clear()
    motif.arrange("Kitchen", None)
    # Longer than the pause after an event (_EVENT_COOLDOWN).
    await asyncio.sleep(1.5)
    assert "listRooms" in motif.requests
    assert "listFloors" not in motif.requests


# Verifies: FR-ROOM-012
async def test_a_change_during_a_read_of_the_plan_is_not_missed(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.arrange("Kitchen", None, None, (400, 300))
    await _look(ha)
    motif.slow_plan = 1.5
    motif.arrange("Kitchen", "Attic", None, (400, 300))
    await asyncio.sleep(1)
    motif.arrange("Kitchen", "Cellar", None, (400, 300))
    while [f["name"] for f in (await ha.event())["floors"]] != [None, "Cellar"]:
        pass


# Verifies: FR-ROOM-011
async def test_a_renamed_player_keeps_its_room(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await _look(ha)
    rename = {"entity_id": "media_player.kitchen", "new_entity_id": "media_player.cook"}
    await ha.command("config/entity_registry/update", **rename)
    while _room((await ha.event())["floors"][0], "Kitchen")["entity_id"] != (
        "media_player.cook"
    ):
        pass
    # The other tests share this Home Assistant.
    back = {"entity_id": "media_player.cook", "new_entity_id": "media_player.kitchen"}
    await ha.command("config/entity_registry/update", **back)


# Verifies: FR-AUTH-017
async def test_a_removed_token_is_not_called_too_old(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.tokens.clear()
    assert await _look(ha) == {"problem": "unavailable"}


# Verifies: FR-AUTH-017, FR-APP-006
async def test_the_card_says_that_motif_is_too_old(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.closed_reads = True
    assert await _look(ha) == {"problem": "outdated"}
    assert await ha.flows(motif) == []


# Verifies: FR-APP-006
async def test_the_card_is_served_and_loaded_with_every_page(ha: HomeAssistant) -> None:
    page = (await ha.raw("/")).decode()
    start = page.index("/motif/motif-house-card.js")
    address = page[start : page.index('"', start)]
    assert address.endswith("?v=0.4.0")
    assert b"motif-house-card" in await ha.raw(address)
