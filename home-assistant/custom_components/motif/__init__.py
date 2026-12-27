"""Rooms of a motif server as media players."""

from homeassistant.const import CONF_PASSWORD, CONF_TOKEN, Platform
from homeassistant.core import HomeAssistant
from homeassistant.exceptions import ConfigEntryAuthFailed, ConfigEntryNotReady

from .api import MotifAuthError, MotifCertificateError, MotifError
from .config_flow import async_give_back, async_sign_in, create_client
from .coordinator import MotifConfigEntry, MotifCoordinator

PLATFORMS = [Platform.MEDIA_PLAYER]


async def async_setup_entry(hass: HomeAssistant, entry: MotifConfigEntry) -> bool:
    """Read the rooms and follow their changes."""
    client = create_client(hass, entry.data)
    if CONF_PASSWORD in entry.data:
        # Set up before motif had tokens (ADR 0161): swap the stored password once.
        try:
            data = await async_sign_in(client, entry.data)
        except (MotifAuthError, MotifCertificateError) as err:
            raise ConfigEntryAuthFailed(str(err)) from err
        except MotifError as err:
            raise ConfigEntryNotReady(str(err)) from err
        hass.config_entries.async_update_entry(entry, data=data)
    coordinator = MotifCoordinator(hass, entry, client)
    coordinator.signed_in = entry.data
    await coordinator.async_config_entry_first_refresh()
    entry.runtime_data = coordinator
    await hass.config_entries.async_forward_entry_setups(entry, PLATFORMS)
    entry.async_create_background_task(
        hass, coordinator.async_follow_events(), "motif events"
    )
    return True


async def async_unload_entry(hass: HomeAssistant, entry: MotifConfigEntry) -> bool:
    """Remove the players; the entry then cancels the stream."""
    if not await hass.config_entries.async_unload_platforms(entry, PLATFORMS):
        return False
    signed_in = entry.runtime_data.signed_in
    if signed_in[CONF_TOKEN] != entry.data[CONF_TOKEN]:
        # A new sign-in took its place while the old one was in use.
        await async_give_back(hass, signed_in, entry.data)
    return True


async def async_remove_entry(hass: HomeAssistant, entry: MotifConfigEntry) -> None:
    """Give the token back, so that motif no longer lists Home Assistant."""
    client = create_client(hass, entry.data)
    if client.token:
        await client.sign_out()
