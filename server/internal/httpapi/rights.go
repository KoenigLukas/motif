package httpapi

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Effective rights on speakers, rooms, speaker groups and libraries
// (FR-PERM-002, FR-PERM-003, FR-PERM-004, FR-PERM-007, FR-PERM-011,
// NFR-PERM-001, D-014, D-176), for the router's use:* and manage:* rule
// kinds, the handlers of custom rules, rights-filtered lists and event
// audiences.
//
//   - A user's grants are the union of their own permission set and the sets
//     of all their user groups (FR-PERM-003). A grant row means Use;
//     can_manage adds Manage, and Manage implies Use (D-014).
//   - Speaker Use also comes from Use on the speaker's room and on any
//     speaker group containing it (FR-PERM-007, the view
//     effective_speaker_use). Manage stays scoped to the item named in the
//     grant: Manage on a room or speaker group gives no Manage on its
//     speakers (FR-PERM-007).
//   - Room and speaker-group rights come only from grants on that room or
//     group (none from rights on member speakers).
//   - Library Use comes from a library grant, or from publication: the
//     library is published and enabled and the user holds Use on a playback
//     target (D-075, D-176). Library Manage comes only from a grant with
//     Manage (ADR 0063 point 9). A disabled library gives a
//     non-administrator neither, grant or not, so every use:library and
//     manage:library gate answers 404 for it (FEAT-021). Availability is
//     not part of the stored
//     rule: the operations that read files refresh it and answer 409
//     library_unavailable to a caller with Use.
//   - Administrators (the direct grant read with the session, FR-PERM-011)
//     hold Use and Manage on every existing item.
//   - Only adopted speakers exist for rights: an unknown, pending or rejected
//     speaker ID has no rights for anybody, administrators included.

// ItemRights are a caller's effective rights on one item.
type ItemRights struct {
	// Exists is false when no such item exists (for a speaker: no adopted
	// one); Use and Manage are then false.
	Exists bool
	Use    bool
	Manage bool
}

// RightsStore reads the rights of users. Its Use answers come from the view
// effective_speaker_use, which includes administrators; Manage answers come
// from grants only. QueriesRights is the database's.
type RightsStore interface {
	// SpeakerRights returns the user's grant-based rights on an adopted
	// speaker, Exists false when there is none with the ID.
	SpeakerRights(ctx context.Context, userID, speakerID pgtype.UUID) (ItemRights, error)
	// RoomRights returns the user's grant-based rights on a room, Exists
	// false when there is none with the ID.
	RoomRights(ctx context.Context, userID, roomID pgtype.UUID) (ItemRights, error)
	// RoomsRights returns the user's grant-based rights on each listed room,
	// in one query; IDs with no room are absent.
	RoomsRights(ctx context.Context, userID pgtype.UUID, roomIDs []pgtype.UUID) (map[pgtype.UUID]ItemRights, error)
	// UsableSpeakerIDs returns the adopted speakers the user has effective
	// Use on through grants, ordered by ID.
	UsableSpeakerIDs(ctx context.Context, userID pgtype.UUID) ([]pgtype.UUID, error)
	// AdoptedSpeakerIDs returns every adopted speaker, ordered by ID.
	AdoptedSpeakerIDs(ctx context.Context) ([]pgtype.UUID, error)
	// SpeakersRights returns the user's grant-based rights on each listed
	// adopted speaker, in one query; IDs with no adopted speaker are absent.
	SpeakersRights(ctx context.Context, userID pgtype.UUID, speakerIDs []pgtype.UUID) (map[pgtype.UUID]ItemRights, error)
	// SpeakersInUnmanagedRooms returns, of the listed adopted speakers,
	// those in a room the user holds no Manage grant on, ordered by ID.
	SpeakersInUnmanagedRooms(ctx context.Context, userID pgtype.UUID, speakerIDs []pgtype.UUID) ([]pgtype.UUID, error)
	// SpeakerGroupRights returns the user's grant-based rights on a speaker
	// group, Exists false when there is none with the ID.
	SpeakerGroupRights(ctx context.Context, userID, groupID pgtype.UUID) (ItemRights, error)
	// SpeakerGroupsRights returns the user's grant-based rights on each
	// listed speaker group, in one query; IDs with no group are absent.
	SpeakerGroupsRights(ctx context.Context, userID pgtype.UUID, groupIDs []pgtype.UUID) (map[pgtype.UUID]ItemRights, error)
	// UsableRoomIDs returns the rooms the user has Use on through grants,
	// ordered by ID.
	UsableRoomIDs(ctx context.Context, userID pgtype.UUID) ([]pgtype.UUID, error)
	// AllRoomIDs returns every room, ordered by ID.
	AllRoomIDs(ctx context.Context) ([]pgtype.UUID, error)
	// UsableSpeakerGroupIDs returns the speaker groups the user has Use on
	// through grants, ordered by ID.
	UsableSpeakerGroupIDs(ctx context.Context, userID pgtype.UUID) ([]pgtype.UUID, error)
	// AllSpeakerGroupIDs returns every speaker group, ordered by ID.
	AllSpeakerGroupIDs(ctx context.Context) ([]pgtype.UUID, error)
	// HasTargetUse reports whether the user holds at least one Use grant
	// on any playback target (an adopted speaker, a room or a speaker
	// group): the library_browse rule for non-administrators.
	HasTargetUse(ctx context.Context, userID pgtype.UUID) (bool, error)
	// LibraryRights returns the user's rights on a library from grants and
	// publication, Exists false when there is none with the ID.
	LibraryRights(ctx context.Context, userID, libraryID pgtype.UUID) (ItemRights, error)
	// HasLibraryGrant reports whether the user holds at least one library
	// grant: the part of library_browse that D-176 adds.
	HasLibraryGrant(ctx context.Context, userID pgtype.UUID) (bool, error)
}

