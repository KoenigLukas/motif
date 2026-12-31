"""Each room of motif as a media player."""

from collections.abc import Awaitable, Callable, Coroutine
from contextlib import suppress
from dataclasses import replace
from datetime import datetime
from functools import wraps
from typing import Any

from homeassistant.components.media_player import (
    BrowseMedia,
    MediaPlayerDeviceClass,
    MediaPlayerEnqueue,
    MediaPlayerEntity,
    MediaPlayerEntityFeature,
    MediaPlayerState,
    MediaType,
    RepeatMode,
    SearchMedia,
    SearchMediaQuery,
)
from homeassistant.core import HomeAssistant, callback
from homeassistant.exceptions import HomeAssistantError, ServiceValidationError
from homeassistant.helpers import device_registry as dr, entity_registry as er
from homeassistant.helpers.entity_platform import AddConfigEntryEntitiesCallback
from homeassistant.util import dt as dt_util

from .api import MotifApiError, MotifAuthError, MotifCertificateError, MotifError
from .const import DOMAIN
from .coordinator import MotifConfigEntry, MotifCoordinator
from .entity import MotifRoomEntity, async_follow_rooms
from .media_browser import async_browse, async_search
from .media_ids import MediaId, MusicId, parse_media

# The server orders the changes of one playback itself (its incarnation).
PARALLEL_UPDATES = 0

_ALWAYS = (
    MediaPlayerEntityFeature.PLAY_MEDIA
    | MediaPlayerEntityFeature.BROWSE_MEDIA
    | MediaPlayerEntityFeature.MEDIA_ENQUEUE
    | MediaPlayerEntityFeature.GROUPING
    | MediaPlayerEntityFeature.SEARCH_MEDIA
)
_CONTROLS = {
    "pause": MediaPlayerEntityFeature.PAUSE,
    "resume": MediaPlayerEntityFeature.PLAY,
    "next": MediaPlayerEntityFeature.NEXT_TRACK,
    "previous": MediaPlayerEntityFeature.PREVIOUS_TRACK,
}
_SOURCE_STATES = {
    "connected": MediaPlayerState.PLAYING,
    "paused": MediaPlayerState.PAUSED,
    "waiting": MediaPlayerState.BUFFERING,
    "reconnect_wait": MediaPlayerState.BUFFERING,
}
# A position this close to the expected one is the same playing on; writing it
# would only add a row to the history every minute.
_POSITION_TOLERANCE_S = 2
# "Play next" costs one request per song; an album fits, a library does not.
_MAX_MOVES = 50
# What an edit is refused with when the song or the queue changed meanwhile.
_MOVED_ON = ("stale_incarnation", "stale_queue_revision")
_EDIT_TRIES = 3


async def async_setup_entry(
    hass: HomeAssistant,
    entry: MotifConfigEntry,
    async_add_entities: AddConfigEntryEntitiesCallback,
) -> None:
    """Add a player for every room."""
    async_follow_rooms(entry, async_add_entities, MotifRoom)


def _action[**P, R](
    func: Callable[P, Awaitable[R]],
) -> Callable[P, Coroutine[Any, Any, R]]:
    """Show the user why motif refused an action, and what is true now."""

    @wraps(func)
    async def wrapper(*args: P.args, **kwargs: P.kwargs) -> R:
        coordinator: MotifCoordinator = args[0].coordinator  # type: ignore[attr-defined]
        try:
            return await func(*args, **kwargs)
        except MotifError as err:
            if isinstance(err, (MotifAuthError, MotifCertificateError)):
                coordinator.config_entry.async_start_reauth(coordinator.hass)
            raise HomeAssistantError(
                translation_domain=DOMAIN,
                translation_key="request_failed",
                translation_placeholders={"error": str(err)},
            ) from err
        finally:
            await coordinator.async_note_change()

    return wrapper


def _refused(key: str) -> ServiceValidationError:
    return ServiceValidationError(translation_domain=DOMAIN, translation_key=key)


