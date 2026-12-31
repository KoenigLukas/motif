"""Client of the motif App API (contracts/openapi/app-api.yaml).

It swaps the username and the password for a device token once (ADR 0161) and
sends that token from then on. Nothing here depends on Home Assistant.
"""

import asyncio
from collections.abc import AsyncIterator, Awaitable, Callable
from contextlib import asynccontextmanager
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
# The most entries of one list of the music, and of one answer.
_LIST_MAX, _PAGE = 2000, 500
# The server sends a comment every 15 seconds on an idle stream.
_STREAM_TIMEOUT = aiohttp.ClientTimeout(total=None, sock_connect=10, sock_read=45)


class MotifError(Exception):
    """The server could not be used."""


class MotifConnectionError(MotifError):
    """No usable answer: network, timeout, or something that is not motif."""


class MotifCertificateError(MotifConnectionError):
    """The certificate is neither trusted nor the confirmed one."""


class MotifAuthError(MotifError):
    """motif does not accept the password, or no longer accepts the token."""


class MotifOutdatedError(MotifError):
    """The server is too old: for device tokens (2.1.0), or for one read (2.9.0)."""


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


async def fetch_certificate(
    session: aiohttp.ClientSession, base_url: str
) -> Certificate:
    """Return what the server shows, without trusting it.

    That is the authority it sends along (motif's home authority, ADR 0149 and 0153), if
    this one vouches for the server under this address, or else the server's
    certificate itself.
    """
    shown = await _look(session, base_url)
    server, *others = shown.chain
    if others:
        authority = ssl.DER_cert_to_PEM_cert(others[-1])
        try:
            await _verify(base_url, shown.address, _trusting(authority))
        except MotifCertificateError:
            _LOGGER.debug("The certificate authority does not vouch for %s", base_url)
        else:
            return Certificate(hashlib.sha256(others[-1]).hexdigest(), authority)
    return Certificate(hashlib.sha256(server).hexdigest())


class _Shown(aiohttp.Fingerprint):
    """Accepts any certificate and keeps what the server showed, and where."""

    chain: list[bytes]
    address: str

    def __init__(self) -> None:
        """Expect nothing."""
        super().__init__(bytes(32))

    def check(self, transport: asyncio.Transport) -> None:
        """Take the certificates, the server's own first, instead of comparing."""
        self.chain = transport.get_extra_info("ssl_object").get_unverified_chain()
        self.address = transport.get_extra_info("peername")[0]


async def _look(session: aiohttp.ClientSession, base_url: str) -> _Shown:
    """Connect once without trust and without a credential.

    The session finds the host, because it also knows names such as motif.local
    that the system it runs on may not resolve.
    """
    shown = _Shown()
    try:
        async with session.get(
            f"{base_url}{API_PATH}/health/ready",
            headers={"Connection": "close"},
            timeout=aiohttp.ClientTimeout(total=10),
            ssl=shown,
            allow_redirects=False,
        ):
            return shown
    except (aiohttp.ClientError, TimeoutError) as err:
        raise MotifConnectionError(str(err) or type(err).__name__) from err


async def _verify(base_url: str, address: str, context: ssl.SSLContext) -> None:
    """Check the certificate at one address; raises when it is not trusted."""
    url = URL(base_url)
    try:
        async with asyncio.timeout(10):
            _, writer = await asyncio.open_connection(
                address, url.port, ssl=context, server_hostname=url.host
            )
    except ssl.SSLCertVerificationError as err:
        raise MotifCertificateError(str(err)) from err
    except (OSError, TimeoutError) as err:
        raise MotifConnectionError(str(err)) from err
    writer.close()


def _trusting(authority: str) -> ssl.SSLContext:
    """Trust one certificate authority and nothing else, host name included."""
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    try:
        context.load_verify_locations(cadata=authority)
    except ssl.SSLError as err:
        raise MotifCertificateError(str(err)) from err
    return context


