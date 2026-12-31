"""One real Home Assistant for all tests, and a motif server for each."""

import asyncio
from collections.abc import AsyncIterator, Callable, Iterator
from contextlib import asynccontextmanager
import json
from pathlib import Path
import socket
import subprocess
import sys
import time
from typing import Any
import urllib.error
import urllib.request

import aiohttp
from fake_motif import PASSWORD, USERNAME, FakeMotif
import pytest
from zeroconf.asyncio import AsyncServiceInfo, AsyncZeroconf

_URL = "http://127.0.0.1:8123"
_FLOWS = "/api/config/config_entries/flow"
# No default_config: it asks services on the internet.
_CONFIGURATION = """
http:
  server_host: 127.0.0.1
api:
config:
diagnostics:
zeroconf:
motif_test:
onboarding:
websocket_api:
logger:
  default: warning
"""

# What no user can do: bring a set-up from before the device tokens back.
_HELPER = """
async def async_setup(hass, config):
    async def age(call):
        [entry] = hass.config_entries.async_entries("motif")
        await hass.config_entries.async_unload(entry.entry_id)
        data = {k: v for k, v in entry.data.items() if k != "token"}
        hass.config_entries.async_update_entry(entry, data={**data, **call.data})
        await hass.config_entries.async_setup(entry.entry_id)

    hass.services.async_register("motif_test", "age", age)
    return True
"""


def _post(path: str, **body: Any) -> Any:
    request = urllib.request.Request(
        _URL + path, json.dumps(body).encode(), {"Content-Type": "application/json"}
    )
    if path == "/auth/token":
        request.data = "&".join(f"{k}={v}" for k, v in body.items()).encode()
        request.add_header("Content-Type", "application/x-www-form-urlencoded")
    with urllib.request.urlopen(request, timeout=10) as response:
        return json.load(response)


@pytest.fixture(scope="session")
def ha_process(tmp_path_factory: pytest.TempPathFactory) -> Iterator[tuple[str, Path]]:
    """Start Home Assistant with the integration; yield a token and its log."""
    config = tmp_path_factory.mktemp("config")
    (config / "configuration.yaml").write_text(_CONFIGURATION)
    # Without the steps after the first user, which set up services of the internet.
    (config / ".storage").mkdir()
    (config / ".storage" / "onboarding").write_text(
        json.dumps(
            {
                "version": 4,
                "key": "onboarding",
                "data": {"done": ["core_config", "analytics", "integration"]},
            }
        )
    )
    components = config / "custom_components"
    (components / "motif_test").mkdir(parents=True)
    (components / "motif").symlink_to(
        Path(__file__).parents[1] / "custom_components" / "motif"
    )
    (components / "motif_test" / "__init__.py").write_text(_HELPER)
    (components / "motif_test" / "manifest.json").write_text(
        json.dumps({"domain": "motif_test", "name": "Test", "version": "0"})
    )
    log = config / "output.log"
    with log.open("w") as output:
        process = subprocess.Popen(
            [sys.executable, "-m", "homeassistant", "-c", str(config)],
            # Python looks here first, and would find only the folder of the checkout.
            cwd=config,
            stdout=output,
            stderr=subprocess.STDOUT,
        )
        try:
            yield _onboard(process, log), log
        finally:
            process.terminate()
            process.wait(30)


def _onboard(process: subprocess.Popen[bytes], log: Path) -> str:
    client = {"client_id": f"{_URL}/"}
    owner = {"name": "Test", "username": "test", "password": "test", "language": "en"}
    for _ in range(600):
        try:
            code = _post("/api/onboarding/users", **client, **owner)["auth_code"]
        except urllib.error.URLError, ConnectionError:
            assert process.poll() is None, log.read_text()
            time.sleep(0.1)
            continue
        grant = {"grant_type": "authorization_code", "code": code}
        return _post("/auth/token", **client, **grant)["access_token"]
    raise AssertionError(f"Home Assistant did not start:\n{log.read_text()}")


