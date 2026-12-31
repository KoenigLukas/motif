"""The floor plan for the card on the dashboard (ADR 0194)."""

import asyncio
from collections.abc import Callable
from datetime import timedelta
import logging
from pathlib import Path
from typing import Any

from homeassistant.auth.permissions.const import POLICY_READ
from homeassistant.components import websocket_api
from homeassistant.components.frontend import add_extra_js_url
from homeassistant.components.http import StaticPathConfig
from homeassistant.config_entries import ConfigEntryState
from homeassistant.core import Event, HomeAssistant, callback
from homeassistant.helpers import entity_registry as er
from homeassistant.helpers.debounce import Debouncer
from homeassistant.helpers.update_coordinator import DataUpdateCoordinator, UpdateFailed
from homeassistant.loader import async_get_integration
import voluptuous as vol

from .api import MotifClient, MotifError, MotifOutdatedError
from .const import DOMAIN

_LOGGER = logging.getLogger(__name__)

_CARD = "motif-house-card.js"
# One drag in motif changes several rooms.
_EVENT_COOLDOWN = 0.5
# Changes arrive as events; this only makes up for a read that failed.
_POLL_INTERVAL = timedelta(minutes=5)
# What the plan is made of (ChangeEvent.resourceType).
_RELEVANT = {"floor", "room", "roomPlan", "rights"}
# How motif draws a room: as large as its plan, within limits, in metres.
_LONGEST, _SHORTEST = 13.0, 1.2
_WITHOUT_PLAN = (4.2, 3.4)
_GAP = 0.75
# Rooms without a place fill rows at least this wide.
_ROW = 10.0
# The colours and hills of rooms in motif (web/src/theme/hue.ts, light/placeColour.ts).
_HUES = (5, 50, 145, 215, 290, 325, 25, 170, 250, 190)
_FIGURES = (
    (0, 3, 4, 2, 3),
    (4, 1, 3, 0, 2),
    (2, 0, 2, 4, 2),
    (4, 2, 0, 2, 4),
    (0, 2, 4, 2, 0),
    (4, 4, 2, 0, 0),
    (0, 0, 2, 4, 4),
    (4, 0, 3, 0, 4),
    (2, 4, 2, 0, 2),
    (0, 4, 4, 1, 1),
    (1, 1, 4, 1, 1),
    (0, 4, 4, 4, 0),
)

type Floors = list[dict[str, Any]]


class MotifHouse(DataUpdateCoordinator[Floors]):
    """Reads floors, places and sizes, only while a card looks at them."""

    def __init__(self, hass: HomeAssistant, entry: Any, client: MotifClient) -> None:
        """Wait for a card."""
        super().__init__(
            hass,
            _LOGGER,
            config_entry=entry,
            name=f"{DOMAIN} house",
            # Runs only while a card listens.
            update_interval=_POLL_INTERVAL,
            request_refresh_debouncer=Debouncer(
                hass, _LOGGER, cooldown=_EVENT_COOLDOWN, immediate=False
            ),
        )
        self.client = client
        self.is_outdated = False
        self._listening = 0
        self._changes = 0
        self._ends: set[Callable[[], None]] = set()

    async def async_note_event(self, event: dict[str, Any]) -> None:
        """Read again when an event may change the plan."""
        if self._listening and (
            event.get("resourceType") in _RELEVANT
            or event.get("type", "resync") == "resync"
        ):
            self._changes += 1
            await self.async_request_refresh()

    @callback
    def async_look(
        self, changed: Callable[[], None], ended: Callable[[], None]
    ) -> Callable[[], None]:
        """Tell a card about changes, and when this server is unloaded."""
        stop = self.async_add_listener(changed)
        self._listening += 1
        self._ends.add(ended)

        @callback
        def leave() -> None:
            if ended in self._ends:
                self._ends.remove(ended)
                self._listening -= 1
                stop()

        return leave

    @callback
    def async_end(self) -> None:
        """Let the cards look for the next one: this one stops."""
        for ended in list(self._ends):
            ended()

    async def _async_update_data(self) -> Floors:
        changes = self._changes
        try:
            return await self._read()
        finally:
            # The debouncer drops a call that falls due during a read.
            if changes != self._changes:
                await self.async_request_refresh()

    async def _read(self) -> Floors:
        try:
            rooms, floors = await asyncio.gather(
                self.client.rooms(), self.client.floors()
            )
            planned = [room["id"] for room in rooms if room["hasPlan"]]
            plans = await asyncio.gather(*(self.client.plan(x) for x in planned))
        except MotifOutdatedError as err:
            self.is_outdated = True
            raise UpdateFailed(str(err)) from err
        except MotifError as err:
            # A lost sign-in is told by the coordinator of the rooms.
            raise UpdateFailed(str(err)) from err
        self.is_outdated = False
        return lay_out(floors, rooms, dict(zip(planned, plans, strict=True)))


