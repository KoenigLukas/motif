package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("listSpeakerGroups", "createSpeakerGroup", "getSpeakerGroup", "updateSpeakerGroup", "deleteSpeakerGroup")
}

// Speaker groups (FR-GRP-001..006, DR-GRP-001, IR-GRP-001, IR-GRP-002,
// NFR-GRP-001, FR-PERM-004).

func (e apiError) VisitListSpeakerGroupsResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitCreateSpeakerGroupResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitGetSpeakerGroupResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e apiError) VisitUpdateSpeakerGroupResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitDeleteSpeakerGroupResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitListSpeakerGroupsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitGetSpeakerGroupResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitUpdateSpeakerGroupResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitDeleteSpeakerGroupResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

const (
	// ProblemUnknownSpeaker means no adopted speaker the caller can see has
	// the ID (field /speakerIds/<n>, /addSpeakerIds/<n> or
	// /removeSpeakerIds/<n>). A speaker the caller has no Use on answers the
	// same, so the answer does not disclose it (FR-PERM-004).
	ProblemUnknownSpeaker = "unknown_speaker"
	// ProblemInBothLists means a speaker is in addSpeakerIds and
	// removeSpeakerIds (IR-GRP-001).
	ProblemInBothLists = "in_both_lists"
)

var (
	errGroupNameTaken = apiError{code: errcode.NameTaken, msg: "Another speaker group already has this name."}
	errGroupForbidden = apiError{code: errcode.Forbidden, msg: "This needs the right to manage the speaker group and every speaker added to or removed from it."}
)

// groupPlaying is the 409 target_playing answer of updateSpeakerGroup,
// naming the session (FR-GRP-004, details.sessionId). The caller manages the
// group, so has Use on the session's origin.
type groupPlaying struct{ session pgtype.UUID }

func (g groupPlaying) VisitUpdateSpeakerGroupResponse(w http.ResponseWriter) error {
	id := openapi_types.UUID(g.session.Bytes)
	writeErrorDetails(w, errcode.TargetPlaying, "A session is playing on this speaker group; its members cannot change meanwhile.",
		&common.ErrorDetails{SessionId: &id})
	return nil
}

// storedGroup is the stored part of a SpeakerGroup answer.
type storedGroup struct {
	ID          pgtype.UUID
	Name        string
	Description *string
	Symbol      *string
}

// storedGroupOf is the stored part of a SpeakerGroup answer read by
// GetSpeakerGroup.
func storedGroupOf(r db.GetSpeakerGroupRow) storedGroup {
	return storedGroup{ID: r.ID, Name: r.Name, Description: r.Description, Symbol: r.Symbol}
}

// buildGroups maps stored groups to SpeakerGroup answers for the caller, in
// the order given: the complete member list (adopted speakers, by name), the
// caller's rights, playback idle until sessions exist (A5).
func (s *appServer) buildGroups(ctx context.Context, q *db.Queries, c Caller, rows []storedGroup) ([]appapi.SpeakerGroup, error) {
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	ms, err := q.ListSpeakerGroupMembers(ctx, ids)
	if err != nil {
		return nil, err
	}
	members := map[pgtype.UUID][]appapi.SpeakerRef{}
	memberIDs := map[pgtype.UUID][]pgtype.UUID{}
	var allMembers []pgtype.UUID
	for _, m := range ms {
		members[m.GroupID] = append(members[m.GroupID], appapi.SpeakerRef{
			Id: openapi_types.UUID(m.ID.Bytes), Name: m.Name, Online: s.liveness.Online(store.UUIDOf(m.ID)),
		})
		memberIDs[m.GroupID] = append(memberIDs[m.GroupID], m.ID)
		allMembers = append(allMembers, m.ID)
	}
	pv, err := loadPlayback(ctx, q, c, allMembers)
	if err != nil {
		return nil, err
	}
	var rights map[pgtype.UUID]ItemRights
	if !c.IsAdmin {
		if rights, err = RightsOn(q).SpeakerGroups(ctx, c, ids); err != nil {
			return nil, err
		}
	}
	out := make([]appapi.SpeakerGroup, 0, len(rows))
	for _, r := range rows {
		ir := ItemRights{Exists: true, Use: true, Manage: c.IsAdmin}
		if !c.IsAdmin {
			ir = rights[r.ID]
		}
		m := members[r.ID]
		if m == nil {
			m = []appapi.SpeakerRef{}
		}
		own := appapi.Target{Kind: appapi.TargetKindSpeakerGroup, Id: openapi_types.UUID(r.ID.Bytes)}
		pb, err := pv.summary(memberIDs[r.ID], &own, false)
		if err != nil {
			return nil, err
		}
		out = append(out, appapi.SpeakerGroup{
			Id: openapi_types.UUID(r.ID.Bytes), Name: r.Name, Description: r.Description, Members: m,
			Symbol:   entitySymbol(r.Symbol),
			Playback: pb,
			Rights:   appapi.CallerRights{Use: ir.Use, Manage: ir.Manage},
		})
	}
	return out, nil
}

