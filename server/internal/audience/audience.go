// Package audience builds the event audiences of resources from the grants
// in the database: the users who may read the resource now plus
// administrators. The handlers (internal/httpapi) and the background jobs
// share it; it never imports internal/httpapi (depguard).
package audience

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Speaker is the event audience of a speaker resource: the users whose
// grants give them Use on the speaker now, plus every subscriber that is an
// administrator when the event is delivered (events.UsersOrAdmins).
//
// The grant holders are a snapshot taken here, because an Audience runs
// under the hub's lock and must do no I/O. Take it in the transaction of the
// change (q = s.queries.WithTx(tx)) and publish after the commit:
//
//   - before a deletion, since the grants go with the speaker;
//   - before and after a change that can move Use (a room or speaker-group
//     membership change), combined with events.AnyOf, so users who lose Use
//     learn of the change too and re-read it (they get 404).
//
// A user whose rights change between the snapshot and the delivery is
// judged by the snapshot; the event carries only type and ID, and the REST
// re-read checks rights again.
func Speaker(ctx context.Context, q *db.Queries, speakerID pgtype.UUID) (events.Audience, error) {
	return holders(q.SpeakerUseHolders(ctx, speakerID))
}

// Room is the event audience of a room and of its plan (`room` and
// `roomPlan` events): the users whose room grants give them Use on the room
// now, plus administrators by their flag at delivery. The holders are a
// snapshot, taken as for Speaker: before a deletion, and before and after a
// grant change (events.AnyOf).
func Room(ctx context.Context, q *db.Queries, roomID pgtype.UUID) (events.Audience, error) {
	return holders(q.RoomUseHolders(ctx, roomID))
}

// SpeakerGroup is the event audience of a speaker group: the users whose
// speaker-group grants give them Use on it now, plus administrators. A
// snapshot, as for Speaker.
func SpeakerGroup(ctx context.Context, q *db.Queries, groupID pgtype.UUID) (events.Audience, error) {
	return holders(q.SpeakerGroupUseHolders(ctx, groupID))
}

// Origin is the audience of a session's events: the users with Use on its
// origin now (a snapshot, see Speaker) plus administrators.
func Origin(ctx context.Context, q *db.Queries, origin appapi.Target) (events.Audience, error) {
	id := pgtype.UUID{Bytes: origin.Id, Valid: true}
	switch origin.Kind {
	case appapi.TargetKindRoom:
		return Room(ctx, q, id)
	case appapi.TargetKindSpeakerGroup:
		return SpeakerGroup(ctx, q, id)
	}
	return Speaker(ctx, q, id)
}

// Library is the shared part of a `library` event audience: always the
// administrators, and when the library is published before or after the
// change (published), also every user library_browse admits through a
// target grant now (FR-AUDIO-012 "shared audience"). It lacks the library's
// grant holders; use LibraryOf where the library is known. The holders are
// a snapshot, as for Speaker.
func Library(ctx context.Context, q *db.Queries, published bool) (events.Audience, error) {
	if !published {
		return events.Administrators(), nil
	}
	return holders(q.TargetUseHolders(ctx))
}

// LibraryOf is the event audience of a `library` event about one library
// (D-176): Library plus the users whose library grants (own or through a
// user group) give them Use on it now. A snapshot, as for Speaker: take it
// before a deletion, since the grants go with the library, and before and
// after a grant change (events.AnyOf), so a user who loses Use learns of the
// change too. A disabled library is invisible to everyone but
// administrators, grant holders included (ADR 0065), so when it is disabled
// both before and after the change (enabled false) only administrators are
// told; pass the OR of the two states, so those who could read it until the
// change learn that it went.
func LibraryOf(ctx context.Context, q *db.Queries, libraryID pgtype.UUID, published, enabled bool) (events.Audience, error) {
	if !enabled {
		return events.Administrators(), nil
	}
	shared, err := Library(ctx, q, published)
	if err != nil {
		return nil, err
	}
	granted, err := holders(q.LibraryGrantHolders(ctx, libraryID))
	if err != nil {
		return nil, err
	}
	return events.AnyOf(shared, granted), nil
}

// holders admits the given grant holders and administrators, passing a
// read error through.
func holders(ids []pgtype.UUID, err error) (events.Audience, error) {
	if err != nil {
		return nil, err
	}
	return events.UsersOrAdmins(store.UUIDs(ids)...), nil
}
