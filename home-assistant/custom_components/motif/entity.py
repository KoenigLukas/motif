"""What everything that belongs to a room has in common."""

from collections.abc import Callable
from typing import Any

from homeassistant.core import callback
from homeassistant.helpers.device_registry import DeviceInfo
from homeassistant.helpers.entity import Entity
from homeassistant.helpers.entity_platform import AddConfigEntryEntitiesCallback
from homeassistant.helpers.update_coordinator import CoordinatorEntity

from .const import DOMAIN
from .coordinator import MotifConfigEntry, MotifCoordinator


@callback
def async_follow_rooms(
    entry: MotifConfigEntry,
    async_add_entities: AddConfigEntryEntitiesCallback,
    make: Callable[[MotifCoordinator, str], Entity],
) -> None:
    """Add an entity for every room, also for rooms that come later."""
    coordinator = entry.runtime_data
    known: set[str] = set()

    @callback
    def follow() -> None:
        rooms = set(coordinator.data.rooms)
        async_add_entities(make(coordinator, room) for room in rooms - known)
        known.clear()
        known.update(rooms)

    entry.async_on_unload(coordinator.async_add_listener(follow))
    follow()


class MotifRoomEntity(CoordinatorEntity[MotifCoordinator]):
    """An entity of a room's device."""

    _attr_has_entity_name = True

    def __init__(self, coordinator: MotifCoordinator, room_id: str) -> None:
        """Describe the room as a device.

        No area is suggested: with one of the same name Home Assistant builds
        entity IDs such as media_player.kitchen_kitchen.
        """
        super().__init__(coordinator)
        self._room_id = room_id
        self._attr_device_info = DeviceInfo(
            identifiers={(DOMAIN, room_id)},
            name=self._room["name"],
            manufacturer="motif",
            model="Room",
            configuration_url=coordinator.client.base_url,
        )

    @property
    def _room(self) -> dict[str, Any]:
        return self.coordinator.data.rooms[self._room_id]

    @property
    def _session(self) -> dict[str, Any] | None:
        """The playback the room is in, when the user may control it."""
        session_id = self._room["playback"].get("sessionId")
        return self.coordinator.data.sessions.get(session_id)

    @property
    def available(self) -> bool:
        """A room that was deleted meanwhile is no longer there."""
        return super().available and self._room_id in self.coordinator.data.rooms

    @callback
    def _handle_coordinator_update(self) -> None:
        if self._room_id in self.coordinator.data.rooms:
            self._update()
        super()._handle_coordinator_update()

    def _update(self) -> None:
        """Take over what the last read says."""
        raise NotImplementedError