class MotifRoom(MotifRoomEntity, MediaPlayerEntity):
    """A room, and the playback it takes part in."""

    _attr_name = None
    _attr_device_class = MediaPlayerDeviceClass.SPEAKER
    _attr_media_content_type = MediaType.MUSIC

    def __init__(self, coordinator: MotifCoordinator, room_id: str) -> None:
        """Belong to a room, whose name is the player's."""
        super().__init__(coordinator, room_id)
        self._cover: tuple[str, str] | None = None
        self._attr_unique_id = room_id
        self._update()

    # ---- State ---------------------------------------------------------------

    @callback
    def _handle_coordinator_update(self) -> None:
        if self._room_id in self.coordinator.data.rooms:
            device = self.device_entry
            if device and device.name != self._room["name"]:
                dr.async_get(self.hass).async_update_device(
                    device.id, name=self._room["name"]
                )
        super()._handle_coordinator_update()

    def _update(self) -> None:
        """Take over what the last read says."""
        session = self._session
        file = (session or {}).get("file") or {}
        spotify = (session or {}).get("spotifyTrack") or {}
        track = (session or {}).get("bluetoothTrack") or spotify

        self._attr_state = self._state_of(session)
        self._attr_supported_features = self._features_of(session)
        self._attr_volume_level = self._volume_of(session)
        self._attr_media_title = (
            file.get("currentTitle")
            or file.get("currentFileName")
            or track.get("title")
        )
        self._attr_media_artist = file.get("currentArtist") or track.get("artist")
        self._attr_media_album_name = track.get("album")
        # Spotify asks for its sign and a link beside its songs (D-279, D-294).
        is_spotify = session is not None and session["source"]["kind"] == "spotify"
        self._attr_icon = "mdi:spotify" if is_spotify else None
        self._attr_extra_state_attributes = (
            {"spotify_url": spotify["url"]} if "url" in spotify else {}
        )
        self._attr_media_playlist = session["source"]["displayName"] if file else None
        self._attr_shuffle = file.get("shuffle")
        self._attr_repeat = RepeatMode(file["repeatMode"]) if file else None

        duration = file.get("mediaDurationMs")
        self._attr_media_duration = duration // 1000 if duration else None
        if session and file.get("mediaPositionMs") is not None:
            read_at = self.coordinator.data.read_at[session["id"]]
            self._update_position(file["mediaPositionMs"], read_at)
        else:
            self._attr_media_position = None
            self._attr_media_position_updated_at = None

        self._cover = None
        if cover := file.get("cover"):
            self._cover = (cover["libraryId"], cover["itemId"])
        elif session and (cover_id := track.get("coverId")):
            self._cover = (session["id"], cover_id)
        self._attr_media_image_hash = "-".join(self._cover) if self._cover else None

        self._attr_group_members = self._group_of(session)

    def _state_of(self, session: dict[str, Any] | None) -> MediaPlayerState:
        playback = self._room["playback"]["state"]
        if playback == "busy":
            # A playback this user may not see: on, and nothing else is known.
            return MediaPlayerState.ON
        if session is None:
            return MediaPlayerState.IDLE
        if playback == "starting" or session["lifecycle"] == "starting":
            return MediaPlayerState.BUFFERING
        if session["lifecycle"] != "active":
            return MediaPlayerState.IDLE
        return _SOURCE_STATES.get(session["sourceStatus"], MediaPlayerState.IDLE)

    @staticmethod
    def _features_of(session: dict[str, Any] | None) -> MediaPlayerEntityFeature:
        features = _ALWAYS
        if session is None:
            return features
        features |= (
            MediaPlayerEntityFeature.STOP
            | MediaPlayerEntityFeature.VOLUME_SET
            | MediaPlayerEntityFeature.VOLUME_STEP
        )
        for control in session.get("controls", []):
            features |= _CONTROLS[control]
        if file := session.get("file"):
            features |= (
                MediaPlayerEntityFeature.SHUFFLE_SET
                | MediaPlayerEntityFeature.REPEAT_SET
            )
            if file.get("mediaDurationMs"):
                features |= MediaPlayerEntityFeature.SEEK
        return features

    def _members(self, session: dict[str, Any]) -> list[dict[str, Any]]:
        """Return the room's own speakers in a playback."""
        own = {speaker["id"] for speaker in self._room["members"]}
        return [m for m in session["members"] if m["speaker"]["id"] in own]

    def _audible(self, session: dict[str, Any]) -> list[dict[str, Any]]:
        """Return the room's speakers that take a volume; an offline one does not."""
        return [m for m in self._members(session) if m["speaker"]["online"]]

    def _has_master(self, session: dict[str, Any]) -> bool:
        """Whether the playback's master volume moves this room and no other."""
        return session.get("masterVolume") is not None and len(
            self._members(session)
        ) == len(session["members"])

    def _volume_of(self, session: dict[str, Any] | None) -> float | None:
        if session is None:
            return None
        if members := self._audible(session):
            return max(m["outputVolume"] for m in members) / 100
        return session["masterVolume"] / 100 if self._has_master(session) else None

    def _update_position(self, position_ms: int, read_at: datetime) -> None:
        position = position_ms // 1000
        shown: int | None = self._attr_media_position
        shown_at: datetime | None = self._attr_media_position_updated_at
        if shown is not None and shown_at is not None:
            if self._attr_state == MediaPlayerState.PLAYING:
                shown += int((read_at - shown_at).total_seconds())
            if abs(shown - position) <= _POSITION_TOLERANCE_S:
                return
        self._attr_media_position = position
        self._attr_media_position_updated_at = read_at

    def _group_of(self, session: dict[str, Any] | None) -> list[str] | None:
        """List the players of the rooms that play together, the origin first."""
        if session is None:
            return None
        rooms = [
            room_id
            for room_id, room in self.coordinator.data.rooms.items()
            if room["playback"].get("sessionId") == session["id"]
        ]
        if len(rooms) < 2:
            return None
        rooms.sort(key=lambda room_id: room_id != session["origin"]["id"])
        registry = er.async_get(self.coordinator.hass)
        entities = (
            registry.async_get_entity_id("media_player", DOMAIN, room) for room in rooms
        )
        return [entity for entity in entities if entity]

    # ---- Pictures --------------------------------------------------------------

    async def async_get_media_image(self) -> tuple[bytes | None, str | None]:
        """Read the cover through motif's sign-in, which a browser does not have."""
        if self._cover is None:
            return None, None
        client, session = self.coordinator.client, self._session
        read = (
            client.library_cover
            if session and session.get("file")
            else client.session_cover
        )
        try:
            return await read(*self._cover)
        except MotifError:
            return None, None

    async def async_get_browse_image(
        self,
        media_content_type: str,
        media_content_id: str,
        media_image_id: str | None = None,
    ) -> tuple[bytes | None, str | None]:
        """Read a cover for the media browser."""
        if media_image_id is None:
            return None, None
        library_id, _, item_id = media_image_id.partition("/")
        try:
            return await self.coordinator.client.library_cover(library_id, item_id)
        except MotifError:
            return None, None

    # ---- Controls ----------------------------------------------------------------

    def _playing(self) -> dict[str, Any]:
        if (session := self._session) is None:
            raise _refused("nothing_plays")
        return session

    def _show(self, session: dict[str, Any]) -> None:
        """Show an answer at once, and give the next request its incarnation."""
        data = self.coordinator.data
        self.coordinator.async_set_updated_data(
            replace(
                data,
                sessions={**data.sessions, session["id"]: session},
                read_at={**data.read_at, session["id"]: dt_util.utcnow()},
            )
        )

    async def _change(
        self,
        change: Callable[[dict[str, Any]], Awaitable[dict[str, Any]]],
        *,
        same_song: bool = False,
    ) -> None:
        """Send a change bound to the session as last read; once more if it moved on.

        With same_song the change is meant for the song on screen: when another
        one plays by now, the refusal stands.
        """
        session = self._playing()
        try:
            answer = await change(session)
        except MotifApiError as err:
            if err.code != "stale_incarnation":
                raise
            fresh = await self.coordinator.client.session(session["id"])
            if same_song and _song(fresh) != _song(session):
                raise
            answer = await change(fresh)
        self._show(answer)

    async def _control(
        self, control: str, same_song: bool = False, **values: Any
    ) -> None:
        client = self.coordinator.client
        await self._change(
            lambda session: client.control(session, control, **values),
            same_song=same_song,
        )

    @_action
    async def async_media_play(self) -> None:
        """Go on after a pause."""
        await self._control("resume")

    @_action
    async def async_media_pause(self) -> None:
        """Pause, in every room that plays along."""
        await self._control("pause")

    @_action
    async def async_media_next_track(self) -> None:
        """Play the next song."""
        await self._control("next", same_song=True)

    @_action
    async def async_media_previous_track(self) -> None:
        """Go back to the start of the song, or to the one before."""
        await self._control("previous", same_song=True)

    @_action
    async def async_media_seek(self, position: float) -> None:
        """Move within the song."""
        await self._control("seek", same_song=True, positionMs=int(position * 1000))

    @_action
    async def async_media_stop(self) -> None:
        """End the playback, in every room that plays along."""
        if session := self._session:
            await self._stop(session)
            await self.coordinator.async_refresh()

    @_action
    async def async_set_repeat(self, repeat: RepeatMode) -> None:
        """Set the repeat mode."""
        client = self.coordinator.client
        await self._change(lambda session: client.set_repeat(session, repeat.value))

    @_action
    async def async_set_shuffle(self, shuffle: bool) -> None:
        """Mix the songs still to come, or put them back in order."""
        await self._edit_queue({"op": "shuffle", "enabled": shuffle})

    @_action
    async def async_set_volume_level(self, volume: float) -> None:
        """Set the volume of this room only, also while others play along."""
        client = self.coordinator.client
        # A fresh read: the event of a change just before may not be here yet.
        session = await client.session(self._playing()["id"])
        target = round(volume * 100)
        master = session.get("masterVolume")
        own = self._audible(session)
        # The loudest speaker gets the volume, the others keep their share of it.
        most = max((m["individualVolume"] for m in own), default=0)
        share = {
            m["speaker"]["id"]: m["individualVolume"] / most if most else 1 for m in own
        }
        if self._has_master(session):
            master = target
            await self._change(lambda s: client.set_master_volume(s, target))
        elif not own:
            raise _refused("room_offline")
        elif master is not None and target > master:
            master = target
            await self._raise_master(session, target, set(share))
        # A speaker's output is its level times the master volume. A room that
        # was turned down in a group gets its full range back here.
        if master is None:
            full = float(target)
        else:
            full = target * 100 / master if master else 100
        for member in own:
            speaker_id = member["speaker"]["id"]
            level = round(share[speaker_id] * full)
            if level != member["individualVolume"]:
                await self._set_level(speaker_id, level)

    async def _set_level(self, speaker_id: str, level: int) -> None:
        """Set a speaker's level; one that is offline by now does not take any."""
        try:
            await self.coordinator.client.set_speaker_volume(speaker_id, level)
        except MotifApiError as err:
            if err.code != "speaker_offline":
                raise

    async def _raise_master(
        self, session: dict[str, Any], volume: int, own: set[str]
    ) -> None:
        """Raise the master volume, with the other rooms as loud as before.

        A speaker's output is its level times the master, so the others are
        turned down first; when anything is refused, they get their level back.
        """
        client = self.coordinator.client
        turned_down = []
        try:
            for member in session["members"]:
                speaker = member["speaker"]
                if speaker["id"] in own:
                    continue
                turned_down.append(member)
                await self._set_level(
                    speaker["id"], round(member["outputVolume"] * 100 / volume)
                )
            await self._change(lambda s: client.set_master_volume(s, volume))
        except MotifError:
            for member in turned_down:
                with suppress(MotifError):
                    await client.set_speaker_volume(
                        member["speaker"]["id"], member["individualVolume"]
                    )
            raise

    @_action
    async def async_set_sleep_timer(self, minutes: int) -> None:
        """End the playback by itself, in every room that plays along."""
        self._show(
            await self.coordinator.client.set_sleep_timer(self._playing(), minutes)
        )

    @_action
    async def async_clear_sleep_timer(self) -> None:
        """Let the playback go on; without one there is nothing to do."""
        if session := self._session:
            self._show(await self.coordinator.client.set_sleep_timer(session, None))

    # ---- Queue and libraries -----------------------------------------------------

    async def _edit_queue(self, edit: dict[str, Any]) -> dict[str, Any]:
        """Change the queue, on a fresh read: its revision is not in every event.

        When the song or the queue changes right then, the edit is refused and
        goes out again on a new read.
        """
        client = self.coordinator.client
        session_id = self._playing()["id"]
        for tries_left in reversed(range(_EDIT_TRIES)):
            session = await client.session(session_id)
            if "file" not in session:
                raise _refused("no_queue")
            try:
                return await client.edit_queue(session, edit)
            except MotifApiError as err:
                if err.code not in _MOVED_ON or not tries_left:
                    raise
        raise AssertionError  # The last try returns or raises.

    async def async_browse_media(
        self,
        media_content_type: MediaType | str | None = None,
        media_content_id: str | None = None,
    ) -> BrowseMedia:
        """Show the music and the libraries."""
        return await async_browse(self.coordinator.client, self, media_content_id)

    async def async_search_media(self, query: SearchMediaQuery) -> SearchMedia:
        """Search songs, albums, artists and playlists."""
        return await async_search(self.coordinator.client, self, query)

    @_action
    async def async_play_media(
        self,
        media_type: MediaType | str,
        media_id: str,
        enqueue: MediaPlayerEnqueue | None = None,
        announce: bool | None = None,
        **kwargs: Any,
    ) -> None:
        """Play something from motif's media browser in this room."""
        try:
            media = parse_media(media_id)
        except ValueError:
            raise _refused("media_not_supported") from None
        if announce:
            raise _refused("announce_not_supported")

        if self._session and enqueue in (
            MediaPlayerEnqueue.ADD,
            MediaPlayerEnqueue.NEXT,
            MediaPlayerEnqueue.PLAY,
        ):
            await self._enqueue(media, enqueue)
            return
        await self._leave()
        await self.coordinator.client.start(
            self._room_id,
            # As in motif, a song goes on with its album. "Replace" names the whole
            # queue, and "add" and "next" add one song, also to an empty queue.
            media.source(go_on=enqueue in (None, MediaPlayerEnqueue.PLAY)),
        )
        # The next step of an automation may already set the volume.
        await self.coordinator.async_refresh()

    async def _enqueue(
        self, media: MediaId | MusicId, enqueue: MediaPlayerEnqueue
    ) -> None:
        is_next = enqueue is MediaPlayerEnqueue.NEXT
        if isinstance(media, MusicId):
            edit = {"op": "add", "selection": media.selection(), "next": is_next}
            # Such an edit puts the songs next by itself.
            is_next = False
        elif media.item_id is None:
            # editQueue appends a file or a folder, never a whole library.
            raise _refused("library_not_queueable")
        else:
            edit = {
                "op": "append",
                "libraryId": media.library_id,
                "itemId": media.item_id,
            }
        client = self.coordinator.client
        queue = await self._edit_queue(edit)
        added = queue["added"]
        first = len(queue["items"]) - added
        if enqueue is MediaPlayerEnqueue.PLAY:
            jump = {"queueRevision": queue["queueRevision"], "position": first}
            try:
                await client.control(_bound(queue), "play-item", **jump)
            except MotifApiError as err:
                if err.code != "stale_incarnation":
                    raise
                # The next song has started; a queue changed by somebody else
                # is still refused by its revision.
                session = await client.session(queue["sessionId"])
                await client.control(session, "play-item", **jump)
        elif is_next:
            following = queue["currentPosition"] + 1
            if first == following:
                return
            if added > _MAX_MOVES:
                raise _refused("too_many_for_next")
            await self._move_up(queue, first, added)

    async def _move_up(self, queue: dict[str, Any], first: int, added: int) -> None:
        """Move the items from a position on to where the next song is.

        The API only appends at the end and moves one item at a time. When the
        next song starts meanwhile, the rest follows behind what is playing.
        """
        client = self.coordinator.client
        session = _bound(queue)
        target = queue["currentPosition"] + 1
        for source in range(first, first + added):
            edit = {"op": "move", "fromPosition": source, "toPosition": target}
            try:
                queue = await client.edit_queue(session, edit)
            except MotifApiError as err:
                if err.code != "stale_incarnation":
                    raise
                session = await client.session(session["id"])
                if session["file"]["queueRevision"] != queue["queueRevision"]:
                    raise  # Somebody else changed the queue: the positions are old.
                target = max(target, session["file"]["currentPosition"] + 1)
                if target >= source:
                    return
                edit["toPosition"] = target
                queue = await client.edit_queue(session, edit)
            session = _bound(queue)
            target += 1

    async def _leave(self) -> None:
        """Free the room's speakers; other rooms play on."""
        if (session := self._session) is None:
            return
        if len(self._members(session)) == len(session["members"]):
            await self._stop(session)
        else:
            await self._take_out(session)

    async def _stop(self, session: dict[str, Any]) -> None:
        try:
            await self.coordinator.client.stop(session)
        except MotifApiError as err:
            if err.code != "not_found":  # It has ended by itself.
                raise

    async def _take_out(self, session: dict[str, Any]) -> None:
        """Take this room out of a playback that goes on elsewhere."""
        try:
            await self.coordinator.client.remove_room(session, self._room_id)
        except MotifApiError as err:
            if err.code in ("not_found", "session_not_active"):
                return  # It has ended by itself.
            own = {m["speaker"]["id"] for m in self._members(session)}
            if err.code != "member_required" or session.get("sourceSpeakerId") in own:
                raise
            # Every speaker elsewhere is offline: nothing is left to go on.
            await self._stop(session)

    # ---- Rooms playing together --------------------------------------------------

    @_action
    async def async_join_players(self, group_members: list[str]) -> None:
        """Let other rooms play along with this one."""
        session = self._playing()
        registry = er.async_get(self.hass)
        rooms = []
        for entity_id in group_members:
            entry = registry.async_get(entity_id)
            if (
                entry is None
                or entry.platform != DOMAIN
                or entry.config_entry_id != self.coordinator.config_entry.entry_id
            ):
                raise _refused("not_a_room")
            if entry.unique_id != self._room_id:
                rooms.append(entry.unique_id)
        for room_id in rooms:
            session = await self.coordinator.client.add_room(session, room_id)
        await self.coordinator.async_refresh()

    @_action
    async def async_unjoin_player(self) -> None:
        """Take this room out; a room that plays alone plays on."""
        session = self._session
        if session and len(self._members(session)) < len(session["members"]):
            await self._take_out(session)
            await self.coordinator.async_refresh()


def _bound(queue: dict[str, Any]) -> dict[str, Any]:
    """Return the session an answered queue belongs to, as far as a change needs it."""
    return {
        "id": queue["sessionId"],
        "incarnation": queue["incarnation"],
        "file": {"queueRevision": queue["queueRevision"]},
    }


def _song(session: dict[str, Any]) -> Any:
    """Tell one song of a playback from another."""
    if file := session.get("file"):
        return file["currentPosition"], file["currentFileName"]
    track = session.get("bluetoothTrack") or session.get("spotifyTrack") or {}
    return track.get("title"), track.get("artist")