// ListSpeakerGroups lists the groups the caller may use, ordered by name
// (listSpeakerGroups; FR-GRP-006, FR-PERM-004): all for an administrator,
// otherwise those with a speaker-group grant.
func (s *appServer) ListSpeakerGroups(ctx context.Context, _ appapi.ListSpeakerGroupsRequestObject) (appapi.ListSpeakerGroupsResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	ids, err := RightsOn(s.queries).VisibleSpeakerGroupIDs(dctx, c)
	if err != nil {
		return s.storeFailure(ctx, "listSpeakerGroups", err), nil
	}
	rows, err := s.queries.ListSpeakerGroupsByID(dctx, ids)
	if err != nil {
		return s.storeFailure(ctx, "listSpeakerGroups", err), nil
	}
	stored := make([]storedGroup, len(rows))
	for i, r := range rows {
		stored[i] = storedGroup{ID: r.ID, Name: r.Name, Description: r.Description, Symbol: r.Symbol}
	}
	items, err := s.buildGroups(dctx, s.queries, c, stored)
	if err != nil {
		return s.storeFailure(ctx, "listSpeakerGroups", err), nil
	}
	return jsonOK{body: appapi.ListSpeakerGroups200JSONResponse{Items: items}}, nil
}

// GetSpeakerGroup reads one group with its complete member list
// (getSpeakerGroup; FR-GRP-006, IR-GRP-001). The router applies
// use:speakerGroup; the handler checks again, so a missing or hidden group
// is 404 whatever the router does (FR-PERM-004).
func (s *appServer) GetSpeakerGroup(ctx context.Context, req appapi.GetSpeakerGroupRequestObject) (appapi.GetSpeakerGroupResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.SpeakerGroupId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	g, found, err := s.readableGroup(dctx, s.queries, c, id)
	if err != nil {
		return s.storeFailure(ctx, "getSpeakerGroup", err), nil
	}
	if !found {
		return errNotFound, nil
	}
	v, err := s.buildGroups(dctx, s.queries, c, []storedGroup{g})
	if err != nil {
		return s.storeFailure(ctx, "getSpeakerGroup", err), nil
	}
	return jsonOK{body: v[0]}, nil
}

// readableGroup reads a group the caller has Use on; found is false for a
// missing group and for one the caller cannot use.
func (s *appServer) readableGroup(ctx context.Context, q *db.Queries, c Caller, id pgtype.UUID) (storedGroup, bool, error) {
	ir, err := RightsOn(q).SpeakerGroup(ctx, c, id)
	if err != nil || !ir.Use {
		return storedGroup{}, false, err
	}
	r, err := q.GetSpeakerGroup(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedGroup{}, false, nil
	} else if err != nil {
		return storedGroup{}, false, err
	}
	return storedGroupOf(r), true, nil
}

// pgIDs reads the speaker IDs of a body member: the first of each ID with
// its index in the body array (for JSON pointers), and one ProblemDuplicate
// per repeat at its own index (the schema has uniqueItems, IR-GRP-001).
func pgIDs(member string, ids *[]openapi_types.UUID) (namedIDs, []FieldProblem) {
	out := namedIDs{member: member}
	if ids == nil {
		return out, nil
	}
	var problems []FieldProblem
	seen := map[pgtype.UUID]bool{}
	for i, raw := range *ids {
		id := pgtype.UUID{Bytes: raw, Valid: true}
		if seen[id] {
			problems = append(problems, FieldProblem{Field: fmt.Sprintf("/%s/%d", member, i), Problem: ProblemDuplicate})
			continue
		}
		seen[id] = true
		out.ids = append(out.ids, id)
		out.idx = append(out.idx, i)
	}
	return out, problems
}