// QueriesRights is the RightsStore of the database (server/queries/rights.sql).
// Built on Queries.WithTx(tx), it reads inside that transaction.
type QueriesRights struct {
	Queries *db.Queries
}

// SpeakerRights implements RightsStore.
func (s QueriesRights) SpeakerRights(ctx context.Context, userID, speakerID pgtype.UUID) (ItemRights, error) {
	row, err := s.Queries.SpeakerRightsOfUser(ctx, db.SpeakerRightsOfUserParams{UserID: userID, SpeakerID: speakerID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ItemRights{}, nil
	}
	if err != nil {
		return ItemRights{}, err
	}
	return ItemRights{Exists: true, Use: row.CanUse || row.CanManage, Manage: row.CanManage}, nil
}

// RoomRights implements RightsStore.
func (s QueriesRights) RoomRights(ctx context.Context, userID, roomID pgtype.UUID) (ItemRights, error) {
	row, err := s.Queries.RoomRightsOfUser(ctx, db.RoomRightsOfUserParams{UserID: userID, RoomID: roomID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ItemRights{}, nil
	}
	if err != nil {
		return ItemRights{}, err
	}
	return ItemRights{Exists: true, Use: row.CanUse || row.CanManage, Manage: row.CanManage}, nil
}

// RoomsRights implements RightsStore.
func (s QueriesRights) RoomsRights(ctx context.Context, userID pgtype.UUID, roomIDs []pgtype.UUID) (map[pgtype.UUID]ItemRights, error) {
	rows, err := s.Queries.RoomsRightsOfUser(ctx, db.RoomsRightsOfUserParams{UserID: userID, RoomIds: roomIDs})
	if err != nil {
		return nil, err
	}
	out := make(map[pgtype.UUID]ItemRights, len(rows))
	for _, row := range rows {
		out[row.ID] = ItemRights{Exists: true, Use: row.CanUse || row.CanManage, Manage: row.CanManage}
	}
	return out, nil
}

// UsableSpeakerIDs implements RightsStore.
func (s QueriesRights) UsableSpeakerIDs(ctx context.Context, userID pgtype.UUID) ([]pgtype.UUID, error) {
	return s.Queries.UsableSpeakerIDsOfUser(ctx, userID)
}

// AdoptedSpeakerIDs implements RightsStore.
func (s QueriesRights) AdoptedSpeakerIDs(ctx context.Context) ([]pgtype.UUID, error) {
	return s.Queries.AdoptedSpeakerIDs(ctx)
}

// SpeakersRights implements RightsStore.
func (s QueriesRights) SpeakersRights(ctx context.Context, userID pgtype.UUID, speakerIDs []pgtype.UUID) (map[pgtype.UUID]ItemRights, error) {
	rows, err := s.Queries.SpeakersRightsOfUser(ctx, db.SpeakersRightsOfUserParams{UserID: userID, SpeakerIds: speakerIDs})
	if err != nil {
		return nil, err
	}
	out := make(map[pgtype.UUID]ItemRights, len(rows))
	for _, row := range rows {
		out[row.ID] = ItemRights{Exists: true, Use: row.CanUse || row.CanManage, Manage: row.CanManage}
	}
	return out, nil
}

// SpeakersInUnmanagedRooms implements RightsStore.
func (s QueriesRights) SpeakersInUnmanagedRooms(ctx context.Context, userID pgtype.UUID, speakerIDs []pgtype.UUID) ([]pgtype.UUID, error) {
	return s.Queries.SpeakersInRoomsNotManagedByUser(ctx, db.SpeakersInRoomsNotManagedByUserParams{UserID: userID, SpeakerIds: speakerIDs})
}

// SpeakerGroupRights implements RightsStore.
func (s QueriesRights) SpeakerGroupRights(ctx context.Context, userID, groupID pgtype.UUID) (ItemRights, error) {
	row, err := s.Queries.SpeakerGroupRightsOfUser(ctx, db.SpeakerGroupRightsOfUserParams{UserID: userID, GroupID: groupID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ItemRights{}, nil
	}
	if err != nil {
		return ItemRights{}, err
	}
	return ItemRights{Exists: true, Use: row.CanUse || row.CanManage, Manage: row.CanManage}, nil
}

// SpeakerGroupsRights implements RightsStore.
func (s QueriesRights) SpeakerGroupsRights(ctx context.Context, userID pgtype.UUID, groupIDs []pgtype.UUID) (map[pgtype.UUID]ItemRights, error) {
	rows, err := s.Queries.SpeakerGroupsRightsOfUser(ctx, db.SpeakerGroupsRightsOfUserParams{UserID: userID, GroupIds: groupIDs})
	if err != nil {
		return nil, err
	}
	out := make(map[pgtype.UUID]ItemRights, len(rows))
	for _, row := range rows {
		out[row.ID] = ItemRights{Exists: true, Use: row.CanUse || row.CanManage, Manage: row.CanManage}
	}
	return out, nil
}

// UsableRoomIDs implements RightsStore.
func (s QueriesRights) UsableRoomIDs(ctx context.Context, userID pgtype.UUID) ([]pgtype.UUID, error) {
	return s.Queries.UsableRoomIDsOfUser(ctx, userID)
}

// AllRoomIDs implements RightsStore.
func (s QueriesRights) AllRoomIDs(ctx context.Context) ([]pgtype.UUID, error) {
	return s.Queries.AllRoomIDs(ctx)
}

// UsableSpeakerGroupIDs implements RightsStore.
func (s QueriesRights) UsableSpeakerGroupIDs(ctx context.Context, userID pgtype.UUID) ([]pgtype.UUID, error) {
	return s.Queries.UsableSpeakerGroupIDsOfUser(ctx, userID)
}

// AllSpeakerGroupIDs implements RightsStore.
func (s QueriesRights) AllSpeakerGroupIDs(ctx context.Context) ([]pgtype.UUID, error) {
	return s.Queries.AllSpeakerGroupIDs(ctx)
}

// HasTargetUse implements RightsStore.
func (s QueriesRights) HasTargetUse(ctx context.Context, userID pgtype.UUID) (bool, error) {
	return s.Queries.UserHasTargetUse(ctx, userID)
}

// LibraryRights implements RightsStore.
func (s QueriesRights) LibraryRights(ctx context.Context, userID, libraryID pgtype.UUID) (ItemRights, error) {
	row, err := s.Queries.LibraryRightsOfUser(ctx, db.LibraryRightsOfUserParams{UserID: userID, LibraryID: libraryID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ItemRights{}, nil
	}
	if err != nil {
		return ItemRights{}, err
	}
	return ItemRights{Exists: true, Use: row.CanUse || row.CanManage, Manage: row.CanManage}, nil
}

// HasLibraryGrant implements RightsStore.
func (s QueriesRights) HasLibraryGrant(ctx context.Context, userID pgtype.UUID) (bool, error) {
	return s.Queries.UserHasLibraryGrant(ctx, userID)
}

// Rights evaluates a caller's effective rights. Handlers use
// RightsOn(s.queries), or RightsOn(s.queries.WithTx(tx)) to check inside
// the transaction that acts on the result. A nil Store knows no items.
type Rights struct {
	Store RightsStore
}

// RightsOn returns the evaluator on the given queries.
func RightsOn(q *db.Queries) Rights {
	return Rights{Store: QueriesRights{Queries: q}}
}

// Speaker returns the caller's effective rights on a speaker.
func (r Rights) Speaker(ctx context.Context, c Caller, speakerID pgtype.UUID) (ItemRights, error) {
	if r.Store == nil {
		return ItemRights{}, nil
	}
	ir, err := r.Store.SpeakerRights(ctx, c.UserID, speakerID)
	return withAdmin(ir, c), err
}

// Room returns the caller's effective rights on a room.
func (r Rights) Room(ctx context.Context, c Caller, roomID pgtype.UUID) (ItemRights, error) {
	if r.Store == nil {
		return ItemRights{}, nil
	}
	ir, err := r.Store.RoomRights(ctx, c.UserID, roomID)
	return withAdmin(ir, c), err
}

// CanUseSpeaker reports whether the caller has effective Use on the speaker
// (rule use:speaker). False also when no adopted speaker has the ID.
func (r Rights) CanUseSpeaker(ctx context.Context, c Caller, speakerID pgtype.UUID) (bool, error) {
	ir, err := r.Speaker(ctx, c, speakerID)
	return ir.Use, err
}

// CanManageSpeaker reports whether the caller has Manage on the speaker
// (rule manage:speaker). A caller with Use but not Manage gets 403
// forbidden, one without Use 404 not_found (FR-PERM-004); use Speaker to
// tell them apart.
func (r Rights) CanManageSpeaker(ctx context.Context, c Caller, speakerID pgtype.UUID) (bool, error) {
	ir, err := r.Speaker(ctx, c, speakerID)
	return ir.Manage, err
}

// CanManageRoom reports whether the caller has Manage on the room (rule
// manage:room, for example in updateSpeaker's custom rule). False also when
// no room has the ID; use Room to tell an unknown room from a hidden one.
func (r Rights) CanManageRoom(ctx context.Context, c Caller, roomID pgtype.UUID) (bool, error) {
	ir, err := r.Room(ctx, c, roomID)
	return ir.Manage, err
}

// VisibleSpeakerIDs returns the adopted speakers the caller may see
// (listSpeakers, FR-PERM-004): every adopted speaker for an administrator,
// otherwise those within the caller's effective Use, each once, ordered by
// ID.
func (r Rights) VisibleSpeakerIDs(ctx context.Context, c Caller) ([]pgtype.UUID, error) {
	if r.Store == nil {
		return []pgtype.UUID{}, nil
	}
	if c.IsAdmin {
		return r.Store.AdoptedSpeakerIDs(ctx)
	}
	return r.Store.UsableSpeakerIDs(ctx, c.UserID)
}

// SpeakerGroup returns the caller's effective rights on a speaker group.
func (r Rights) SpeakerGroup(ctx context.Context, c Caller, groupID pgtype.UUID) (ItemRights, error) {
	if r.Store == nil {
		return ItemRights{}, nil
	}
	ir, err := r.Store.SpeakerGroupRights(ctx, c.UserID, groupID)
	return withAdmin(ir, c), err
}

// CanUseRoom reports whether the caller has Use on the room (rule
// use:room). False also when no room has the ID.
func (r Rights) CanUseRoom(ctx context.Context, c Caller, roomID pgtype.UUID) (bool, error) {
	ir, err := r.Room(ctx, c, roomID)
	return ir.Use, err
}

// CanUseSpeakerGroup reports whether the caller has Use on the speaker
// group (rule use:speakerGroup). False also when no group has the ID.
func (r Rights) CanUseSpeakerGroup(ctx context.Context, c Caller, groupID pgtype.UUID) (bool, error) {
	ir, err := r.SpeakerGroup(ctx, c, groupID)
	return ir.Use, err
}

// CanManageSpeakerGroup reports whether the caller has Manage on the
// speaker group (rule manage:speakerGroup). False also when no group has
// the ID; use SpeakerGroup to tell 403 from 404 (FR-PERM-004).
func (r Rights) CanManageSpeakerGroup(ctx context.Context, c Caller, groupID pgtype.UUID) (bool, error) {
	ir, err := r.SpeakerGroup(ctx, c, groupID)
	return ir.Manage, err
}

// Speakers returns the caller's effective rights on each listed speaker in
// one query, with an entry for every listed ID (ItemRights{} for one that
// is not an adopted speaker), so a custom rule can tell an unknown ID, a
// hidden one and one with Use only apart.
func (r Rights) Speakers(ctx context.Context, c Caller, speakerIDs []pgtype.UUID) (map[pgtype.UUID]ItemRights, error) {
	return r.each(ctx, c, speakerIDs, RightsStore.SpeakersRights)
}

// SpeakersNotManaged returns the listed speakers the caller has no Manage
// on, each once, in the order first listed: the rule "manage:speaker on
// every listed speaker" passes when it is empty. IDs with no adopted
// speaker count as not managed.
func (r Rights) SpeakersNotManaged(ctx context.Context, c Caller, speakerIDs []pgtype.UUID) ([]pgtype.UUID, error) {
	rights, err := r.Speakers(ctx, c, speakerIDs)
	if err != nil {
		return nil, err
	}
	return notManaged(uniqueIDs(speakerIDs), rights), nil
}

// SpeakersInUnmanageableRooms returns the listed adopted speakers whose
// current room the caller has no Manage on, ordered by ID: the rule
// "manage:room on each speaker's current room" passes when it is empty.
// Speakers without a room pass, and so does every speaker for an
// administrator; IDs with no adopted speaker are not returned (check them
// with Speakers).
func (r Rights) SpeakersInUnmanageableRooms(ctx context.Context, c Caller, speakerIDs []pgtype.UUID) ([]pgtype.UUID, error) {
	ids := uniqueIDs(speakerIDs)
	if r.Store == nil || c.IsAdmin || len(ids) == 0 {
		return []pgtype.UUID{}, nil
	}
	return r.Store.SpeakersInUnmanagedRooms(ctx, c.UserID, ids)
}

// Rooms returns the caller's effective rights on each listed room in one
// query, with an entry for every listed ID (ItemRights{} for one that is not
// a room): Room for many rooms (listRooms, listSpeakers).
func (r Rights) Rooms(ctx context.Context, c Caller, roomIDs []pgtype.UUID) (map[pgtype.UUID]ItemRights, error) {
	return r.each(ctx, c, roomIDs, RightsStore.RoomsRights)
}

// SpeakerGroups returns the caller's effective rights on each listed speaker
// group in one query, with an entry for every listed ID (ItemRights{} for one
// that is not a speaker group): SpeakerGroup for many groups
// (listSpeakerGroups).
func (r Rights) SpeakerGroups(ctx context.Context, c Caller, groupIDs []pgtype.UUID) (map[pgtype.UUID]ItemRights, error) {
	return r.each(ctx, c, groupIDs, RightsStore.SpeakerGroupsRights)
}

// each reads the caller's effective rights on every listed item with one call
// of read (none without IDs), with an entry for every listed ID.
func (r Rights) each(ctx context.Context, c Caller, itemIDs []pgtype.UUID,
	read func(RightsStore, context.Context, pgtype.UUID, []pgtype.UUID) (map[pgtype.UUID]ItemRights, error)) (map[pgtype.UUID]ItemRights, error) {
	ids := uniqueIDs(itemIDs)
	out := make(map[pgtype.UUID]ItemRights, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	found := map[pgtype.UUID]ItemRights{}
	if r.Store != nil {
		var err error
		if found, err = read(r.Store, ctx, c.UserID, ids); err != nil {
			return nil, err
		}
	}
	for _, id := range ids {
		out[id] = withAdmin(found[id], c)
	}
	return out, nil
}

// VisibleRoomIDs returns the rooms the caller may see (listRooms,
// FR-PERM-004): every room for an administrator, otherwise those with a
// room grant, each once, ordered by ID.
func (r Rights) VisibleRoomIDs(ctx context.Context, c Caller) ([]pgtype.UUID, error) {
	if r.Store == nil {
		return []pgtype.UUID{}, nil
	}
	if c.IsAdmin {
		return r.Store.AllRoomIDs(ctx)
	}
	return r.Store.UsableRoomIDs(ctx, c.UserID)
}

// VisibleSpeakerGroupIDs returns the speaker groups the caller may see
// (listSpeakerGroups, FR-PERM-004, FR-GRP-006): every group for an
// administrator, otherwise those with a speaker-group grant, each once,
// ordered by ID.
func (r Rights) VisibleSpeakerGroupIDs(ctx context.Context, c Caller) ([]pgtype.UUID, error) {
	if r.Store == nil {
		return []pgtype.UUID{}, nil
	}
	if c.IsAdmin {
		return r.Store.AllSpeakerGroupIDs(ctx)
	}
	return r.Store.UsableSpeakerGroupIDs(ctx, c.UserID)
}

// uniqueIDs returns the IDs without repeats, in the order first listed.
func uniqueIDs(ids []pgtype.UUID) []pgtype.UUID {
	seen := make(map[pgtype.UUID]struct{}, len(ids))
	out := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// notManaged returns the IDs whose rights lack Manage (a missing entry
// counts as no rights), in the given order.
func notManaged(ids []pgtype.UUID, rights map[pgtype.UUID]ItemRights) []pgtype.UUID {
	out := []pgtype.UUID{}
	for _, id := range ids {
		if !rights[id].Manage {
			out = append(out, id)
		}
	}
	return out
}

// withAdmin gives an administrator both rights on an existing item.
func withAdmin(ir ItemRights, c Caller) ItemRights {
	if c.IsAdmin && ir.Exists {
		ir.Use, ir.Manage = true, true
	}
	return ir
}

// CanBrowseLibraries evaluates library_browse (FR-AUDIO-013, D-075, D-176):
// an administrator, a user with at least one current Use grant on any
// playback target, or a user with at least one grant on an enabled library
// (a grant on a disabled one does not count, FEAT-021). It reads the
// grants anew on every call; nothing is cached across requests, so a reader
// who loses the last grant is refused on the next request.
func (r Rights) CanBrowseLibraries(ctx context.Context, c Caller) (bool, error) {
	if c.IsAdmin {
		return true, nil
	}
	if r.Store == nil {
		return false, nil
	}
	ok, err := r.Store.HasTargetUse(ctx, c.UserID)
	if err != nil || ok {
		return ok, err
	}
	return r.Store.HasLibraryGrant(ctx, c.UserID)
}

// Library returns the caller's effective rights on a library (rules
// use:library and manage:library, Library.rights; D-176): an administrator
// holds both on every existing library; otherwise Use from a library grant
// or from publication (published, Use on a playback target), and Manage
// from a grant with Manage, both only while the library is enabled.
func (r Rights) Library(ctx context.Context, c Caller, libraryID pgtype.UUID) (ItemRights, error) {
	if r.Store == nil {
		return ItemRights{}, nil
	}
	ir, err := r.Store.LibraryRights(ctx, c.UserID, libraryID)
	return withAdmin(ir, c), err
}

// RightsAudience is the audience of a `rights` event about one user (its
// resourceId): that user and administrators, who may read any user's
// rights (getUserRights, self_or_admin). A grant change of a user group is
// one event per member (RightsAffectedUsers). userGroup events go to
// events.Administrators.
func RightsAudience(userID uuid.UUID) events.Audience {
	return events.SelfOrAdmin(userID)
}

// RightsAffectedUsers returns the members of a user group, ordered by ID:
// the users whose rights a change of the group's grants or membership
// changes, each to get a `rights` event. Read it in the change's
// transaction (before removing members, so they are included).
func RightsAffectedUsers(ctx context.Context, q *db.Queries, userGroupID pgtype.UUID) ([]uuid.UUID, error) {
	return toUUIDs(q.UserGroupMemberIDs(ctx, userGroupID))
}

// toUUIDs converts database IDs to uuid.UUID, passing an error through.
func toUUIDs(ids []pgtype.UUID, err error) ([]uuid.UUID, error) {
	if err != nil {
		return nil, err
	}
	return store.UUIDs(ids), nil
}