# ---- Where the rooms stand ----------------------------------------------------------


def lay_out(
    floors: list[dict[str, Any]],
    rooms: list[dict[str, Any]],
    plans: dict[str, dict[str, Any] | None],
) -> Floors:
    """Return the floors with rooms, the lowest first, in metres from their corner.

    Rooms without a floor are the lowest level, as in motif.
    """
    known = {floor["id"] for floor in floors}
    looks = _looks([room["id"] for room in rooms])
    by_floor: dict[str | None, list[dict[str, Any]]] = {}
    for room in rooms:
        floor_id = room.get("floorId")
        by_floor.setdefault(floor_id if floor_id in known else None, []).append(
            {**room, "look": looks[room["id"]]}
        )
    return [
        {
            "id": floor["id"],
            "name": floor["name"],
            **_floor(by_floor[floor["id"]], plans),
        }
        for floor in ({"id": None, "name": None}, *floors)
        if floor["id"] in by_floor
    ]


def _floor(
    rooms: list[dict[str, Any]], plans: dict[str, dict[str, Any] | None]
) -> dict[str, Any]:
    placed, loose = [], []
    for room in rooms:
        width, depth = _size(plans.get(room["id"]))
        box = {
            "id": room["id"],
            "name": room["name"],
            "width": width,
            "depth": depth,
            **room["look"],
        }
        if place := room.get("place"):
            box["x"] = place["x"] / 100 - width / 2
            box["y"] = place["z"] / 100 - depth / 2
            placed.append(box)
        else:
            loose.append(box)

    left = min((box["x"] for box in placed), default=0.0)
    right = max((box["x"] + box["width"] for box in placed), default=0.0)
    x = left
    y = max((box["y"] + box["depth"] + _GAP for box in placed), default=0.0)
    end, deepest = max(right, left + _ROW), 0.0
    for box in loose:
        if x > left and x + box["width"] > end:
            x, y, deepest = left, y + deepest + _GAP, 0.0
        box["x"], box["y"] = x, y
        x += box["width"] + _GAP
        deepest = max(deepest, box["depth"])

    # A room that has grown over its neighbour is drawn first, so both can be tapped.
    boxes = sorted(
        placed + loose, key=lambda box: box["width"] * box["depth"], reverse=True
    )
    top = min(box["y"] for box in boxes)
    for box in boxes:
        box["x"] = round(box["x"] - left, 2)
        box["y"] = round(box["y"] - top, 2)
        box["width"], box["depth"] = round(box["width"], 2), round(box["depth"], 2)
    return {
        "width": round(max(box["x"] + box["width"] for box in boxes), 2),
        "depth": round(max(box["y"] + box["depth"] for box in boxes), 2),
        "rooms": boxes,
    }


def _size(plan: dict[str, Any] | None) -> tuple[float, float]:
    if plan is None:
        return _WITHOUT_PLAN
    width, depth = plan["width"] / 100, plan["height"] / 100
    scale = min(1.0, _LONGEST / max(width, depth))
    return max(_SHORTEST, width * scale), max(_SHORTEST, depth * scale)


