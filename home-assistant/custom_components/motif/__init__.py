"""Rooms of a motif server as media players."""

import aiohttp
from homeassistant.const import (
    CONF_PASSWORD,
    CONF_URL,
    CONF_USERNAME,
    EVENT_HOMEASSISTANT_STOP,
    Platform,
)
from homeassistant.core import Event, HomeAssistant
from homeassistant.helpers.aiohttp_client import async_create_clientsession
from homeassistant.util.ssl import get_default_context

from .api import MotifClient
from .config_flow import confirmed_certificate
from .coordinator import MotifConfigEntry, MotifCoordinator

PLATFORMS = [Platform.MEDIA_PLAYER]


async def async_setup_entry(hass: HomeAssistant, entry: MotifConfigEntry) -> bool:
    """Sign in, read the rooms and follow their changes."""
    client = MotifClient(
        async_create_clientsession(hass, cookie_jar=aiohttp.DummyCookieJar()),
        entry.data[CONF_URL],
        entry.data[CONF_USERNAME],
        entry.data[CONF_PASSWORD],
        confirmed_certificate(entry.data) or get_default_context(),
    )
    coordinator = MotifCoordinator(hass, entry, client)
    try:
        await coordinator.async_config_entry_first_refresh()
        entry.runtime_data = coordinator
        await hass.config_entries.async_forward_entry_setups(entry, PLATFORMS)
    except BaseException:
        # Home Assistant tries again, and each try would leave a session.
        await client.logout()
        raise
    entry.async_create_background_task(
        hass, coordinator.async_follow_events(), "motif events"
    )

    async def sign_out(_: Event) -> None:
        await client.logout()

    # Entries are not unloaded when Home Assistant stops.
    entry.async_on_unload(hass.bus.async_listen(EVENT_HOMEASSISTANT_STOP, sign_out))
    return True


async def async_unload_entry(hass: HomeAssistant, entry: MotifConfigEntry) -> bool:
    """Remove the players and sign out; the entry then cancels the stream."""
    if not await hass.config_entries.async_unload_platforms(entry, PLATFORMS):
        return False
    # Here and not in async_on_unload, which closes the HTTP session at once.
    await entry.runtime_data.client.logout()
    return True