class MotifClient:
    """The App API of one motif server, as the user of a device token."""

    def __init__(
        self,
        session: aiohttp.ClientSession,
        base_url: str,
        trust: ssl.SSLContext | Certificate,
        token: str | None = None,
    ) -> None:
        """Take a session; without a token only a sign-in works."""
        self.base_url = base_url
        self.token = token
        self._session = session
        self._ssl: aiohttp.Fingerprint | ssl.SSLContext
        if isinstance(trust, ssl.SSLContext):
            self._ssl = trust
        elif trust.authority:
            self._ssl = _trusting(trust.authority)
        else:
            self._ssl = aiohttp.Fingerprint(bytes.fromhex(trust.fingerprint))

    # ---- Sign-in -------------------------------------------------------------

    async def check_server(self) -> None:
        """Reach the server without sending a credential; a trust problem raises."""
        async with self._send("GET", "/health/ready") as response:
            if response.status not in (HTTPStatus.OK, HTTPStatus.SERVICE_UNAVAILABLE):
                raise MotifConnectionError(f"unexpected answer {response.status}")
            answer = await self._json(response)
            if not isinstance(answer, dict) or "ready" not in answer:
                raise MotifConnectionError("not a motif server")

    async def sign_in(self, username: str, password: str, name: str) -> str:
        """Swap the password for a token (createDeviceToken), and use it."""
        body = {"username": username, "password": password, "name": name}
        async with self._send("POST", "/auth/device-tokens", body) as response:
            try:
                await self._raise_for_error(response)
            except MotifApiError as err:
                if err.status == HTTPStatus.NOT_FOUND:
                    raise MotifOutdatedError("motif is too old") from err
                raise
            token: str = (await self._json(response))["token"]
        self.token = token
        return token

    async def sign_out(self) -> bool:
        """Give the token back (revokeCurrentDeviceToken); False: it may still work."""
        try:
            await self._request("POST", "/auth/device-tokens/revoke-current")
        except MotifAuthError:
            return True  # It had ended before.
        except MotifError as err:
            _LOGGER.debug("Sign-out failed: %s", err)
            return False
        return True

    # ---- Requests --------------------------------------------------------------

    async def _request(
        self, method: str, path: str, body: Any = None, params: Any = None
    ) -> Any:
        """Send a request and read its JSON answer."""
        async with self._authorized(method, path, body, params) as response:
            if response.status == HTTPStatus.NO_CONTENT:
                return None
            return await self._json(response)

    @asynccontextmanager
    async def _authorized(
        self, *request: Any, **values: Any
    ) -> AsyncIterator[aiohttp.ClientResponse]:
        """Send a request; an error of the catalogue raises."""
        async with self._send(*request, **values) as response:
            await self._raise_for_error(response)
            yield response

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
        if self.token:
            headers["Authorization"] = f"Bearer {self.token}"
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
            shown = await _look(self._session, self.base_url)
            if isinstance(self._ssl, ssl.SSLContext):
                await _verify(self.base_url, shown.address, self._ssl)
                return False
            return hashlib.sha256(shown.chain[0]).digest() != self._ssl.fingerprint
        except MotifCertificateError:
            return True
        except MotifConnectionError:
            return False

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
        if response.status == HTTPStatus.UNAUTHORIZED:
            raise MotifAuthError(message)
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

    # ---- Reads that a token may do since App API 2.9.0 (ADR 0194) ---------------

    async def _newer(self, path: str, params: Any = None) -> Any:
        """Read what an older server refuses to a token as if it were not valid.

        The rooms tell the two apart: every server lets a valid token read them.
        """
        try:
            return await self._request("GET", path, None, params)
        except MotifAuthError as err:
            await self.rooms()
            raise MotifOutdatedError("motif is too old") from err

    async def _newer_list(self, path: str, **params: str) -> list[dict[str, Any]]:
        """Read a long list page by page."""
        items: list[dict[str, Any]] = []
        while len(items) < _LIST_MAX:
            page = {**params, "limit": str(_PAGE), "offset": str(len(items))}
            answer = await self._newer(path, page)
            items += answer["items"]
            if not answer["items"] or len(items) >= answer["total"]:
                break
        return items

    async def floors(self) -> list[dict[str, Any]]:
        """List the floors, the lowest first (listFloors)."""
        return (await self._newer("/floors"))["items"]

    async def plan(self, room_id: str) -> dict[str, Any] | None:
        """Read the size of a room, None: it has none for this user (getRoomPlan)."""
        try:
            return await self._newer(f"/rooms/{room_id}/plan")
        except MotifApiError as err:
            if err.status not in (HTTPStatus.FORBIDDEN, HTTPStatus.NOT_FOUND):
                raise
            return None

    async def playlists(self) -> list[dict[str, Any]]:
        """List the user's playlists and the shared ones (listPlaylists)."""
        return (await self._newer("/music/playlists"))["items"]

    async def artists(self) -> list[dict[str, Any]]:
        """List the artists (listMusicArtists)."""
        return await self._newer_list("/music/artists")

    async def albums(self, **only: str) -> list[dict[str, Any]]:
        """List the albums, all or those of an artist or genre (listMusicAlbums)."""
        return await self._newer_list("/music/albums", **only)

    async def genres(self) -> list[dict[str, Any]]:
        """List the genres, the largest first (listMusicGenres)."""
        return (await self._newer("/music/genres"))["genres"]

    async def songs(self, selection: dict[str, Any]) -> list[dict[str, Any]]:
        """List the songs of a selection in the order they play (listMusicSongs)."""
        return await self._newer_list("/music/songs", **selection)

    async def search(self, words: str) -> dict[str, Any]:
        """Search songs, albums, artists and playlists (searchMusic)."""
        return await self._newer("/music/search", {"q": words[:100]})

    async def library_cover(self, library_id: str, item_id: str) -> tuple[bytes, str]:
        """Read a small cover (getLibraryCover)."""
        return await self._image(
            f"/libraries/{library_id}/covers/{item_id}", {"size": "small"}
        )

    async def session_cover(self, session_id: str, cover_id: str) -> tuple[bytes, str]:
        """Read the cover of a song from a phone or Spotify (getSessionCover)."""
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

    async def start(self, room_id: str, source: dict[str, Any]) -> dict[str, Any]:
        """Play a source of StartPlaybackRequest in a room (startPlayback)."""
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

    async def set_sleep_timer(
        self, session: dict[str, Any], minutes: int | None
    ) -> dict[str, Any]:
        """End a playback after some minutes, None: not at all (setSleepTimer)."""
        return await self._request(
            "PUT", f"/playback/sessions/{session['id']}/sleep", {"minutes": minutes}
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