class HomeAssistant:
    """What a user does in Home Assistant, over its own API."""

    def __init__(
        self, session: aiohttp.ClientSession, connection: Any, config: Path
    ) -> None:
        """Take a signed-in session and WebSocket."""
        self._config = config
        self._session = session
        self._socket = connection
        self._id = 0
        self._events: list[Any] = []

    async def rest(self, method: str, path: str, **body: Any) -> Any:
        """Call the REST API."""
        async with self._session.request(
            method, _URL + path, json=body if method == "POST" else None
        ) as response:
            assert response.status == 200, await response.text()
            return await response.json()

    async def raw(self, path: str) -> bytes:
        """Read a picture."""
        async with self._session.get(_URL + path) as response:
            assert response.status == 200, await response.text()
            return await response.read()

    async def command(self, kind: str, **values: Any) -> Any:
        """Call the WebSocket API; an error raises with its text."""
        self._id += 1
        await self._socket.send_json({"id": self._id, "type": kind, **values})
        while (answer := await self._socket.receive_json())["type"] == "event":
            self._events.append(answer["event"])
        if not answer["success"]:
            raise RuntimeError(answer["error"]["message"])
        return answer["result"]

    async def subscribe(self, kind: str) -> int:
        """Ask for events, and return the number to end that with."""
        await self.command(kind)
        return self._id

    async def event(self) -> Any:
        """Return the next event of what was subscribed to."""
        if self._events:
            return self._events.pop(0)
        answer = await self._socket.receive_json(timeout=10)
        assert answer["type"] == "event"
        return answer["event"]

    async def call(
        self, service: str, room: str, domain: str = "media_player", **data: Any
    ) -> None:
        """Run an action on the media player of a room."""
        await self.command(
            "call_service",
            domain=domain,
            service=service,
            service_data=data,
            target={"entity_id": f"media_player.{room}"},
        )

    async def players(self) -> dict[str, dict[str, Any]]:
        """Return the state and the attributes of every player by room."""
        return {
            state["entity_id"].removeprefix("media_player."): {
                "state": state["state"],
                **state["attributes"],
            }
            for state in await self.rest("GET", "/api/states")
            if state["entity_id"].startswith("media_player.")
        }

    async def until_state(self, entity_id: str, state: str) -> dict[str, Any]:
        """Wait for a state of any entity, and return its attributes."""
        for _ in range(200):
            now = await self.rest("GET", f"/api/states/{entity_id}")
            if now["state"] == state:
                return now["attributes"]
            await asyncio.sleep(0.05)
        raise AssertionError(now)

    async def until(
        self, condition: Callable[[dict[str, dict[str, Any]]], Any], limit: float = 10
    ) -> dict[str, dict[str, Any]]:
        """Wait until the players meet a condition."""
        end = time.monotonic() + limit
        while True:
            players = await self.players()
            try:
                if condition(players):
                    return players
            except KeyError:
                pass
            assert time.monotonic() < end, players
            await asyncio.sleep(0.05)

    async def entries(self) -> list[dict[str, Any]]:
        """Return the set-up motif servers."""
        path = "/api/config/config_entries/entry?domain=motif"
        return await self.rest("GET", path)

    async def reload(self) -> None:
        """Load motif again, as a restart does."""
        entry = (await self.entries())[0]
        path = f"/api/config/config_entries/entry/{entry['entry_id']}/reload"
        await self.rest("POST", path)

    async def age_entry(self, **data: str) -> None:
        """Replace the token by what a set-up stored before there were tokens."""
        await self.command(
            "call_service", domain="motif_test", service="age", service_data=data
        )

    async def stored(self) -> str:
        """Return what Home Assistant wrote about motif once a token is in it."""
        file = self._config / ".storage" / "core.config_entries"
        for _ in range(200):
            # Written a moment after a change, for the first time as well.
            text = file.read_text() if file.exists() else ""
            if '"token"' in text:
                return text
            await asyncio.sleep(0.05)
        raise AssertionError("no token was stored")

    async def start_flow(self, **context: Any) -> dict[str, Any]:
        """Open the set-up form."""
        return await self.rest("POST", _FLOWS, handler="motif", **context)

    async def submit(self, flow: dict[str, Any], **values: Any) -> dict[str, Any]:
        """Send a form and return what comes next."""
        return await self.rest("POST", f"{_FLOWS}/{flow['flow_id']}", **values)

    async def show_again(self, flow: dict[str, Any]) -> dict[str, Any]:
        """Open a form again, as a reload of the page does."""
        return await self.rest("GET", f"{_FLOWS}/{flow['flow_id']}")

    async def flows(self, motif: FakeMotif) -> list[dict[str, Any]]:
        """Return the open forms of one server; others may announce themselves too."""
        return [
            flow
            for flow in await self.command("config_entries/flow/progress")
            if flow["context"].get("unique_id") == motif.url
        ]

    async def open_flow(self, motif: FakeMotif) -> dict[str, Any]:
        """Wait for a form that Home Assistant opens by itself."""
        for _ in range(200):
            for flow in await self.flows(motif):
                return await self.show_again(flow)
            await asyncio.sleep(0.05)
        raise AssertionError("no form was opened")

    async def set_up(self, motif: FakeMotif) -> None:
        """Set motif up and confirm its certificate."""
        flow = await self.submit(await self.start_flow(), **sign_in(motif))
        assert (await self.submit(flow))["type"] == "create_entry"

    async def clean_up(self) -> None:
        """Remove every motif server and every open form."""
        for entry in await self.entries():
            path = f"/api/config/config_entries/entry/{entry['entry_id']}"
            await self.rest("DELETE", path)
        for flow in await self.command("config_entries/flow/progress"):
            await self.rest("DELETE", f"{_FLOWS}/{flow['flow_id']}")


