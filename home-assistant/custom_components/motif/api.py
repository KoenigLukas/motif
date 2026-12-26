"""Client of the motif App API (contracts/openapi/app-api.yaml).

It signs in like a browser: two cookies, an `Origin` header on every change and
a rotated session after `401 access_expired`. It holds the cookies in memory
only and signs in again with the password when the session is gone. Nothing here
depends on Home Assistant.
"""

import asyncio
from collections.abc import AsyncIterator, Awaitable, Callable
from dataclasses import dataclass
import hashlib
from http import HTTPStatus
import json
import logging
import ssl
from typing import Any

import aiohttp
from yarl import URL

_LOGGER = logging.getLogger(__name__)

API_PATH = "/api/v1"

# A start answers once every speaker is prepared, each within the server's node
# call limit, so it may take longer than a read.
_TIMEOUT = aiohttp.ClientTimeout(total=60, sock_connect=10)
# The server sends a comment every 15 seconds on an idle stream.
_STREAM_TIMEOUT = aiohttp.ClientTimeout(total=None, sock_connect=10, sock_read=45)


class MotifError(Exception):
    """The server could not be used."""


class MotifConnectionError(MotifError):
    """No usable answer: network, timeout, or something that is not motif."""


class MotifCertificateError(MotifConnectionError):
    """The certificate is neither trusted nor the confirmed one."""


class MotifAuthError(MotifError):
    """The username or the password is wrong."""


class MotifApiError(MotifError):
    """The server refused a request with an error of the catalogue."""

    def __init__(self, status: int, code: str, message: str) -> None:
        """Keep the machine-readable parts beside the server's English text."""
        super().__init__(message)
        self.status = status
        self.code = code


def normalize_url(value: str) -> str:
    """Return the origin (scheme, host, port) of an address the user typed.

    Raises ValueError for anything but an https address: the server speaks
    HTTPS only.
    """
    value = value.strip()
    if "://" not in value:
        value = f"https://{value}"
    url = URL(value)
    if url.scheme != "https" or not url.host:
        raise ValueError("an https address is needed")
    # Without the path and any credentials, as a browser sends it in Origin.
    return str(url.origin())


@dataclass(frozen=True)
class Certificate:
    """What a user confirms by comparing its fingerprint."""

    # The SHA-256 as hex.
    fingerprint: str
    # As PEM, when it is the server's own certificate authority. It then vouches
    # for every certificate that the server takes later.
    authority: str | None = None


async def fetch_certificate(base_url: str) -> Certificate:
    """Return what the server shows, without trusting it.

    That is the authority it sends along (motif's home authority, ADR 0149 and 0153), if
    this one vouches for the server under this address, or else the server's
    certificate itself.
    """
    server, *others = await _handshake(base_url, _unchecked())
    if others:
        authority = ssl.DER_cert_to_PEM_cert(others[-1])
        try:
            await _handshake(base_url, _trusting(authority))
        except MotifCertificateError:
            _LOGGER.debug("The certificate authority does not vouch for %s", base_url)
        else:
            return Certificate(hashlib.sha256(others[-1]).hexdigest(), authority)
    return Certificate(hashlib.sha256(server).hexdigest())


async def _handshake(base_url: str, context: ssl.SSLContext) -> list[bytes]:
    """Connect once and return the certificates the server sent, its own first."""
    url = URL(base_url)
    try:
        async with asyncio.timeout(10):
            _, writer = await asyncio.open_connection(
                url.host, url.port, ssl=context, server_hostname=url.host
            )
    except ssl.SSLCertVerificationError as err:
        raise MotifCertificateError(str(err)) from err
    except (OSError, TimeoutError) as err:
        raise MotifConnectionError(str(err)) from err
    try:
        return writer.get_extra_info("ssl_object").get_unverified_chain()
    finally:
        writer.close()


def _unchecked() -> ssl.SSLContext:
    """Accept any certificate, to look at it."""
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.check_hostname = False
    context.verify_mode = ssl.CERT_NONE
    return context


def _trusting(authority: str) -> ssl.SSLContext:
    """Trust one certificate authority and nothing else, host name included."""
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    try:
        context.load_verify_locations(cadata=authority)
    except ssl.SSLError as err:
        raise MotifCertificateError(str(err)) from err
    return context


