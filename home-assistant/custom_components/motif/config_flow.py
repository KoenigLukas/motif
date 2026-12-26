"""Set-up of a motif server: address, sign-in and, if needed, its certificate."""

from collections.abc import Mapping
import logging
from typing import Any

import aiohttp
from homeassistant.config_entries import (
    SOURCE_REAUTH,
    SOURCE_RECONFIGURE,
    ConfigFlow,
    ConfigFlowResult,
)
from homeassistant.const import CONF_PASSWORD, CONF_URL, CONF_USERNAME
from homeassistant.helpers.aiohttp_client import async_create_clientsession
from homeassistant.helpers.selector import (
    TextSelector,
    TextSelectorConfig,
    TextSelectorType,
)
from homeassistant.util.ssl import get_default_context
import voluptuous as vol

from .api import (
    Certificate,
    MotifApiError,
    MotifAuthError,
    MotifCertificateError,
    MotifClient,
    MotifError,
    fetch_certificate,
    normalize_url,
)
from .const import CONF_AUTHORITY, CONF_FINGERPRINT, DOMAIN

_LOGGER = logging.getLogger(__name__)

_SCHEMA = vol.Schema(
    {
        vol.Required(CONF_URL): TextSelector(
            TextSelectorConfig(type=TextSelectorType.URL)
        ),
        vol.Required(CONF_USERNAME): TextSelector(
            TextSelectorConfig(autocomplete="username")
        ),
        vol.Required(CONF_PASSWORD): TextSelector(
            TextSelectorConfig(
                type=TextSelectorType.PASSWORD, autocomplete="current-password"
            )
        ),
    }
)


def confirmed_certificate(data: Mapping[str, Any]) -> Certificate | None:
    """Return the certificate that the user confirmed for a server."""
    if CONF_FINGERPRINT not in data:
        return None
    return Certificate(data[CONF_FINGERPRINT], data.get(CONF_AUTHORITY))


class MotifConfigFlow(ConfigFlow, domain=DOMAIN):
    """One form for set-up, change and renewed sign-in."""

    VERSION = 1

    def __init__(self) -> None:
        """Start without any input."""
        self._data: dict[str, Any] = {}
        # The form that asked for the sign-in; the certificate step returns to it.
        self._form_step = "user"
        self._certificate_errors: dict[str, str] = {}
        # On screen, but not confirmed: only a submitted form puts it into the data.
        self._shown: Certificate | None = None

    async def async_step_user(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """Ask for the address and the sign-in."""
        return await self._form("user", user_input)

    async def async_step_reconfigure(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """Change the address or the user."""
        return await self._form(
            "reconfigure", user_input, self._get_reconfigure_entry().data
        )

    async def async_step_reauth(
        self, entry_data: Mapping[str, Any]
    ) -> ConfigFlowResult:
        """Start over when the password or the certificate changed."""
        return await self.async_step_reauth_confirm()

    async def async_step_reauth_confirm(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """Ask for the sign-in again."""
        return await self._form(
            "reauth_confirm", user_input, self._get_reauth_entry().data
        )

    async def _form(
        self,
        step_id: str,
        user_input: dict[str, Any] | None,
        current: Mapping[str, Any] | None = None,
    ) -> ConfigFlowResult:
        self._form_step = step_id
        self._shown = None
        if user_input is None:
            return self._show_form(current or {})
        # A certificate confirmed before stays confirmed, for its address only.
        confirmed = self._data or current or {}
        try:
            url = normalize_url(user_input[CONF_URL])
        except ValueError:
            return self._show_form(user_input, {CONF_URL: "invalid_url"})
        self._data = {**user_input, CONF_URL: url}
        if confirmed.get(CONF_URL) == url:
            self._confirm(confirmed_certificate(confirmed))
        try:
            return await self._finish()
        except MotifCertificateError:
            if CONF_FINGERPRINT in self._data:
                self._certificate_errors = {"base": "certificate_changed"}
            return await self.async_step_certificate()
        except MotifError as err:
            return self._show_form(user_input, {"base": _error_key(err)})

    def _show_form(
        self, values: Mapping[str, Any], errors: dict[str, str] | None = None
    ) -> ConfigFlowResult:
        shown = {key: value for key, value in values.items() if key != CONF_PASSWORD}
        return self.async_show_form(
            step_id=self._form_step,
            data_schema=self.add_suggested_values_to_schema(_SCHEMA, shown),
            errors=errors or {},
        )

    async def async_step_certificate(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """Show the certificate nobody vouches for; it has got no password so far.

        Only a submitted form confirms it: Home Assistant also calls this step
        to show it again, for example after a reload of the page.
        """
        if user_input is not None:
            self._confirm(self._shown)
            try:
                return await self._finish()
            except MotifCertificateError:
                self._confirm(None)
                self._shown = None
                self._certificate_errors = {"base": "certificate_changed"}
            except MotifError as err:
                return self._show_form(self._data, {"base": _error_key(err)})
        try:
            certificate = await fetch_certificate(self._data[CONF_URL])
        except MotifError as err:
            return self._show_form(self._data, {"base": _error_key(err)})
        if self._shown not in (None, certificate):
            # Another window may still show the first one and would confirm this one.
            return self._show_form(self._data, {"base": "certificate_changed"})
        self._shown = certificate
        shown = certificate.fingerprint.upper()
        return self.async_show_form(
            step_id="certificate",
            data_schema=vol.Schema({}),
            errors=self._certificate_errors,
            description_placeholders={
                "url": self._data[CONF_URL],
                # As `motif-server fingerprint` names it.
                "line": "home certificate authority"
                if certificate.authority
                else "browser certificate",
                "fingerprint": ":".join(
                    shown[i : i + 2] for i in range(0, len(shown), 2)
                ),
            },
        )

    def _confirm(self, certificate: Certificate | None) -> None:
        for key in (CONF_FINGERPRINT, CONF_AUTHORITY):
            self._data.pop(key, None)
        if certificate:
            self._data[CONF_FINGERPRINT] = certificate.fingerprint
            if certificate.authority:
                self._data[CONF_AUTHORITY] = certificate.authority

    async def _finish(self) -> ConfigFlowResult:
        """Try the sign-in and store it. The password goes only to a trusted server."""
        client = MotifClient(
            async_create_clientsession(self.hass, cookie_jar=aiohttp.DummyCookieJar()),
            self._data[CONF_URL],
            self._data[CONF_USERNAME],
            self._data[CONF_PASSWORD],
            confirmed_certificate(self._data) or get_default_context(),
        )
        await client.check_server()
        await client.login()
        await client.logout()

        await self.async_set_unique_id(self._data[CONF_URL])
        if self.source == SOURCE_REAUTH:
            return self._update(self._get_reauth_entry())
        if self.source == SOURCE_RECONFIGURE:
            return self._update(self._get_reconfigure_entry())
        self._abort_if_unique_id_configured()
        return self.async_create_entry(title="motif", data=self._data)

    def _update(self, entry: Any) -> ConfigFlowResult:
        if entry.unique_id != self.unique_id:
            self._abort_if_unique_id_configured()
        return self.async_update_reload_and_abort(
            entry, unique_id=self.unique_id, data=self._data
        )


def _error_key(err: MotifError) -> str:
    """Name the text of an error that the user can do something about."""
    if isinstance(err, MotifAuthError):
        return "invalid_auth"
    if isinstance(err, MotifApiError):
        if err.code == "origin_rejected":
            return "wrong_address"
        if err.code in ("throttled", "rate_limited"):
            return "throttled"
    _LOGGER.debug("Set-up failed: %s", err)
    return "cannot_connect"