def sign_in(motif: FakeMotif, **values: str) -> dict[str, str]:
    """Return the input of the set-up form."""
    return {
        "url": motif.url,
        "username": USERNAME,
        "password": PASSWORD,
        **values,
    }


@asynccontextmanager
async def announced(origin: str, name: str = "motif test") -> AsyncIterator[None]:
    """Announce an App API on the network, as motif's announcer does (ADR 0161)."""
    kind = "_motif-app._tcp.local."
    service = AsyncServiceInfo(
        kind,
        f"{name}.{kind}",
        parsed_addresses=[socket.gethostbyname(socket.gethostname())],
        port=443,
        properties={"path": "/api/v1", "origin": origin},
        server="motif-test.local.",
    )
    async with AsyncZeroconf() as responder:
        await (await responder.async_register_service(service))
        yield
        await (await responder.async_unregister_service(service))


@pytest.fixture
async def motif() -> AsyncIterator[FakeMotif]:
    """Run a motif server; every message must follow the App API."""
    server = FakeMotif()
    await server.start()
    yield server
    await server.stop()
    assert not server.violations


@pytest.fixture
async def empty_ha(
    ha_process: tuple[str, Path], motif: FakeMotif
) -> AsyncIterator[HomeAssistant]:
    """Return Home Assistant without motif. No error may reach its log."""
    token, log = ha_process
    before = len(log.read_text())
    headers = {"Authorization": f"Bearer {token}"}
    async with (
        aiohttp.ClientSession(headers=headers) as session,
        session.ws_connect(f"{_URL}/api/websocket") as connection,
    ):
        await connection.receive_json()
        await connection.send_json({"type": "auth", "access_token": token})
        await connection.receive_json()
        ha = HomeAssistant(session, connection, log.parent)
        yield ha
        await ha.clean_up()
    assert "Traceback" not in log.read_text()[before:]


@pytest.fixture
async def ha(empty_ha: HomeAssistant, motif: FakeMotif) -> HomeAssistant:
    """Return Home Assistant with motif set up and its event stream open."""
    await empty_ha.set_up(motif)
    await empty_ha.until(lambda players: players["kitchen"]["state"] == "idle")
    while not motif.streams:
        await asyncio.sleep(0.01)
    return empty_ha