// groupFieldProblems checks a trimmed name (when set) and a description
// against DR-GRP-001.
func groupFieldProblems(name *string, description *string) []FieldProblem {
	var problems []FieldProblem
	if name != nil {
		problems = append(problems, validateName(*name)...)
	}
	if description != nil {
		problems = append(problems, validateDescription(*description)...)
	}
	return problems
}

// checkMemberSpeakers applies the speaker side of the custom rules to the
// speakers a request names (listed under member, the body member name):
// one that is no adopted speaker, or none the caller has Use on, is 400
// validation_failed (the same answer for both, FR-PERM-004); one with Use
// but without Manage is 403 forbidden. It returns nil when all pass.
func checkMemberSpeakers(ctx context.Context, q *db.Queries, c Caller, lists ...namedIDs) (*apiError, error) {
	var all []pgtype.UUID
	for _, l := range lists {
		all = append(all, l.ids...)
	}
	if len(all) > 0 {
		// Hold the named speakers until the commit, so none is removed
		// between this check and the membership insert.
		if _, err := q.LockAdoptedSpeakersShared(ctx, all); err != nil {
			return nil, err
		}
	}
	rights, err := RightsOn(q).Speakers(ctx, c, all)
	if err != nil {
		return nil, err
	}
	var problems []FieldProblem
	denied := false
	for _, l := range lists {
		for k, id := range l.ids {
			ir := rights[id]
			switch {
			case !ir.Exists || !ir.Use:
				problems = append(problems, FieldProblem{Field: fmt.Sprintf("/%s/%d", l.member, l.idx[k]), Problem: ProblemUnknownSpeaker})
			case !ir.Manage:
				denied = true
			}
		}
	}
	switch {
	case len(problems) > 0:
		e := fieldErrors(errcode.ValidationFailed, "A speaker ID does not name an adopted speaker.", problems...)
		return &e, nil
	case denied:
		e := errGroupForbidden
		return &e, nil
	}
	return nil, nil
}

type namedIDs struct {
	member string
	ids    []pgtype.UUID
	idx    []int // index of each ID in the body array
}

// speakerSnap is the audience of a speaker before a change that can move
// the Use of its holders (audience.Speaker).
type speakerSnap struct {
	id     pgtype.UUID
	before events.Audience
}

func snapSpeakers(ctx context.Context, q *db.Queries, ids []pgtype.UUID) ([]speakerSnap, error) {
	out := make([]speakerSnap, 0, len(ids))
	for _, id := range ids {
		a, err := audience.Speaker(ctx, q, id)
		if err != nil {
			return nil, err
		}
		out = append(out, speakerSnap{id: id, before: a})
	}
	return out, nil
}

type pendingEvent struct {
	ev  events.ChangeEvent
	aud events.Audience
}

// speakerEvents returns the speaker changed events of snapshotted speakers,
// each for the audiences before and after (read in the change's
// transaction), so users who lose Use re-read and get 404.
func speakerEvents(ctx context.Context, q *db.Queries, snaps []speakerSnap) ([]pendingEvent, error) {
	out := make([]pendingEvent, 0, len(snaps))
	for _, sn := range snaps {
		after, err := audience.Speaker(ctx, q, sn.id)
		if err != nil {
			return nil, err
		}
		out = append(out, pendingEvent{events.Changed(events.ResourceSpeaker, store.UUIDOf(sn.id)), events.AnyOf(sn.before, after)})
	}
	return out, nil
}

