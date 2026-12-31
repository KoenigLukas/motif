"""The actions that Home Assistant's media player does not have."""

from homeassistant.components.media_player import DOMAIN as MEDIA_PLAYER_DOMAIN
from homeassistant.core import HomeAssistant, callback
from homeassistant.helpers import service
import voluptuous as vol

from .const import DOMAIN

# The longest sleep timer of the App API (SleepTimer).
_MAX_MINUTES = 720


@callback
def async_setup_services(hass: HomeAssistant) -> None:
    """Register them once, also while no server is set up."""
    minutes = vol.All(vol.Coerce(int), vol.Range(min=1, max=_MAX_MINUTES))
    service.async_register_platform_entity_service(
        hass,
        DOMAIN,
        "set_sleep_timer",
        entity_domain=MEDIA_PLAYER_DOMAIN,
        schema={vol.Required("minutes"): minutes},
        func="async_set_sleep_timer",
    )
    service.async_register_platform_entity_service(
        hass,
        DOMAIN,
        "clear_sleep_timer",
        entity_domain=MEDIA_PLAYER_DOMAIN,
        schema=None,
        func="async_clear_sleep_timer",
    )
