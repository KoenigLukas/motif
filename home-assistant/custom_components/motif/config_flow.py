"""Set-up of a motif server: address, sign-in and, if needed, its certificate."""

from collections.abc import Mapping
import logging
from typing import Any

from homeassistant.config_entries import (
    SOURCE_REAUTH,
    SOURCE_RECONFIGURE,
    ConfigEntryState,
    ConfigFlow,
    ConfigFlowResult,
)
from homeassistant.const import CONF_PASSWORD, CONF_TOKEN, CONF_URL, CONF_USERNAME
from homeassistant.core import HomeAssistant
from homeassistant.helpers.aiohttp_client import async_get_clientsession
from homeassistant.helpers.selector import (
    TextSelector,
    TextSelectorConfig,
    TextSelectorType,
)
from homeassistant.helpers.service_info.zeroconf import ZeroconfServiceInfo
from homeassistant.util.ssl import get_default_context
import voluptuous as vol

from .api import (
    Certificate,
    MotifApiError,
    MotifAuthError,
    MotifCertificateError,
    MotifClient,
    MotifError,
    MotifOutdatedError,
    fetch_certificate,
    normalize_url,
)
from .const import CONF_AUTHORITY, CONF_FINGERPRINT, DOMAIN, PROGRAM_NAME

_LOGGER = logging.getLogger(__name__)

_SIGN_IN = vol.Schema(
    {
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
_SCHEMA = vol.Schema(
    {
        vol.Required(CONF_URL): TextSelector(
            TextSelectorConfig(type=TextSelectorType.URL)
        ),
        **_SIGN_IN.schema,
    }
)


def confirmed_certificate(data: Mapping[str, Any]) -> Certificate | None:
    """Return the certificate that the user confirmed for a server."""
    if CONF_FINGERPRINT not in data:
        return None
    return Certificate(data[CONF_FINGERPRINT], data.get(CONF_AUTHORITY))


def create_client(hass: HomeAssistant, data: Mapping[str, Any]) -> MotifClient:
    """Return the client of a server, with its token when there is one."""
    return MotifClient(
        async_get_clientsession(hass),
        data[CONF_URL],
        confirmed_certificate(data) or get_default_context(),
        data.get(CONF_TOKEN),
    )


async def async_sign_in(client: MotifClient, data: Mapping[str, Any]) -> dict[str, Any]:
    """Return the data to store: with a token in place of the password."""
    token = await client.sign_in(data[CONF_USERNAME], data[CONF_PASSWORD], PROGRAM_NAME)
    kept = {key: value for key, value in data.items() if key != CONF_PASSWORD}
    return {**kept, CONF_TOKEN: token}


async def async_give_back(
    hass: HomeAssistant, old: Mapping[str, Any], new: Mapping[str, Any]
) -> None:
    """End the token that a new sign-in replaced.

    Only the server that issued it may see it. That is the one at the same
    address, or one that moved and still has the authority the user confirmed.
    Otherwise the token goes to the old address, under the old trust.
    """
    if CONF_TOKEN not in old:
        return
    authority = old.get(CONF_AUTHORITY)
    same = old[CONF_URL] == new[CONF_URL] or (
        authority is not None and authority == new.get(CONF_AUTHORITY)
    )
    server = {**new, CONF_TOKEN: old[CONF_TOKEN]} if same else old
    if not await create_client(hass, server).sign_out():
        _LOGGER.warning(
            "The former access of Home Assistant to %s could not be ended. Remove it "
            "under Connected programs in the motif profile",
            old[CONF_URL],
        )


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
        # The address of a server that announced itself; its form does not ask for it.
        self._announced: str | None = None

    async def async_step_user(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """Ask for the address and the sign-in."""
        return await self._form("user", user_input)

    async def async_step_zeroconf(
        self, discovery_info: ZeroconfServiceInfo
    ) -> ConfigFlowResult:
        """Offer a server that announces its App API (ADR 0161).

        The address it names counts, not the one it was heard from: the
        certificate and motif's check of the origin belong to that one.
        """
        try:
            url = normalize_url(discovery_info.properties.get("origin") or "")
        except ValueError:
            return self.async_abort(reason="invalid_discovery")
        await self.async_set_unique_id(url)
        self._abort_if_unique_id_configured()
        self._announced = url
        self.context["title_placeholders"] = {"url": url}
        return await self.async_step_discovery()

    async def async_step_discovery(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """Ask for the sign-in at the announced address."""
        return await self._form("discovery", user_input)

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
        """Start over when the token was removed or the certificate changed."""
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
            url = self._announced or normalize_url(user_input[CONF_URL])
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
            data_schema=self.add_suggested_values_to_schema(
                _SIGN_IN if self._announced else _SCHEMA, shown
            ),
            errors=errors or {},
            description_placeholders={"url": self._announced or ""},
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
            certificate = await fetch_certificate(
                async_get_clientsession(self.hass), self._data[CONF_URL]
            )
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
        """Swap the password for a token and store that.

        The password goes only to a trusted server, and stays nowhere.
        """
        entry = None
        if self.source == SOURCE_REAUTH:
            entry = self._get_reauth_entry()
        elif self.source == SOURCE_RECONFIGURE:
            entry = self._get_reconfigure_entry()
        # The offer of an announced server may be open beside this form.
        await self.async_set_unique_id(self._data[CONF_URL], raise_on_progress=False)
        if entry is None or entry.unique_id != self.unique_id:
            self._abort_if_unique_id_configured()

        client = create_client(self.hass, self._data)
        await client.check_server()
        data = await async_sign_in(client, self._data)
        if entry is None:
            return self.async_create_entry(title="motif", data=data)
        if entry.state is not ConfigEntryState.LOADED:
            # Home Assistant unloads only an entry that is loaded; there the old
            # token is in use until then and goes back afterwards.
            await async_give_back(self.hass, entry.data, data)
        return self.async_update_reload_and_abort(
            entry, unique_id=self.unique_id, data=data
        )


def _error_key(err: MotifError) -> str:
    """Name the text of an error that the user can do something about."""
    if isinstance(err, MotifAuthError):
        return "invalid_auth"
    if isinstance(err, MotifOutdatedError):
        return "outdated"
    if isinstance(err, MotifApiError):
        if err.code == "origin_rejected":
            return "wrong_address"
        if err.code in ("throttled", "rate_limited"):
            return "throttled"
    _LOGGER.debug("Set-up failed: %s", err)
    return "cannot_connect"