// CreateSpeakerGroup creates a group (createSpeakerGroup; FR-GRP-001,
// DR-GRP-001, NFR-GRP-001). The custom rule: an administrator, or a caller
// with Manage on every initial member and at least one member. One
// transaction; the order of checks is
//
//  1. field rules (name 1 to 100 characters after trimming, description at
//     most 1000): 400 validation_failed;
//  2. a standard caller without members: 403 forbidden;
//  3. a member that is no adopted speaker, or none the caller can use: 400
//     (/speakerIds/<n> unknown_speaker); one the caller cannot manage: 403
//     forbidden (administrators manage every adopted speaker);
//  4. a name taken (case-insensitively): 409 name_taken.
//
// A standard creator gets direct Use and Manage on the new group in the same
// transaction; an administrator needs no grant. After the commit the users
// with Use (the creator) and the administrators get speakerGroup changed.
func (s *appServer) CreateSpeakerGroup(ctx context.Context, req appapi.CreateSpeakerGroupRequestObject) (appapi.CreateSpeakerGroupResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request needs a body.", FieldProblem{Field: "", Problem: ProblemRequired}), nil
	}
	name := strings.TrimSpace(req.Body.Name)
	var desc *string
	if req.Body.Description != nil && *req.Body.Description != "" {
		desc = req.Body.Description
	}
	symbol, symbolProblems := validateSymbol(req.Body.Symbol)
	speakerList, dups := pgIDs("speakerIds", req.Body.SpeakerIds)
	if p := append(append(groupFieldProblems(&name, desc), symbolProblems...), dups...); len(p) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", p...), nil
	}
	speakers := speakerList.ids

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "createSpeakerGroup", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if !c.IsAdmin && len(speakers) == 0 {
		return errGroupForbidden, nil
	}
	if refusal, err := checkMemberSpeakers(dctx, q, c, speakerList); err != nil {
		return s.storeFailure(ctx, "createSpeakerGroup", err), nil
	} else if refusal != nil {
		return *refusal, nil
	}

	id, err := store.NewID()
	if err != nil {
		return s.storeFailure(ctx, "createSpeakerGroup", err), nil
	}
	err = q.InsertSpeakerGroup(dctx, db.InsertSpeakerGroupParams{ID: id, Name: name, Description: desc, Symbol: symbol, Now: s.now()})
	switch {
	case store.IsUniqueViolation(err, "speaker_groups_name_lower_key"):
		return errGroupNameTaken, nil
	case err != nil:
		return s.storeFailure(ctx, "createSpeakerGroup", err), nil
	}
	if len(speakers) > 0 {
		if n, err := q.AddSpeakerGroupMembers(dctx, db.AddSpeakerGroupMembersParams{GroupID: id, SpeakerIds: speakers}); err != nil {
			return s.storeFailure(ctx, "createSpeakerGroup", err), nil
		} else if int(n) != len(speakers) { // a speaker was removed since the check
			return fieldErrors(errcode.ValidationFailed, "A speaker ID does not name an adopted speaker.",
				FieldProblem{Field: "/speakerIds", Problem: ProblemUnknownSpeaker}), nil
		}
	}
	if !c.IsAdmin {
		if err := q.GrantSpeakerGroupToUser(dctx, db.GrantSpeakerGroupToUserParams{GroupID: id, UserID: c.UserID}); err != nil {
			return s.storeFailure(ctx, "createSpeakerGroup", err), nil
		}
	}
	aud, err := audience.SpeakerGroup(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, "createSpeakerGroup", err), nil
	}
	v, err := s.buildGroups(dctx, q, c, []storedGroup{{ID: id, Name: name, Description: desc, Symbol: symbol}})
	if err != nil {
		return s.storeFailure(ctx, "createSpeakerGroup", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "createSpeakerGroup", err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceSpeakerGroup, store.UUIDOf(id)), aud)
	loc := "/api/v1/speaker-groups/" + store.UUIDOf(id).String()
	return appapi.CreateSpeakerGroup201JSONResponse{Body: v[0], Headers: appapi.CreateSpeakerGroup201ResponseHeaders{Location: &loc}}, nil
}

