"""A small motif server for the tests: rooms, playbacks, one library.

It keeps state as the real server does as far as the integration can see it,
and checks every request and answer against the App API (contract.py).
"""

import asyncio
from collections.abc import Awaitable, Callable
import copy
from datetime import UTC, datetime, timedelta
import json
import random
import ssl
from tempfile import NamedTemporaryFile
from typing import Any
import uuid

from aiohttp import web
from contract import Contract
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.x509.oid import NameOID

USERNAME = "home-assistant"
PASSWORD = "correct horse"
API = "/api/v1"
COVER = b"\x89PNG a picture"

_CONTRACT = Contract()
_COOKIES = web.RequestKey("cookies", dict)


def make_id(name: str) -> str:
    """Return the same ID for the same name in every run."""
    return str(uuid.uuid5(uuid.NAMESPACE_DNS, name))


LIBRARY = make_id("library")
ALBUM = "YWxidW0"
SONGS = [
    {"itemId": f"c29uZ{i}", "name": f"0{i} Song.flac", "title": f"Song {i}"}
    for i in range(1, 5)
]


class Refusal(Exception):
    """An error answer."""

    def __init__(self, status: int, code: str) -> None:
        """Name an error of the catalogue."""
        self.status, self.code = status, code


type _Pair = tuple[x509.Certificate, ec.EllipticCurvePrivateKey]


def _certificate(
    name: str, hosts: tuple[str, ...] = (), issuer: _Pair | None = None
) -> _Pair:
    """Make a certificate for hosts, or an authority when there is none."""
    key = ec.generate_private_key(ec.SECP256R1())
    subject = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, name)])
    now = datetime.now(UTC)
    builder = (
        x509.CertificateBuilder()
        .subject_name(subject)
        .issuer_name(issuer[0].subject if issuer else subject)
        .public_key(key.public_key())
        .serial_number(x509.random_serial_number())
        .not_valid_before(now - timedelta(days=1))
        .not_valid_after(now + timedelta(days=1))
        .add_extension(x509.BasicConstraints(not hosts, None), True)
    )
    if hosts:
        names = [x509.DNSName(host) for host in hosts]
        builder = builder.add_extension(x509.SubjectAlternativeName(names), False)
    return builder.sign(issuer[1] if issuer else key, hashes.SHA256()), key


