"""Whether the speakers of a room can be reached."""

from homeassistant.components.binary_sensor import (
    BinarySensorDeviceClass,
    BinarySensorEntity,
)
from homeassistant.const import EntityCategory
from homeassistant.core import HomeAssistant
from homeassistant.helpers.entity_platform import AddConfigEntryEntitiesCallback

from .coordinator import MotifConfigEntry, MotifCoordinator
from .entity import MotifRoomEntity, async_follow_rooms

PARALLEL_UPDATES = 0


async def async_setup_entry(
    hass: HomeAssistant,
    entry: MotifConfigEntry,
    async_add_entities: AddConfigEntryEntitiesCallback,
) -> None:
    """Add the speaker status of every room."""
    async_follow_rooms(entry, async_add_entities, MotifSpeakers)


class MotifSpeakers(MotifRoomEntity, BinarySensorEntity):
    """On when a speaker of the room is offline, unknown without speakers."""

    _attr_device_class = BinarySensorDeviceClass.PROBLEM
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_translation_key = "speakers"

    def __init__(self, coordinator: MotifCoordinator, room_id: str) -> None:
        """Belong to a room."""
        super().__init__(coordinator, room_id)
        self._attr_unique_id = f"{room_id}-speakers"
        self._update()

    def _update(self) -> None:
        speakers = self._room["members"]
        offline = [speaker["name"] for speaker in speakers if not speaker["online"]]
        self._attr_is_on = bool(offline) if speakers else None
        self._attr_extra_state_attributes = {"offline": offline}