// UpdateSpeakerGroup changes a group's name, description, symbol or membership
// (updateSpeakerGroup; FR-GRP-002, FR-GRP-004, FR-GRP-005, IR-GRP-001,
// IR-GRP-002, NFR-GRP-001). The custom rule is checked here, in one
// transaction on the locked group:
//
//  1. no group or no Use: 404; Use without Manage: 403 (FR-PERM-004);
//  2. field rules and a speaker in both lists: 400 validation_failed
//     (/removeSpeakerIds/<n> in_both_lists);
//  3. members to add or remove: as createSpeakerGroup (400 unknown_speaker,
//     403 without Manage on every one);
//  4. a membership change while a session targets the group: 409
//     target_playing naming the session. Sessions are created from A5 on;
//     the check already reads playback_sessions;
//  5. a name taken: 409 name_taken.
//
// The whole request applies or none of it. Omitted members stay;
// description null or "" clears it, a null symbol clears the choice (D-236). After the commit the group's users get
// speakerGroup changed, and the audiences before and after of every added or
// removed speaker get speaker changed (their holders gain or lose Use through
// the group, FR-PERM-007).
func (s *appServer) UpdateSpeakerGroup(ctx context.Context, req appapi.UpdateSpeakerGroupRequestObject) (appapi.UpdateSpeakerGroupResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body needs at least one member.", FieldProblem{Field: "", Problem: ProblemEmpty}), nil
	}
	body := req.Body
	id := pgtype.UUID{Bytes: req.SpeakerGroupId, Valid: true}

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	rt := RightsOn(q)

	if _, err := q.LockSpeakerGroup(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
	}
	ir, err := rt.SpeakerGroup(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
	}
	switch {
	case !ir.Use:
		return errNotFound, nil
	case !ir.Manage:
		return errGroupForbidden, nil
	}

	p := db.UpdateSpeakerGroupParams{ID: id, Now: s.now()}
	var problems []FieldProblem
	var namePtr, descPtr *string
	if bodyHas(ctx, "name") {
		p.SetName = true
		if body.Name == nil {
			problems = append(problems, FieldProblem{Field: "/name", Problem: ProblemRequired})
		} else {
			p.Name = strings.TrimSpace(*body.Name)
			namePtr = &p.Name
		}
	}
	if bodyHas(ctx, "description") {
		p.SetDescription = true
		if body.Description != nil && *body.Description != "" {
			p.Description = body.Description
			descPtr = body.Description
		}
	}
	problems = append(problems, groupFieldProblems(namePtr, descPtr)...)
	if bodyHas(ctx, "symbol") {
		var sp []FieldProblem
		p.SetSymbol = true
		p.Symbol, sp = validateSymbol(body.Symbol)
		problems = append(problems, sp...)
	}
	addList, addDups := pgIDs("addSpeakerIds", body.AddSpeakerIds)
	removeList, removeDups := pgIDs("removeSpeakerIds", body.RemoveSpeakerIds)
	problems = append(problems, addDups...)
	problems = append(problems, removeDups...)
	add, remove := addList.ids, removeList.ids
	adding := map[pgtype.UUID]bool{}
	for _, a := range add {
		adding[a] = true
	}
	for k, r := range remove {
		if adding[r] {
			problems = append(problems, FieldProblem{Field: fmt.Sprintf("/removeSpeakerIds/%d", removeList.idx[k]), Problem: ProblemInBothLists})
		}
	}
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
	}

	var snaps []speakerSnap
	if len(add)+len(remove) > 0 {
		if refusal, err := checkMemberSpeakers(dctx, q, c, addList, removeList); err != nil {
			return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
		} else if refusal != nil {
			return *refusal, nil
		}
		sess, err := q.SpeakerGroupActiveSession(dctx, id)
		switch {
		case err == nil:
			return groupPlaying{session: sess}, nil
		case !errors.Is(err, pgx.ErrNoRows):
			return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
		}
		if snaps, err = snapSpeakers(dctx, q, append(append([]pgtype.UUID{}, add...), remove...)); err != nil {
			return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
		}
	}

	if p.SetName || p.SetDescription || p.SetSymbol {
		if _, err := q.UpdateSpeakerGroup(dctx, p); err != nil {
			if store.IsUniqueViolation(err, "speaker_groups_name_lower_key") {
				return errGroupNameTaken, nil
			}
			return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
		}
	}
	if len(remove) > 0 {
		if _, err := q.RemoveSpeakerGroupMembers(dctx, db.RemoveSpeakerGroupMembersParams{GroupID: id, SpeakerIds: remove}); err != nil {
			return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
		}
	}
	if len(add) > 0 {
		if _, err := q.AddSpeakerGroupMembers(dctx, db.AddSpeakerGroupMembersParams{GroupID: id, SpeakerIds: add}); err != nil {
			return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
		}
	}
	g, err := q.GetSpeakerGroup(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
	}
	aud, err := audience.SpeakerGroup(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
	}
	pend, err := speakerEvents(dctx, q, snaps)
	if err != nil {
		return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
	}
	v, err := s.buildGroups(dctx, q, c, []storedGroup{storedGroupOf(g)})
	if err != nil {
		return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "updateSpeakerGroup", err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceSpeakerGroup, store.UUIDOf(id)), aud)
	for _, e := range pend {
		s.publish(ctx, e.ev, e.aud)
	}
	return jsonOK{body: v[0]}, nil
}