def _looks(ids: list[str]) -> dict[str, dict[str, Any]]:
    """Give each room the hue and the five notes of its hills, by its ID as motif does.

    motif shares them out over its speaker groups too, which a token cannot read: with
    groups, a room can look different there.
    """
    families = _share_out(ids, len(_HUES) // 2)
    figures = _share_out(ids, len(_FIGURES))
    given = [0] * (len(_HUES) // 2)
    looks = {}
    for room_id, family in families.items():
        # A hue far from the others first, then the one between them.
        hue = _HUES[family + given[family] % 2 * len(given)]
        given[family] += 1
        looks[room_id] = {"hue": hue, "figure": list(_FIGURES[figures[room_id]])}
    return looks


def _share_out(ids: list[str], size: int) -> dict[str, int]:
    """Give each ID one of `size` numbers: the least used, beginning at its hash."""
    counts = [0] * size
    shares = {}
    for one in sorted(ids):
        start = 0x811C9DC5
        for byte in one.encode():
            start = (start ^ byte) * 0x01000193 % 2**32
        order = [(start + step) % size for step in range(size)]
        pick = min(order, key=counts.__getitem__)
        counts[pick] += 1
        shares[one] = pick
    return shares


# ---- The card -------------------------------------------------------------------------


async def async_setup_card(hass: HomeAssistant) -> None:
    """Serve the card and load it with every page, so nobody has to enter it."""
    version = (await async_get_integration(hass, DOMAIN)).version
    url = f"/{DOMAIN}/{_CARD}"
    file = Path(__file__).parent / "frontend" / _CARD
    await hass.http.async_register_static_paths([StaticPathConfig(url, str(file))])
    add_extra_js_url(hass, f"{url}?v={version}")
    websocket_api.async_register_command(hass, _subscribe)


@websocket_api.websocket_command(
    {
        vol.Required("type"): f"{DOMAIN}/house",
        vol.Optional("entry_id"): str,
    }
)
@websocket_api.async_response
async def _subscribe(
    hass: HomeAssistant,
    connection: websocket_api.ActiveConnection,
    msg: dict[str, Any],
) -> None:
    """Send the floor plan of a motif server, now and after every change."""
    entry = next(
        (
            entry
            for entry in hass.config_entries.async_entries(DOMAIN)
            if entry.state is ConfigEntryState.LOADED
            and msg.get("entry_id", entry.entry_id) == entry.entry_id
        ),
        None,
    )
    if entry is None:
        connection.send_error(
            msg["id"], websocket_api.ERR_NOT_FOUND, "No motif server is connected"
        )
        return
    house: MotifHouse = entry.runtime_data.house

    @callback
    def send() -> None:
        if house.data is None and house.last_update_success:
            return  # The first read is under way.
        if house.last_update_success:
            event = {"floors": _visible(hass, connection, house.data)}
        else:
            event = {"problem": "outdated" if house.is_outdated else "unavailable"}
        connection.send_event(msg["id"], event)

    @callback
    def end() -> None:
        leave()
        connection.subscriptions.pop(msg["id"], None)
        connection.send_event(msg["id"], {"ended": True})

    @callback
    def rename(event: Event[er.EventEntityRegistryUpdatedData]) -> None:
        """Name a player that was added or got another ID meanwhile."""
        data = event.data
        if data["entity_id"].startswith("media_player.") and (
            data["action"] != "update" or "entity_id" in data["changes"]
        ):
            send()

    stop_looking = house.async_look(send, end)
    stop_renaming = hass.bus.async_listen(er.EVENT_ENTITY_REGISTRY_UPDATED, rename)

    @callback
    def leave() -> None:
        stop_looking()
        stop_renaming()

    connection.subscriptions[msg["id"]] = leave
    connection.send_result(msg["id"])
    # Reads for all cards and tells each of them, this one included.
    await house.async_refresh()
    if not house.last_update_success:
        # A failure is told to the listeners only the first time.
        send()


def _visible(
    hass: HomeAssistant, connection: websocket_api.ActiveConnection, floors: Floors
) -> Floors:
    """Name the player of each room, and leave out what this user may not see."""
    registry = er.async_get(hass)

    def player(room: dict[str, Any]) -> str | None:
        entity_id = registry.async_get_entity_id("media_player", DOMAIN, room["id"])
        may_read = connection.user.permissions.check_entity
        return entity_id if entity_id and may_read(entity_id, POLICY_READ) else None

    seen = []
    for floor in floors:
        rooms = [
            {**room, "entity_id": entity_id}
            for room in floor["rooms"]
            if (entity_id := player(room))
        ]
        if rooms:
            seen.append({**floor, "rooms": rooms})
    return seen