class MotifClient:
    """One signed-in session on a motif server."""

    def __init__(
        self,
        session: aiohttp.ClientSession,
        base_url: str,
        username: str,
        password: str,
        trust: ssl.SSLContext | Certificate,
    ) -> None:
        """Take a session without a cookie jar of its own; the cookies stay here."""
        self.base_url = base_url
        self._session = session
        self._username = username
        self._password = password
        self._ssl: aiohttp.Fingerprint | ssl.SSLContext
        if isinstance(trust, ssl.SSLContext):
            self._ssl = trust
        elif trust.authority:
            self._ssl = _trusting(trust.authority)
        else:
            self._ssl = aiohttp.Fingerprint(bytes.fromhex(trust.fingerprint))
        self._cookies: dict[str, str] = {}
        self._sign_in_lock = asyncio.Lock()
        # Counts the renewals, so that requests that failed together renew once.
        self._generation = 0
        self._refused: str | None = None
        self._closed = False

    # ---- Session -------------------------------------------------------------

    async def check_server(self) -> None:
        """Reach the server without sending a credential; a trust problem raises."""
        async with self._send("GET", "/health/ready") as response:
            if response.status not in (HTTPStatus.OK, HTTPStatus.SERVICE_UNAVAILABLE):
                raise MotifConnectionError(f"unexpected answer {response.status}")
            answer = await self._json(response)
            if not isinstance(answer, dict) or "ready" not in answer:
                raise MotifConnectionError("not a motif server")

    async def login(self) -> None:
        """Start a new session with the username and the password.

        A refused sign-in is final for this client: a second try would only bring
        the account closer to the pause that motif sets after wrong passwords.
        """
        if self._refused:
            raise MotifAuthError(self._refused)
        self._cookies = {}
        async with self._send(
            "POST",
            "/auth/login",
            {"username": self._username, "password": self._password},
        ) as response:
            try:
                await self._raise_for_error(response)
            except MotifApiError as err:
                if err.code == "invalid_credentials":
                    self._refused = str(err)
                    raise MotifAuthError(str(err)) from err
                raise
            self._keep_cookies(response)
        self._generation += 1

    async def logout(self) -> None:
        """End the session, so that it takes none of the account's five places.

        It is the client's last request: one still under way must not sign in again.
        """
        self._closed = True
        # A sign-in under way ends first, so that its session is signed out too.
        async with self._sign_in_lock:
            if not self._cookies:
                return
            try:
                if not await self._sign_out() and await self._refresh():
                    await self._sign_out()
            except MotifError as err:
                _LOGGER.debug("Sign-out failed: %s", err)
            self._cookies = {}

    async def _sign_out(self) -> bool:
        """Return False when the access cookie has expired."""
        async with self._send("POST", "/auth/logout") as response:
            try:
                await self._raise_for_error(response)
            except MotifApiError as err:
                if err.code != "access_expired":
                    raise
                return False
        return True

    async def _refresh(self) -> bool:
        """Rotate the cookies; return False when the session is gone."""
        async with self._send("POST", "/auth/refresh") as response:
            if response.status == HTTPStatus.UNAUTHORIZED:
                return False
            await self._raise_for_error(response)
            self._keep_cookies(response)
        self._generation += 1
        return True

    async def _renew(self, generation: int, *, rotate: bool) -> None:
        """Renew the session once for all requests that saw the same one fail."""
        async with self._sign_in_lock:
            if self._closed:
                raise MotifConnectionError("signed out")
            if generation != self._generation or (rotate and await self._refresh()):
                return
            # Never signed in, revoked, or the answer to a rotation was lost.
            await self.login()

    # ---- Requests --------------------------------------------------------------

    async def _request(
        self, method: str, path: str, body: Any = None, params: Any = None
    ) -> Any:
        """Send a request, renewing the session once when it has ended."""
        async with self._authorized(method, path, body, params) as response:
            if response.status == HTTPStatus.NO_CONTENT:
                return None
            return await self._json(response)

    def _authorized(
        self,
        method: str,
        path: str,
        body: Any = None,
        params: Any = None,
        headers: dict[str, str] | None = None,
        timeout: aiohttp.ClientTimeout = _TIMEOUT,
    ) -> _Authorized:
        return _Authorized(self, method, path, body, params, headers, timeout)

    def _send(
        self,
        method: str,
        path: str,
        body: Any = None,
        params: Any = None,
        headers: dict[str, str] | None = None,
        timeout: aiohttp.ClientTimeout = _TIMEOUT,
    ) -> _Exchange:
        headers = dict(headers or {})
        if self._cookies:
            headers["Cookie"] = "; ".join(f"{k}={v}" for k, v in self._cookies.items())
        if method != "GET":
            headers["Origin"] = self.base_url
        return _Exchange(
            self._session.request(
                method,
                f"{self.base_url}{API_PATH}{path}",
                json=body,
                params=params,
                headers=headers,
                timeout=timeout,
                ssl=self._ssl,
                allow_redirects=False,
            ),
            self._shows_another_certificate,
        )

    async def _shows_another_certificate(self) -> bool:
        """Tell a wrong certificate from a server that is not there.

        aiohttp goes on to the host's next address after a wrong certificate and
        reports only the last failure, often an IPv6 address nobody listens on.
        """
        try:
            if isinstance(self._ssl, ssl.SSLContext):
                await _handshake(self.base_url, self._ssl)
                return False
            server, *_ = await _handshake(self.base_url, _unchecked())
            return hashlib.sha256(server).digest() != self._ssl.fingerprint
        except MotifCertificateError:
            return True
        except MotifConnectionError:
            return False

    def _keep_cookies(self, response: aiohttp.ClientResponse) -> None:
        self._cookies.update({k: v.value for k, v in response.cookies.items()})

    @staticmethod
    async def _json(response: aiohttp.ClientResponse) -> Any:
        try:
            return await response.json()
        except (aiohttp.ClientError, ValueError, TimeoutError) as err:
            raise MotifConnectionError(f"unreadable answer: {err}") from err

    @classmethod
    async def _raise_for_error(cls, response: aiohttp.ClientResponse) -> None:
        if response.status < HTTPStatus.MULTIPLE_CHOICES:
            return
        try:
            error = (await cls._json(response))["error"]
            code, message = error["code"], error["message"]
        except MotifConnectionError, KeyError, TypeError:
            raise MotifConnectionError(f"unexpected answer {response.status}") from None
        raise MotifApiError(response.status, code, message)

    # ---- Reads -----------------------------------------------------------------

    async def rooms(self) -> list[dict[str, Any]]:
        """List the rooms the user can see (listRooms)."""
        return (await self._request("GET", "/rooms"))["items"]

    async def sessions(self) -> list[dict[str, Any]]:
        """List the active playbacks the user can control (listPlaybackSessions)."""
        return (await self._request("GET", "/playback/sessions"))["items"]

    async def session(self, session_id: str) -> dict[str, Any]:
        """Read one playback (getPlaybackSession)."""
        return await self._request("GET", f"/playback/sessions/{session_id}")

    async def libraries(self) -> list[dict[str, Any]]:
        """List the libraries (listLibraries)."""
        return (await self._request("GET", "/libraries"))["items"]

    async def folder(self, library_id: str, folder_id: str | None) -> dict[str, Any]:
        """List one folder, or the root of a library (browseLibrary)."""
        params = {"folderId": folder_id} if folder_id else None
        return await self._request(
            "GET", f"/libraries/{library_id}/items", None, params
        )

    async def library_cover(self, library_id: str, item_id: str) -> tuple[bytes, str]:
        """Read a small cover (getLibraryCover)."""
        return await self._image(
            f"/libraries/{library_id}/covers/{item_id}", {"size": "small"}
        )

    async def session_cover(self, session_id: str, cover_id: str) -> tuple[bytes, str]:
        """Read the cover of a phone's song (getSessionCover)."""
        return await self._image(f"/playback/sessions/{session_id}/covers/{cover_id}")

    async def _image(self, path: str, params: Any = None) -> tuple[bytes, str]:
        async with self._authorized("GET", path, params=params) as response:
            try:
                return await response.read(), response.content_type
            except (aiohttp.ClientError, TimeoutError) as err:
                raise MotifConnectionError(str(err)) from err

    async def events(self) -> AsyncIterator[dict[str, Any]]:
        """Yield the change events of one stream until it closes (streamEvents).

        The first item is an empty event: the stream is open, and what changed
        before it is not told.
        """
        async with self._authorized(
            "GET",
            "/events",
            headers={"Accept": "text/event-stream"},
            timeout=_STREAM_TIMEOUT,
        ) as response:
            yield {}
            try:
                async for raw in response.content:
                    # Each event's data is one line (streamEvents).
                    if raw.startswith(b"data:"):
                        yield json.loads(raw[5:])
            except (aiohttp.ClientError, TimeoutError, ValueError) as err:
                raise MotifConnectionError(str(err) or type(err).__name__) from err

    # ---- Playback ----------------------------------------------------------------

    async def start(
        self, room_id: str, library_id: str, item_id: str | None
    ) -> dict[str, Any]:
        """Play a file, a folder or a whole library in a room (startPlayback)."""
        source = {"kind": "file", "libraryId": library_id}
        if item_id:
            source["itemId"] = item_id
        return await self._request(
            "POST", "/playback/sessions", {"target": _room(room_id), "source": source}
        )

    async def stop(self, session: dict[str, Any]) -> None:
        """End a playback (stopPlayback)."""
        # Unbound: a stop is meant whatever has changed since.
        await self._request("POST", f"/playback/sessions/{session['id']}/stop")

    async def control(
        self, session: dict[str, Any], control: str, **values: Any
    ) -> dict[str, Any]:
        """Pause, resume, next, previous or seek, bound to the incarnation."""
        return await self._request(
            "POST",
            f"/playback/sessions/{session['id']}/{control}",
            {"incarnation": session["incarnation"], **values},
        )

    async def set_repeat(self, session: dict[str, Any], mode: str) -> dict[str, Any]:
        """Set the repeat mode (setRepeatMode)."""
        return await self._request(
            "PUT",
            f"/playback/sessions/{session['id']}/repeat",
            {"incarnation": session["incarnation"], "mode": mode},
        )

    async def set_master_volume(
        self, session: dict[str, Any], volume: int
    ) -> dict[str, Any]:
        """Set the master volume of a playback (setMasterVolume)."""
        try:
            return await self._request(
                "PUT",
                f"/playback/sessions/{session['id']}/master-volume",
                {"incarnation": session["incarnation"], "volume": volume},
            )
        except MotifApiError as err:
            _raise_unless_stored(err)
        return await self.session(session["id"])

    async def set_speaker_volume(self, speaker_id: str, volume: int) -> None:
        """Set a speaker's level in its playback (setSpeakerSessionVolume)."""
        try:
            await self._request(
                "PUT", f"/speakers/{speaker_id}/session-volume", {"volume": volume}
            )
        except MotifApiError as err:
            _raise_unless_stored(err)

    async def edit_queue(
        self, session: dict[str, Any], edit: dict[str, Any]
    ) -> dict[str, Any]:
        """Change the queue (editQueue)."""
        return await self._request(
            "POST",
            f"/playback/sessions/{session['id']}/queue",
            {
                "incarnation": session["incarnation"],
                "queueRevision": session["file"]["queueRevision"],
                "edit": edit,
            },
        )

    async def add_room(self, session: dict[str, Any], room_id: str) -> dict[str, Any]:
        """Let a room join, taking it out of another playback (addPlaybackTarget)."""
        return await self._request(
            "POST",
            f"/playback/sessions/{session['id']}/targets",
            {"target": _room(room_id), "takeOver": True},
        )

    async def remove_room(self, session: dict[str, Any], room_id: str) -> None:
        """Take a room out of a playback that goes on (removePlaybackTarget)."""
        await self._request(
            "POST",
            f"/playback/sessions/{session['id']}/targets/remove",
            {"target": _room(room_id)},
        )