// DeleteSpeakerGroup deletes a group (deleteSpeakerGroup; FR-GRP-003,
// NFR-GRP-001). One transaction on the locked group: no group or no Use is
// 404, Use without Manage 403. Its memberships and grants cascade; the member
// speakers stay adopted. After the commit the group's former users get
// speakerGroup deleted and the audiences before and after of each former
// member get speaker changed (they lost Use through the group).
//
// A live session started from the group (its foreign key blocks the
// delete) is ended first (FR-GRP-003, FR-PLAY-003), as in DeleteRoom: roll
// back, endSession with no lock held, start over (at most removalAttempts
// times); stoppedSession carries its stop result, and a member that refuses
// cleanup keeps the session and the group: 502 node_refused naming it.
func (s *appServer) DeleteSpeakerGroup(ctx context.Context, req appapi.DeleteSpeakerGroupRequestObject) (appapi.DeleteSpeakerGroupResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.SpeakerGroupId, Valid: true}
	return removeWithRetry(ctx, s, "deleteSpeakerGroup", c, startedOn(appapi.Target{Kind: appapi.TargetKindSpeakerGroup, Id: req.SpeakerGroupId}), func(stopped *appapi.StopResult) (appapi.DeleteSpeakerGroupResponseObject, []pgtype.UUID, bool) {
		answer, sessions := s.deleteSpeakerGroupOnce(ctx, c, id, stopped)
		return answer, sessions, answer != nil
	}), nil
}

// deleteSpeakerGroupOnce is one pass of DeleteSpeakerGroup: an answer, or
// the sessions to end before the next pass.
func (s *appServer) deleteSpeakerGroupOnce(ctx context.Context, c Caller, id pgtype.UUID, stopped *appapi.StopResult) (appapi.DeleteSpeakerGroupResponseObject, []pgtype.UUID) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "deleteSpeakerGroup", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if _, err := q.LockSpeakerGroup(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "deleteSpeakerGroup", err), nil
	}
	ir, err := RightsOn(q).SpeakerGroup(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, "deleteSpeakerGroup", err), nil
	}
	switch {
	case !ir.Use:
		return errNotFound, nil
	case !ir.Manage:
		return errGroupForbidden, nil
	}
	if sessions, err := q.SessionsOfOrigin(dctx, db.SessionsOfOriginParams{GroupID: id}); err != nil {
		return s.storeFailure(ctx, "deleteSpeakerGroup", err), nil
	} else if len(sessions) > 0 {
		return nil, sessions
	}
	ms, err := q.ListSpeakerGroupMembers(dctx, []pgtype.UUID{id})
	if err != nil {
		return s.storeFailure(ctx, "deleteSpeakerGroup", err), nil
	}
	memberIDs := make([]pgtype.UUID, len(ms))
	for i, m := range ms {
		memberIDs[i] = m.ID
	}
	snaps, err := snapSpeakers(dctx, q, memberIDs)
	if err != nil {
		return s.storeFailure(ctx, "deleteSpeakerGroup", err), nil
	}
	aud, err := audience.SpeakerGroup(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, "deleteSpeakerGroup", err), nil
	}
	if n, err := q.DeleteSpeakerGroup(dctx, id); err != nil {
		return s.storeFailure(ctx, "deleteSpeakerGroup", err), nil
	} else if n == 0 {
		return errNotFound, nil
	}
	pend, err := speakerEvents(dctx, q, snaps)
	if err != nil {
		return s.storeFailure(ctx, "deleteSpeakerGroup", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "deleteSpeakerGroup", err), nil
	}
	s.publish(ctx, events.Deleted(events.ResourceSpeakerGroup, store.UUIDOf(id)), aud)
	for _, e := range pend {
		s.publish(ctx, e.ev, e.aud)
	}
	return jsonOK{body: appapi.RemovalResult{StoppedSession: stopped}}, nil
}