class FakeMotif:
    """One server on a port of its own, with a certificate of its own authority."""

    def __init__(self) -> None:
        """Start with four rooms and silence."""
        self.password = PASSWORD
        # The origin the server is set up for; None: the one it listens on.
        self.public_origin: str | None = None
        self.rooms: dict[str, dict[str, Any]] = {}
        self.sessions: dict[str, dict[str, Any]] = {}
        self.queues: dict[str, list[dict[str, Any]]] = {}
        # Playbacks this user may not see, by room.
        self.hidden: set[str] = set()
        # Speakers whose volume the user may not set.
        self.forbidden: set[str] = set()
        # Seconds between reading the playbacks and answering with them.
        self.slow_read = 0.0
        self.reading = 0
        # Whether the connection breaks when the rooms are read.
        self.broken = False
        # Runs once, before the queue edit with this number is looked at.
        self.before_edit: tuple[int, Callable[[], None]] | None = None
        self.edits = 0
        self.logins = 0
        self.refreshes = 0
        self.passwords_seen: list[str] = []
        self.requests: list[str] = []
        self.violations: list[str] = []
        self.port = 0
        self._access: set[str] = set()
        self._refresh: set[str] = set()
        self._expired: set[str] = set()
        self._streams: set[asyncio.Queue[Any]] = set()
        self._runner: web.AppRunner | None = None
        self.new_authority()
        self.add_room("Living room", speakers=2)
        self.add_room("Kitchen")
        self.add_room("Bedroom")

    # ---- What a test does to the server ------------------------------------------

    @property
    def url(self) -> str:
        """The address a browser uses."""
        return f"https://localhost:{self.port}"

    async def start(self) -> None:
        """Listen, on the port of before when there was one."""
        app = web.Application()
        app.router.add_route("*", "/{path:.*}", self._answer)
        self._runner = web.AppRunner(app, shutdown_timeout=0.1)
        await self._runner.setup()
        site = web.TCPSite(self._runner, "127.0.0.1", self.port, ssl_context=self._ssl)
        await site.start()
        self.port = self._runner.addresses[0][1]

    async def stop(self) -> None:
        """Go away, as in a restart; the sign-in sessions stay."""
        self.close_streams()
        if self._runner:
            await self._runner.cleanup()

    def new_authority(self, *names: str) -> None:
        """Take a new home authority, as a new installation does (ADR 0149).

        A certificate has the given names; it shows after the next start.
        """
        self._authority = _certificate("motif home 1a2b")
        self.fingerprint = self._authority[0].fingerprint(hashes.SHA256()).hex()
        self.renew_certificate(*names)

    def renew_certificate(self, *names: str) -> None:
        """Take a new certificate from the same authority, as motif does yearly."""
        self._present(
            _certificate("motif", names or ("localhost",), self._authority),
            self._authority,
        )

    def self_signed(self, *, forged: bool) -> None:
        """Take a certificate that the authority did not sign, but may be sent with."""
        own = _certificate("motif", ("localhost",))
        self._present(own, *([self._authority] if forged else []))

    def _present(self, own: _Pair, *others: _Pair) -> None:
        self.certificate = own[0].fingerprint(hashes.SHA256()).hex()
        self._ssl = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        with NamedTemporaryFile(suffix=".pem") as file:
            file.write(
                own[1].private_bytes(
                    serialization.Encoding.PEM,
                    serialization.PrivateFormat.PKCS8,
                    serialization.NoEncryption(),
                )
            )
            for certificate, _ in (own, *others):
                file.write(certificate.public_bytes(serialization.Encoding.PEM))
            file.flush()
            self._ssl.load_cert_chain(file.name)

    def add_room(self, name: str, speakers: int = 1) -> str:
        """Add a room with its speakers."""
        room_id = make_id(name)
        self.rooms[room_id] = {
            "id": room_id,
            "name": name,
            "description": None,
            "hasPlan": False,
            "rights": {"use": True, "manage": False},
            "members": [
                {"id": make_id(f"{name} {i}"), "name": f"{name} {i}", "online": True}
                for i in range(speakers)
            ],
        }
        self.publish("room", room_id)
        return room_id

    def remove_room(self, name: str) -> None:
        """Delete a room."""
        del self.rooms[make_id(name)]
        self.publish("room", make_id(name), "resource_deleted")

    def expire_access(self) -> None:
        """Let every access cookie run out; the refresh cookies still work."""
        self._expired |= self._access
        self._access.clear()

    def end_sign_ins(self) -> None:
        """End every sign-in session, as an administrator can."""
        self._access.clear()
        self._refresh.clear()
        self._expired.clear()
        self.close_streams()

    @property
    def signed_in(self) -> int:
        """The number of open sign-in sessions."""
        return len(self._refresh)

    def close_streams(self) -> None:
        """End the event streams."""
        for queue in self._streams:
            queue.put_nowait(None)

    @property
    def streams(self) -> int:
        """The number of open event streams."""
        return len(self._streams)

    def publish(
        self, resource: str, resource_id: str, kind: str = "resource_changed"
    ) -> None:
        """Send a change event."""
        event = {"type": kind, "resourceType": resource, "resourceId": resource_id}
        _CONTRACT.check_event(event)
        for queue in self._streams:
            queue.put_nowait(event)

    def session_of(self, room: str) -> dict[str, Any] | None:
        """Return the playback a room is in."""
        return self._session_in(self.rooms[make_id(room)])

    def _session_in(self, room: dict[str, Any]) -> dict[str, Any] | None:
        own = {speaker["id"] for speaker in room["members"]}
        for session in self.sessions.values():
            if own & {m["speaker"]["id"] for m in session["members"]}:
                return session
        return None

    def output_of(self, room: str) -> list[int]:
        """Return the output volumes of a room's speakers."""
        session = self.session_of(room)
        assert session
        own = {speaker["id"] for speaker in self.rooms[make_id(room)]["members"]}
        return [
            m["outputVolume"] for m in session["members"] if m["speaker"]["id"] in own
        ]

    def titles_of(self, room: str) -> list[str]:
        """Return the titles in the queue of a room's playback."""
        session = self.session_of(room)
        assert session
        return [item["title"] for item in self.queues[session["id"]]]

    def changed(self, session: dict[str, Any]) -> None:
        """Take a new incarnation, as after every change of a playback."""
        session["incarnation"] += 1
        self.publish("playbackSession", session["id"])

    def next_song(self, room: str) -> None:
        """Go on to the next song, as at the end of one."""
        session = self.session_of(room)
        assert session
        self._play_item(session, session["file"]["currentPosition"] + 1)

    def play_phone(self, room: str) -> dict[str, Any]:
        """Let a phone play over Bluetooth in a room."""
        session = self._new_session(self.rooms[make_id(room)], "bluetooth")
        session["controls"] = ["pause", "next"]
        session["bluetoothTrack"] = {
            "title": "Phone song",
            "artist": "Phone artist",
            "coverId": "Y292ZXI",
        }
        self.changed(session)
        return session

    # ---- HTTP -----------------------------------------------------------------------

    async def _answer(self, request: web.Request) -> web.StreamResponse:
        path = request.path.removeprefix(API)
        try:
            operation, template = _CONTRACT.operation(request.method, path)
            body = await request.json() if request.can_read_body else None
            _CONTRACT.check_request(request.method, template, body)
        except AssertionError as err:
            self.violations.append(str(err))
            raise web.HTTPInternalServerError from err
        self.requests.append(operation)
        handler: Callable[..., Awaitable[Any]] = getattr(self, f"_{operation}")
        status = _SUCCESS.get(operation, 200)
        try:
            self._check_access(request, operation)
            answer = await handler(request, body, *_values(template, path))
        except Refusal as err:
            status = err.status
            text = f"Refused: {err.code}."
            answer = {"error": {"code": err.code, "message": text}}
        # A picture or a stream; None is an answer without a body.
        response = answer if isinstance(answer, web.StreamResponse) else None
        if response is None and answer is None:
            response = web.Response(status=204)
        elif response is None:
            response = web.json_response(answer, status=status)
        else:
            answer = None
        for name, token in request.get(_COOKIES, {}).items():
            response.set_cookie(name, token, secure=True, httponly=True)
        try:
            _CONTRACT.check_answer(request.method, template, response.status, answer)
        except AssertionError as err:
            self.violations.append(str(err))
        return response

    def _check_access(self, request: web.Request, operation: str) -> None:
        if request.method != "GET":
            origin = self.public_origin or self.url
            if request.headers.get("Origin") != origin:
                raise Refusal(403, "origin_rejected")
        if operation in ("login", "refreshSession", "getReadiness"):
            return
        access = request.cookies.get("__Host-motif_access")
        if access in self._expired:
            raise Refusal(401, "access_expired")
        if access not in self._access:
            raise Refusal(401, "unauthenticated")

    def _sign_in(self, request: web.Request) -> None:
        request[_COOKIES] = {}
        for name, valid in (("access", self._access), ("refresh", self._refresh)):
            token = uuid.uuid4().hex
            valid.add(token)
            request[_COOKIES][f"__Host-motif_{name}"] = token

    async def _getReadiness(self, request: web.Request, body: Any) -> Any:
        return {"ready": True, "database": "reachable"}

    async def _login(self, request: web.Request, body: Any) -> Any:
        self.passwords_seen.append(body["password"])
        if (body["username"], body["password"]) != (USERNAME, self.password):
            raise Refusal(401, "invalid_credentials")
        self.logins += 1
        self._sign_in(request)
        return {
            "id": make_id(USERNAME),
            "username": USERNAME,
            "isAdmin": False,
            "avatar": None,
            "createdAt": "2026-12-25T20:00:00Z",
            "sessionCount": len(self._refresh),
        }

    async def _refreshSession(self, request: web.Request, body: Any) -> Any:
        token = request.cookies.get("__Host-motif_refresh")
        if token not in self._refresh:
            raise Refusal(401, "unauthenticated")
        self._refresh.discard(token)
        self.refreshes += 1
        self._sign_in(request)

    async def _logout(self, request: web.Request, body: Any) -> Any:
        self._access.discard(request.cookies["__Host-motif_access"])
        self._refresh.discard(request.cookies["__Host-motif_refresh"])

    async def _streamEvents(self, request: web.Request, body: Any) -> Any:
        response = web.StreamResponse(headers={"Content-Type": "text/event-stream"})
        await response.prepare(request)
        queue: asyncio.Queue[Any] = asyncio.Queue()
        self._streams.add(queue)
        try:
            await response.write(b": hello\n\n")
            while (event := await queue.get()) is not None:
                data = json.dumps(event)
                await response.write(
                    f"event: {event['type']}\ndata: {data}\n\n".encode()
                )
        finally:
            self._streams.discard(queue)
        return response

    # ---- Rooms and playbacks ----------------------------------------------------------

    async def _listRooms(self, request: web.Request, body: Any) -> Any:
        if self.broken:
            assert request.transport
            request.transport.abort()
        return {"items": [self._room(room) for room in self.rooms.values()]}

    def _room(self, room: dict[str, Any]) -> dict[str, Any]:
        playback: dict[str, Any] = {"state": "idle"}
        if room["name"] in self.hidden:
            playback = {"state": "busy"}
        elif session := self._session_in(room):
            playback = {
                "state": "playing",
                "sessionId": session["id"],
                "origin": session["origin"],
            }
        return {**room, "playback": playback}

    async def _listPlaybackSessions(self, request: web.Request, body: Any) -> Any:
        answer = {"items": copy.deepcopy(list(self.sessions.values()))}
        self.reading += 1
        await asyncio.sleep(self.slow_read)
        self.reading -= 1
        self._check_access(request, "listPlaybackSessions")
        return answer

    async def _getPlaybackSession(
        self, request: web.Request, body: Any, session_id: str
    ) -> Any:
        return self._session(session_id)

    def _session(self, session_id: str, bound: Any = None) -> dict[str, Any]:
        session = self.sessions.get(session_id)
        if session is None:
            raise Refusal(404, "not_found")
        if bound and bound["incarnation"] != session["incarnation"]:
            raise Refusal(409, "stale_incarnation")
        if bound and bound.get("queueRevision", 0) != (
            session["file"]["queueRevision"] if "queueRevision" in bound else 0
        ):
            raise Refusal(409, "stale_queue_revision")
        return session

    def _new_session(self, room: dict[str, Any], kind: str) -> dict[str, Any]:
        if room["name"] in self.hidden or self._session_in(room):
            raise Refusal(409, "speaker_busy")
        session_id = str(uuid.uuid4())
        self.sessions[session_id] = {
            "id": session_id,
            "incarnation": 0,
            "origin": {"kind": "room", "id": room["id"]},
            "originName": room["name"],
            "source": {"kind": kind, "displayName": "Album"},
            "lifecycle": "active",
            "sourceStatus": "connected",
            "controls": ["pause", "resume", "next", "previous"],
            "masterVolume": 100,
            "members": [_member(speaker) for speaker in room["members"]],
            "skippedSpeakerIds": [],
            "startedAt": "2026-12-25T20:00:00Z",
        }
        return self.sessions[session_id]

    async def _startPlayback(self, request: web.Request, body: Any) -> Any:
        items = _files(body["source"].get("itemId"))
        session = self._new_session(self.rooms[body["target"]["id"]], "file")
        self.queues[session["id"]] = [dict(item) for item in items]
        session["file"] = {"queueRevision": 0, "repeatMode": "off", "shuffle": False}
        self._play_item(session, 0)
        return session

    def _play_item(self, session: dict[str, Any], position: int) -> None:
        queue = self.queues[session["id"]]
        item = queue[position]
        session["file"].update(
            currentPosition=position,
            currentFileName=item["name"],
            currentTitle=item["title"],
            currentArtist="Artist",
            itemCount=len(queue),
            mediaPositionMs=0,
            mediaDurationMs=180_000,
            cover={"libraryId": LIBRARY, "itemId": "Y292ZXI"},
        )
        session["sourceStatus"] = "connected"
        self.changed(session)

    async def _stopPlayback(self, request: web.Request, body: Any, sid: str) -> Any:
        session = self._session(sid)
        del self.sessions[sid]
        self.publish("playbackSession", sid, "resource_deleted")
        members = [
            {"speakerId": m["speaker"]["id"], "result": "confirmed"}
            for m in session["members"]
        ]
        return {"sessionId": sid, "members": members}

    async def _pausePlayback(self, request: web.Request, body: Any, sid: str) -> Any:
        session = self._session(sid, body)
        session["sourceStatus"] = "paused"
        self.changed(session)
        return session

    async def _resumePlayback(self, request: web.Request, body: Any, sid: str) -> Any:
        session = self._session(sid, body)
        session["sourceStatus"] = "connected"
        self.changed(session)
        return session

    async def _seekPlayback(self, request: web.Request, body: Any, sid: str) -> Any:
        session = self._session(sid, body)
        session["file"]["mediaPositionMs"] = body["positionMs"]
        self.changed(session)
        return session

    async def _nextQueueItem(self, request: web.Request, body: Any, sid: str) -> Any:
        session = self._session(sid, body)
        self._play_item(session, session["file"]["currentPosition"] + 1)
        return session

    async def _previousQueueItem(
        self, request: web.Request, body: Any, sid: str
    ) -> Any:
        session = self._session(sid, body)
        self._play_item(session, session["file"]["currentPosition"] - 1)
        return session

    async def _playQueueItem(self, request: web.Request, body: Any, sid: str) -> Any:
        session = self._session(sid, body)
        self._play_item(session, body["position"])
        return session

    async def _setRepeatMode(self, request: web.Request, body: Any, sid: str) -> Any:
        session = self._session(sid, body)
        session["file"]["repeatMode"] = body["mode"]
        self.changed(session)
        return session

    async def _editQueue(self, request: web.Request, body: Any, sid: str) -> Any:
        self.edits += 1
        if self.before_edit and self.before_edit[0] == self.edits:
            self.before_edit[1]()
        session = self._session(sid, body)
        queue, edit = self.queues[sid], body["edit"]
        pending = session["file"]["currentPosition"] + 1
        added = {}
        if edit["op"] == "append":
            files = _files(edit["itemId"])
            queue += [dict(item) for item in files]
            added = {"added": len(files), "skipped": 0}
        elif edit["op"] == "move":
            assert min(edit["fromPosition"], edit["toPosition"]) >= pending
            queue.insert(edit["toPosition"], queue.pop(edit["fromPosition"]))
        elif edit["op"] == "shuffle":
            session["file"]["shuffle"] = edit["enabled"]
            rest = queue[pending:]
            random.shuffle(rest)
            queue[pending:] = rest
        session["file"]["queueRevision"] += 1
        session["file"]["itemCount"] = len(queue)
        self.changed(session)
        return {
            "sessionId": sid,
            "incarnation": session["incarnation"],
            "queueRevision": session["file"]["queueRevision"],
            "currentPosition": session["file"]["currentPosition"],
            "shuffle": session["file"]["shuffle"],
            "items": [
                {
                    "position": position,
                    "libraryId": LIBRARY,
                    "itemId": item["itemId"],
                    "fileName": item["name"],
                }
                for position, item in enumerate(queue)
            ],
            **added,
        }

    async def _setMasterVolume(self, request: web.Request, body: Any, sid: str) -> Any:
        session = self._session(sid, body)
        session["masterVolume"] = body["volume"]
        self._mix(session)
        if not all(m["speaker"]["online"] for m in session["members"]):
            # Stored all the same, as in the real server (playback_volume.go).
            raise Refusal(502, "node_refused")
        return session

    async def _setSpeakerSessionVolume(
        self, request: web.Request, body: Any, speaker_id: str
    ) -> Any:
        for session in self.sessions.values():
            for member in session["members"]:
                if member["speaker"]["id"] == speaker_id:
                    if not member["speaker"]["online"]:
                        raise Refusal(409, "speaker_offline")
                    if speaker_id in self.forbidden:
                        raise Refusal(403, "forbidden")
                    member["individualVolume"] = body["volume"]
                    self._mix(session)
                    return {
                        **member["speaker"],
                        "description": None,
                        "savedVolume": 100,
                        "outputId": "analog",
                        "lastHeartbeatAt": "2026-12-25T20:00:00Z",
                        "rights": {"use": True, "manage": False},
                        "roomAssignment": {"state": "hidden"},
                        "playback": {"state": "playing", "sessionId": session["id"]},
                    }
        raise Refusal(409, "session_not_active")

    def _mix(self, session: dict[str, Any]) -> None:
        for member in session["members"]:
            member["outputVolume"] = round(
                member["individualVolume"] * session["masterVolume"] / 100
            )
        self.changed(session)

    async def _addPlaybackTarget(
        self, request: web.Request, body: Any, sid: str
    ) -> Any:
        session = self._session(sid)
        room = self.rooms[body["target"]["id"]]
        if room["name"] in self.hidden:
            raise Refusal(409, "speaker_busy")
        if (other := self._session_in(room)) and other is not session:
            if not body.get("takeOver"):
                raise Refusal(409, "speaker_busy")
            self._take_out(other, room)
        if other is not session:
            session["members"] += [_member(speaker) for speaker in room["members"]]
        self._mix(session)
        return session

    async def _removePlaybackTarget(
        self, request: web.Request, body: Any, sid: str
    ) -> Any:
        session = self._session(sid)
        room = self.rooms[body["target"]["id"]]
        others = [m["speaker"] for m in session["members"]]
        if not any(s["online"] for s in others if s not in room["members"]):
            raise Refusal(409, "member_required")
        removed = self._take_out(session, room)
        return {
            "session": session,
            "members": [{"speakerId": s, "result": "confirmed"} for s in removed],
        }

    def _take_out(self, session: dict[str, Any], room: dict[str, Any]) -> list[str]:
        own = [speaker["id"] for speaker in room["members"]]
        session["members"] = [
            m for m in session["members"] if m["speaker"]["id"] not in own
        ]
        if not session["members"]:
            del self.sessions[session["id"]]
        self.changed(session)
        return own

    # ---- Library ------------------------------------------------------------------------

    async def _listLibraries(self, request: web.Request, body: Any) -> Any:
        def library(name: str, **values: Any) -> dict[str, Any]:
            return {
                "id": make_id(name),
                "name": name.capitalize(),
                "published": True,
                "availability": "available",
                "rights": {"use": True, "manage": False},
                "canUpload": False,
                **values,
            }

        return {
            "items": [
                library("library", newestCovers=["Y292ZXI"]),
                library("gone", availability="unavailable"),
                library("private", rights={"use": False, "manage": True}),
            ]
        }

    async def _browseLibrary(self, request: web.Request, body: Any, lid: str) -> Any:
        folder = request.query.get("folderId")
        entries: list[dict[str, Any]] = [
            {
                "itemId": ALBUM,
                "name": "Album",
                "type": "folder",
                "coverItemId": "Y292ZXI",
            }
        ]
        if folder:
            entries = [
                {**song, "type": "file", "artist": "Artist", "supported": True}
                for song in SONGS
            ]
            entries.append(
                {"itemId": "eA", "name": "x.wma", "type": "file", "supported": False}
            )
        return {
            "libraryId": lid,
            "folderId": folder,
            "parentFolderId": None,
            "order": "name",
            "sort": "default",
            "entries": entries,
        }

    async def _getLibraryCover(
        self, request: web.Request, body: Any, lid: str, item: str
    ) -> Any:
        return web.Response(body=COVER, content_type="image/png")

    async def _getSessionCover(
        self, request: web.Request, body: Any, sid: str, cover: str
    ) -> Any:
        return web.Response(body=COVER + b" of the phone", content_type="image/png")


_SUCCESS = {"startPlayback": 201}


def _member(speaker: dict[str, Any]) -> dict[str, Any]:
    return {
        "speaker": speaker,
        "status": "playing",
        "individualVolume": 100,
        "outputVolume": 100,
    }


def _files(item_id: str | None) -> list[dict[str, Any]]:
    if item_id in (None, ALBUM):
        return SONGS
    return [song for song in SONGS if song["itemId"] == item_id]


def _values(template: str, path: str) -> list[str]:
    """Return the values of a path's parameters."""
    pairs = zip(template.split("/"), path.split("/"), strict=True)
    return [value for name, value in pairs if name.startswith("{")]
