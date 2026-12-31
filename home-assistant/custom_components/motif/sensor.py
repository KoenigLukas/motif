"""When the music of a room ends by itself."""

from homeassistant.components.sensor import SensorDeviceClass, SensorEntity
from homeassistant.core import HomeAssistant
from homeassistant.helpers.entity_platform import AddConfigEntryEntitiesCallback
from homeassistant.util import dt as dt_util

from .coordinator import MotifConfigEntry, MotifCoordinator
from .entity import MotifRoomEntity, async_follow_rooms

PARALLEL_UPDATES = 0


async def async_setup_entry(
    hass: HomeAssistant,
    entry: MotifConfigEntry,
    async_add_entities: AddConfigEntryEntitiesCallback,
) -> None:
    """Add the sleep timer of every room."""
    async_follow_rooms(entry, async_add_entities, MotifSleepTimer)


class MotifSleepTimer(MotifRoomEntity, SensorEntity):
    """The end that the sleep timer sets, unknown without one."""

    _attr_device_class = SensorDeviceClass.TIMESTAMP
    _attr_translation_key = "sleep_timer"

    def __init__(self, coordinator: MotifCoordinator, room_id: str) -> None:
        """Belong to a room."""
        super().__init__(coordinator, room_id)
        self._attr_unique_id = f"{room_id}-sleep"
        self._update()

    def _update(self) -> None:
        ends_at = (self._session or {}).get("sleepAt")
        self._attr_native_value = dt_util.parse_datetime(ends_at) if ends_at else None
