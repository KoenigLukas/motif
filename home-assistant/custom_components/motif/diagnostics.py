"""The file a user can add to a bug report."""

from typing import Any

from homeassistant.components.diagnostics import async_redact_data
from homeassistant.core import HomeAssistant

from .coordinator import MotifConfigEntry

# A report is often public: no credential, no address, and nothing that tells who
# lives there or listens to what. An item ID holds the path of the file.
_PRIVATE = {
    "album",
    "artist",
    "authority",
    "comparisonCode",
    "currentArtist",
    "currentFileName",
    "currentTitle",
    "description",
    "displayName",
    "fileName",
    "fingerprint",
    "folderNames",
    "itemId",
    "libraryName",
    "name",
    "originName",
    "password",
    "title",
    "token",
    "url",
    "username",
}


async def async_get_config_entry_diagnostics(
    hass: HomeAssistant, entry: MotifConfigEntry
) -> dict[str, Any]:
    """Return the last read of the server."""
    coordinator = entry.runtime_data
    state = {
        "connection": dict(entry.data),
        "last_read_worked": coordinator.last_update_success,
        "rooms": list(coordinator.data.rooms.values()),
        "playbacks": list(coordinator.data.sessions.values()),
    }
    return async_redact_data(state, _PRIVATE)