def _raise_unless_stored(err: MotifApiError) -> None:
    """Accept a volume that motif stored but a speaker did not confirm.

    That is so for every master volume while a speaker is offline. The speaker
    gets the stored volume when it is back.
    """
    if err.code not in ("node_refused", "node_timeout"):
        raise err
    _LOGGER.debug("Volume stored but not confirmed: %s", err)


def _room(room_id: str) -> dict[str, str]:
    return {"kind": "room", "id": room_id}


class _Exchange:
    """One request whose transport failures are MotifConnectionErrors."""

    def __init__(
        self, request: Any, shows_another_certificate: Callable[[], Awaitable[bool]]
    ) -> None:
        self._request = request
        self._shows_another_certificate = shows_another_certificate

    async def __aenter__(self) -> aiohttp.ClientResponse:
        try:
            return await self._request.__aenter__()
        except (
            aiohttp.ClientConnectorCertificateError,
            aiohttp.ServerFingerprintMismatch,
        ) as err:
            raise MotifCertificateError("the certificate is not trusted") from err
        except (aiohttp.ClientError, TimeoutError) as err:
            if (
                isinstance(err, aiohttp.ClientConnectorError)
                and await self._shows_another_certificate()
            ):
                raise MotifCertificateError("the certificate is not trusted") from err
            raise MotifConnectionError(str(err) or type(err).__name__) from err

    async def __aexit__(self, *exc: object) -> None:
        await self._request.__aexit__(*exc)


class _Authorized:
    """A request with the session's cookies; renews the session once on a 401."""

    def __init__(self, client: MotifClient, *request: Any) -> None:
        self._client = client
        self._request = request
        self._exchange: _Exchange | None = None

    async def __aenter__(self) -> aiohttp.ClientResponse:
        client = self._client
        for attempt in (1, 2):
            generation = client._generation
            self._exchange = client._send(*self._request)
            response = await self._exchange.__aenter__()
            try:
                await client._raise_for_error(response)
            except MotifApiError as err:
                await self._exchange.__aexit__(None, None, None)
                if err.status != HTTPStatus.UNAUTHORIZED or attempt == 2:
                    raise
                await client._renew(generation, rotate=err.code == "access_expired")
            except BaseException:
                await self._exchange.__aexit__(None, None, None)
                raise
            else:
                return response
        raise AssertionError("unreachable")

    async def __aexit__(self, *exc: object) -> None:
        if self._exchange is not None:
            await self._exchange.__aexit__(*exc)
