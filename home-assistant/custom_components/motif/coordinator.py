"""The state of a motif server: its rooms and what plays in them."""

import asyncio
from collections.abc import Mapping
from dataclasses import dataclass
from datetime import datetime, timedelta
import logging
from typing import Any

from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant
from homeassistant.exceptions import ConfigEntryAuthFailed
from homeassistant.helpers import device_registry as dr
from homeassistant.helpers.debounce import Debouncer
from homeassistant.helpers.update_coordinator import DataUpdateCoordinator, UpdateFailed
from homeassistant.util import dt as dt_util

from .api import MotifAuthError, MotifCertificateError, MotifClient, MotifError
from .const import DOMAIN
from .house import MotifHouse

_LOGGER = logging.getLogger(__name__)

# Changes arrive over the event stream; the poll only covers a stream that is down.
_POLL_INTERVAL = timedelta(minutes=1)
# One change in motif causes several events; one read answers them all.
_EVENT_COOLDOWN = 0.3
_RECONNECT_FIRST, _RECONNECT_MAX = 2, 60
_RELEVANT = {"speaker", "room", "playbackSession", "queue", "library", "rights"}

type MotifConfigEntry = ConfigEntry[MotifCoordinator]


@dataclass(frozen=True)
class MotifState:
    """One read of the server."""

    rooms: dict[str, dict[str, Any]]
    sessions: dict[str, dict[str, Any]]
    # When each playback was read: its position is from then.
    read_at: dict[str, datetime]


class MotifCoordinator(DataUpdateCoordinator[MotifState]):
    """Reads the rooms and playbacks, on every event and once a minute."""

    config_entry: MotifConfigEntry

    def __init__(
        self, hass: HomeAssistant, entry: MotifConfigEntry, client: MotifClient
    ) -> None:
        """Set up the coordinator; the caller does the first refresh."""
        super().__init__(
            hass,
            _LOGGER,
            config_entry=entry,
            name=DOMAIN,
            update_interval=_POLL_INTERVAL,
            request_refresh_debouncer=Debouncer(
                hass, _LOGGER, cooldown=_EVENT_COOLDOWN, immediate=False
            ),
        )
        self.client = client
        self.house = MotifHouse(hass, entry, client)
        # What the entry held when this sign-in began to be used.
        self.signed_in: Mapping[str, Any] = {}
        self._changes = 0

    async def async_note_change(self) -> None:
        """Read soon, and once more when a read that is under way may miss it."""
        self._changes += 1
        await self.async_request_refresh()

    async def _async_update_data(self) -> MotifState:
        changes = self._changes
        try:
            return await self._read()
        finally:
            # The debouncer drops a call that falls due during a read.
            if changes != self._changes:
                await self.async_request_refresh()

    async def _read(self) -> MotifState:
        try:
            rooms, sessions = await asyncio.gather(
                self.client.rooms(), self.client.sessions()
            )
        except (MotifAuthError, MotifCertificateError) as err:
            # Both need the user: a new sign-in, or a look at the certificate.
            raise ConfigEntryAuthFailed(str(err)) from err
        except MotifError as err:
            raise UpdateFailed(str(err)) from err
        state = MotifState(
            {room["id"]: room for room in rooms},
            {session["id"]: session for session in sessions},
            dict.fromkeys((session["id"] for session in sessions), dt_util.utcnow()),
        )
        self._remove_missing_rooms(state)
        return state

    def _remove_missing_rooms(self, state: MotifState) -> None:
        """Drop the devices of rooms that are gone or no longer shared."""
        registry = dr.async_get(self.hass)
        for device in dr.async_entries_for_config_entry(
            registry, self.config_entry.entry_id
        ):
            if not any((DOMAIN, room) in device.identifiers for room in state.rooms):
                registry.async_update_device(
                    device.id, remove_config_entry_id=self.config_entry.entry_id
                )

    async def async_follow_events(self) -> None:
        """Ask for a refresh on every change, for as long as the entry is loaded."""
        delay = _RECONNECT_FIRST
        while True:
            try:
                async for event in self.client.events():
                    delay = _RECONNECT_FIRST
                    await self.house.async_note_event(event)
                    if (
                        event.get("resourceType") in _RELEVANT
                        or event.get("type", "resync") == "resync"
                    ):
                        await self.async_note_change()
            except MotifAuthError, MotifCertificateError:
                # The refresh reports it to the user, whose answer reloads the entry.
                await self.async_note_change()
                return
            except MotifError as err:
                _LOGGER.debug("The event stream broke off: %s", err)
            # Closed by the server too: a restart, or the token was removed.
            await asyncio.sleep(delay)
            delay = min(delay * 2, _RECONNECT_MAX)
