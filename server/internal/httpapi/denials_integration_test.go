//go:build integration

package httpapi

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/operations"
)

// denial is one request of TestDenialsByOperation that the server must
// refuse.
type denial struct {
	op     string
	caller string            // "" no session, "bert" no rights, "cara" Use on the library only
	params map[string]string // path parameters; any other one is a fresh UUID
	query  string
	body   string
	want   int // 0: the status of the operation's rule kind (denialStatus)
}

// denialStatus is the answer a rule kind gives the caller of a denial row
// when the row names none: 401 for a rule any signed-in user passes, 403 for
// an administrator rule and 404 for an item rule on an item the caller cannot
// see.
func denialStatus(kind string) int {
	switch kind {
	case "authenticated", "refresh":
		return http.StatusUnauthorized
	case "admin", "library_browse":
		return http.StatusForbidden
	default:
		return http.StatusNotFound
	}
}

// Verifies: NFR-PERM-001, CON-OPS-005, FR-PERM-004, FR-PERM-005 (every
// non-public App API operation refuses a caller without the right it needs,
// with the status of its rule kind), D-176 (manage:library: no Use is 404,
// Use only is 403)
func TestDenialsByOperation(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	d := f.rdb
	lib := d.library("Shared", false, true)
	d.libraryGrant(f.caraID, lib, false)
	speaker := d.speaker("Patio", "adopted", pgtype.UUID{})
	libID, item := lib.String(), itemIDOf("a.flac")
	onLib := map[string]string{"libraryId": libID, "itemId": item}

	caraPhone := d.id(`
		INSERT INTO remembered_phones (id, user_id, speaker_id, node_phone_id, paired_at, last_used_at)
		VALUES (uuidv7(), $1, $2, uuidv7(), now(), now()) RETURNING id`, f.caraID, speaker)

	caraToken := d.id(`
		INSERT INTO device_tokens (id, user_id, token_hmac, name, created_at, last_used_at)
		VALUES (uuidv7(), $1, 'x', 'Home Assistant', now(), now()) RETURNING id`, f.caraID)

	rows := []denial{
		{op: "logout"},
		{op: "revokeCurrentDeviceToken"},
		{op: "revokeCurrentDeviceToken", caller: "bert"}, // a session is no device token
		{op: "listMyDeviceTokens"},
		{op: "refreshSession"},
		{op: "listAvatars"},
		{op: "streamEvents"},
		{op: "getMe"},
		{op: "updateMe", body: `{"avatar":null}`},
		{op: "deleteMyAccount", body: `{"password":"x"}`},
		{op: "changeMyPassword", body: `{"currentPassword":"x","newPassword":"y"}`},
		{op: "listMySessions"},
		{op: "endMyOtherSessions"},
		{op: "listMyBluetoothPhones"},
		{op: "listPlaybackSessions"},
		{op: "listRooms"},
		{op: "listFloors"},
		{op: "listSpeakerGroups"},
		{op: "listSpeakers"},
		{op: "getMusicOverview"},
		{op: "listMusicAlbums"},
		{op: "listMusicArtists"},
		{op: "setMusicFavourites"},
		{op: "listMusicGenres"},
		{op: "getMusicListening"},
		{op: "getMusicLyrics"},
		{op: "getMusicSong"},
		{op: "listPlaylists"},
		{op: "createPlaylist"},
		{op: "importPlaylist"},
		{op: "previewPlaylistRules"},
		{op: "deletePlaylist"},
		{op: "updatePlaylist"},
		{op: "exportPlaylist"},
		{op: "addPlaylistSongs"},
		{op: "setPlaylistOrder"},
		{op: "rescanMusic"},
		{op: "searchMusic"},
		{op: "listMusicSongs"},
		{op: "setMusicTags"},
		{op: "setMusicTagsEach"},
		{op: "undoMusicTags"},
		{op: "renameMusic"},
		{op: "forgetMissingMusic"},
		{op: "hideMusicCopies"},
		{op: "showMusicCopies"},
		{op: "getMusicTidy"},
		{op: "getMusicLetters"},

		{op: "getMusicSettings", caller: "bert"},
		{op: "setMusicSettings", caller: "bert", body: `{"onlineLyrics":true}`},
		{op: "getMonitoring", caller: "bert"},
		{op: "getLogs", caller: "bert"},
		{op: "getLogCounts", caller: "bert"},
		{op: "listInvitations", caller: "bert"},
		{op: "createInvitation", caller: "bert", body: `{}`},
		{op: "revokeInvitation", caller: "bert"},
		{op: "listLibraries", caller: "bert"},
		{op: "createLibrary", caller: "bert", body: `{}`},
		{op: "deleteLibrary", caller: "bert", params: onLib},
		{op: "updateLibrary", caller: "bert", params: onLib, body: `{}`},
		{op: "publishLibrary", caller: "bert", params: onLib, body: `{}`},
		{op: "listPendingSpeakers", caller: "bert"},
		{op: "adoptSpeaker", caller: "bert", body: `{}`},
		{op: "rejectSpeaker", caller: "bert"},
		{op: "createRoom", caller: "bert", body: `{"name":"Hall"}`},
		{op: "createFloor", caller: "bert", body: `{"name":"Attic"}`},
		{op: "setFloorOrder", caller: "bert", body: `{"floorIds":[]}`},
		{op: "updateFloor", caller: "bert", body: `{"name":"Attic"}`},
		{op: "deleteFloor", caller: "bert"},
		{op: "setRoomPlaces", caller: "bert", body: `{"floorId":null,"places":[{"roomId":"` + uuid.NewString() + `","place":null}]}`},
		{op: "getSpeakerLogs", caller: "bert", params: map[string]string{"speakerId": speaker.String()}},
		{op: "testSpeakerMediaPath", caller: "bert", params: map[string]string{"speakerId": speaker.String()}},
		{op: "getSpotifySettings", caller: "bert"},
		{op: "getSpotifySettings", want: 401},
		{op: "setSpotifyKey", caller: "bert", body: `{"key":"k","acceptTerms":true}`},
		{op: "setSpotifyKey", body: `{"key":"k","acceptTerms":true}`, want: 401},
		{op: "deleteSpotifyKey", caller: "bert"},
		{op: "deleteSpotifyKey", want: 401},
		{op: "setSpeakerSpotifyVisibility", caller: "bert", params: map[string]string{"speakerId": speaker.String()}, body: `{"visible":true}`},
		{op: "setSpeakerSpotifyVisibility", params: map[string]string{"speakerId": speaker.String()}, body: `{"visible":true}`, want: 401},
		{op: "setRoomSpotifyVisibility", caller: "bert", body: `{"visible":true}`},
		{op: "setRoomSpotifyVisibility", body: `{"visible":true}`, want: 401},
		{op: "listUserGroups", caller: "bert"},
		{op: "createUserGroup", caller: "bert", body: `{"name":"G"}`},
		{op: "deleteUserGroup", caller: "bert"},
		{op: "getUserGroup", caller: "bert"},
		{op: "renameUserGroup", caller: "bert", body: `{"name":"G"}`},
		{op: "replaceUserGroupGrants", caller: "bert", params: map[string]string{"itemKind": "room"}, body: `{"grants":[]}`},
		{op: "replaceUserGroupMembers", caller: "bert", body: `{"userIds":[]}`},
		{op: "listUsers", caller: "bert"},
		{op: "deleteUser", caller: "bert", params: map[string]string{"userId": f.caraID.String()}},
		{op: "setAdministratorStatus", caller: "bert", params: map[string]string{"userId": f.bertID.String()}, body: `{"isAdmin":true}`},
		{op: "replaceUserGrants", caller: "bert", params: map[string]string{"userId": f.bertID.String(), "itemKind": "room"}, body: `{"grants":[]}`},
		{op: "issueRecoveryLink", caller: "bert", params: map[string]string{"userId": f.caraID.String()}},
		{op: "endUserSessions", caller: "bert", params: map[string]string{"userId": f.caraID.String()}},

		// Item rules: the item exists, the caller has no Use on it.
		{op: "getLibraryCover", caller: "bert", params: onLib},
		{op: "browseLibrary", caller: "bert", params: onLib},
		{op: "uploadLibraryFile", caller: "bert", params: onLib, query: "?name=a.flac"},
		{op: "uploadLibraryFile", caller: "cara", params: onLib, query: "?name=a.flac", want: http.StatusForbidden},
		{op: "createLibraryFolder", caller: "bert", params: onLib, body: `{"name":"New"}`},
		{op: "createLibraryFolder", caller: "cara", params: onLib, body: `{"name":"New"}`, want: http.StatusForbidden},
		{op: "deleteLibraryItem", caller: "bert", params: onLib},
		{op: "deleteLibraryItem", caller: "cara", params: onLib, want: http.StatusForbidden},
		{op: "setLibraryFolderOrder", caller: "bert", params: onLib, body: `{"itemIds":[]}`},
		{op: "setLibraryFolderOrder", caller: "cara", params: onLib, body: `{"itemIds":[]}`, want: http.StatusForbidden},
		{op: "getSpeaker", caller: "bert", params: map[string]string{"speakerId": speaker.String()}},
		{op: "listSpeakerOutputs", caller: "bert", params: map[string]string{"speakerId": speaker.String()}},
		{op: "selectSpeakerOutput", caller: "bert", params: map[string]string{"speakerId": speaker.String()}, body: `{"outputId":"default"}`},
		{op: "setSpeakerSessionVolume", caller: "bert", params: map[string]string{"speakerId": speaker.String()}, body: `{"volume":10}`},
		{op: "removeSpeaker", caller: "bert", params: map[string]string{"speakerId": speaker.String()}},
		{op: "updateSpeaker", caller: "bert", params: map[string]string{"speakerId": speaker.String()}, body: `{"name":"Deck"}`},
		{op: "setRoomSpeakerPosition", caller: "bert", params: map[string]string{"speakerId": speaker.String()}, body: `{"x":1,"y":1}`},
		{op: "clearRoomSpeakerPosition", caller: "bert", params: map[string]string{"speakerId": speaker.String()}},
		{op: "getRoom", caller: "bert"},
		{op: "updateRoom", caller: "bert", body: `{"name":"Hall"}`},
		{op: "deleteRoom", caller: "bert"},
		{op: "changeRoomMembers", caller: "bert", body: `{"addSpeakerIds":["` + speaker.String() + `"]}`},
		{op: "getRoomPlan", caller: "bert"},
		{op: "putRoomPlan", caller: "bert", body: `{}`},
		{op: "deleteRoomPlan", caller: "bert"},
		{op: "getSpeakerGroup", caller: "bert"},
		{op: "updateSpeakerGroup", caller: "bert", body: `{"name":"G"}`},
		{op: "deleteSpeakerGroup", caller: "bert"},
		{op: "createSpeakerGroup", caller: "bert", body: `{"name":"G"}`, want: http.StatusForbidden},
		{op: "getUser", caller: "bert", params: map[string]string{"userId": f.caraID.String()}},
		{op: "getUserRights", caller: "bert", params: map[string]string{"userId": f.caraID.String()}},
		{op: "endMySession", caller: "bert", params: map[string]string{"authSessionId": f.sessionOf(f.cara).String()}},
		{op: "revokeMyDeviceToken", caller: "bert", params: map[string]string{"deviceTokenId": caraToken.String()}},
		{op: "forgetMyBluetoothPhone", caller: "bert", params: map[string]string{"phoneId": caraPhone.String()}},

		// Playback: the session or the target is not the caller's.
		{op: "startPlayback", caller: "bert", body: `{"target":{"kind":"speaker","id":"` + speaker.String() + `"},"source":{"kind":"bluetooth"}}`},
		{op: "getPlaybackSession", caller: "bert"},
		{op: "getSessionCover", caller: "bert"},
		{op: "answerBluetoothPairing", caller: "bert", body: `{"incarnation":0,"accept":true}`},
		{op: "setMasterVolume", caller: "bert", body: `{"incarnation":0,"volume":10}`},
		{op: "nextQueueItem", caller: "bert", body: `{"incarnation":0}`},
		{op: "previousQueueItem", caller: "bert", body: `{"incarnation":0}`},
		{op: "pausePlayback", caller: "bert", body: `{"incarnation":0}`},
		{op: "resumePlayback", caller: "bert", body: `{"incarnation":0}`},
		{op: "seekPlayback", caller: "bert", body: `{"incarnation":0,"positionMs":0}`},
		{op: "playQueueItem", caller: "bert", body: `{"incarnation":0,"queueRevision":0,"position":0}`},
		{op: "stopPlayback", caller: "bert", body: `{"incarnation":0}`},
		{op: "addPlaybackTarget", caller: "bert", body: `{"target":{"kind":"speaker","id":"` + speaker.String() + `"},"takeOver":true}`},
		{op: "removePlaybackTarget", caller: "bert", body: `{"target":{"kind":"speaker","id":"` + speaker.String() + `"}}`},
		{op: "getQueue", caller: "bert"},
		{op: "editQueue", caller: "bert", body: `{"incarnation":0,"queueRevision":0,"edit":{"op":"remove","position":0}}`},
		{op: "setSleepTimer", caller: "bert", body: `{"minutes":5}`},
		{op: "setRepeatMode", caller: "bert", body: `{"incarnation":0,"mode":"off"}`},
	}

	byID := map[string]operations.Operation{}
	for _, op := range operations.App.Operations {
		byID[op.ID] = op
	}
	covered := map[string]map[int]bool{}
	for _, r := range rows {
		op, ok := byID[r.op]
		if !ok {
			t.Errorf("row for unknown operation %s", r.op)
			continue
		}
		kind := permRuleKind(r.op)
		want := r.want
		if want == 0 {
			want = denialStatus(kind)
		}
		if covered[r.op] == nil {
			covered[r.op] = map[int]bool{}
		}
		covered[r.op][want] = true
		path := pathParam.ReplaceAllStringFunc(op.Path, func(m string) string {
			if v, ok := r.params[m[1:len(m)-1]]; ok {
				return v
			}
			return uuid.NewString()
		})
		header := stateChanging("")
		switch r.caller {
		case "bert":
			header = stateChanging(access(f.bert.access))
		case "cara":
			header = stateChanging(access(f.cara.access))
		}
		resp := do(t, f.loose, op.Method, f.srv.URL+"/api/v1"+path+r.query, r.body, header)
		if resp.StatusCode != want {
			t.Errorf("%s (%s) %s %s as %q = %d, want %d", r.op, kind, op.Method, path, r.caller, resp.StatusCode, want)
		}
	}

	// Every operation the permission meta-test asks about has its row; a
	// manage:library operation has both of its denials.
	for _, op := range operations.App.Operations {
		kind := permRuleKind(op.ID)
		_, routed := itemRules[kind]
		if permExempt(kind) || (!appImplemented[op.ID] && !routed) {
			continue
		}
		got := covered[op.ID]
		switch {
		case len(got) == 0:
			t.Errorf("%s (%s) has no denial row", op.ID, kind)
		case kind == "manage:library" && (!got[http.StatusNotFound] || !got[http.StatusForbidden]):
			t.Errorf("%s (manage:library) needs a 404 and a 403 row", op.ID)
		}
	}
}
