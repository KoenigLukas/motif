package httpapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("listSpeakerOutputs", "selectSpeakerOutput")
}

// Audio outputs of a speaker (FR-PLAY-008, IR-PLAY-001, IR-PLAY-002,
// NFR-PLAY-002, FR-SEC-002). Both operations ask the node through the Node
// API caller (package nodes); the database is not held during the node call.

func (e apiError) VisitListSpeakerOutputsResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitSelectSpeakerOutputResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitListSpeakerOutputsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitSelectSpeakerOutputResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// speakerError is an error answer that names the speaker in
// details.speakerIds (speaker_offline, node_refused, node_timeout).
type speakerError struct {
	code    errcode.Code
	msg     string
	speaker pgtype.UUID
}

func (e speakerError) write(w http.ResponseWriter) error {
	ids := []common.Id{openapi_types.UUID(e.speaker.Bytes)}
	writeErrorDetails(w, e.code, e.msg, &common.ErrorDetails{SpeakerIds: &ids})
	return nil
}

func (e speakerError) VisitListSpeakerOutputsResponse(w http.ResponseWriter) error { return e.write(w) }
func (e speakerError) VisitSelectSpeakerOutputResponse(w http.ResponseWriter) error {
	return e.write(w)
}

var (
	errSpeakerNotIdle = apiError{code: errcode.SpeakerNotIdle, msg: "The speaker's output can only be changed while it is idle. Stop its session first."}
	errOutputUnknown  = apiError{code: errcode.OutputUnknown, msg: "The speaker does not offer this output."}
)

// ProblemInvalidFormat is a string that does not match the schema's pattern
// (selectSpeakerOutput /outputId).
const ProblemInvalidFormat = "invalid_format"

// speakerTarget reads where the speaker's node is called. ok is false with
// the answer to return: 404 for no adopted speaker, or a store failure.
func (s *appServer) speakerTarget(ctx context.Context, op string, id pgtype.UUID) (nodes.Target, apiError, bool) {
	r, err := s.queries.GetSpeakerNodeTarget(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nodes.Target{}, errNotFound, false
	} else if err != nil {
		return nodes.Target{}, s.storeFailure(ctx, op, err), false
	}
	return nodes.Target{SpeakerID: store.UUIDOf(r.ID), Address: r.Address, Port: int(r.NodeApiPort), Identity: r.NodeIdentity}, apiError{}, true
}

// outputsAnswer is an answer of both output operations.
type outputsAnswer interface {
	appapi.ListSpeakerOutputsResponseObject
	appapi.SelectSpeakerOutputResponseObject
}

// nodeFailure maps a failed node call of operation op to the App API answer
// (IR-PLAY-001, NFR-PLAY-002): a timeout is 504 node_timeout; on
// selectSpeakerOutput only, the node's output_unknown and speaker_not_idle
// (the codes selectNodeOutput documents) keep their code; every other
// failure (unreachable, wrong key, contract violation including an error
// body in a 2xx, other node errors) is 502 node_refused, with the node's code
// in the message when it sent one. The cause is logged. A failed call does
// not change the online state (FR-DISC-004).
func (s *appServer) nodeFailure(ctx context.Context, op string, speaker pgtype.UUID, err error) outputsAnswer {
	selecting := op == "selectSpeakerOutput"
	ce := s.logNodeFailure(ctx, op, store.UUIDOf(speaker), err)
	switch {
	case ce.Kind == nodes.FailTimeout:
		return speakerError{code: errcode.NodeTimeout, msg: "The speaker did not answer in time.", speaker: speaker}
	case selecting && ce.Kind == nodes.FailNodeError && ce.Code == string(errcode.OutputUnknown):
		return errOutputUnknown
	case selecting && ce.Kind == nodes.FailNodeError && ce.Code == string(errcode.SpeakerNotIdle):
		return errSpeakerNotIdle
	case ce.Kind == nodes.FailNodeError:
		return speakerError{code: errcode.NodeRefused, msg: "The speaker refused the call" + nodeCode(ce.Code) + ".", speaker: speaker}
	case ce.Kind == nodes.FailContractViolation:
		return speakerError{code: errcode.NodeRefused, msg: "The speaker gave an answer the Node API does not define" + nodeCode(ce.Code) + ".", speaker: speaker}
	case ce.Kind == nodes.FailWrongKey:
		return speakerError{code: errcode.NodeRefused, msg: "The speaker presented a key other than its identity.", speaker: speaker}
	}
	return speakerError{code: errcode.NodeRefused, msg: "The speaker could not be reached at its recorded address.", speaker: speaker}
}

// nodeCodePattern is the form of a catalogue code; anything else the node
// sends is left out of the message.
var nodeCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// nodeCode is the node's error code for a message: " (code: <code>)", or ""
// without a well-formed code.
func nodeCode(code string) string {
	if !nodeCodePattern.MatchString(code) {
		return ""
	}
	return " (code: " + code + ")"
}

// toSpeakerOutputs is the SpeakerOutputs answer of the node's outputs.
func toSpeakerOutputs(o nodes.Outputs) appapi.SpeakerOutputs {
	out := appapi.SpeakerOutputs{Outputs: make([]struct {
		Id    appapi.OutputId `json:"id"` //nolint:revive // the generated field name
		Label string          `json:"label"`
	}, len(o.Items))}
	for i, it := range o.Items {
		out.Outputs[i].Id, out.Outputs[i].Label = it.ID, it.Label
	}
	if o.Selected != nil {
		sel := *o.Selected
		out.SelectedOutputId = &sel
	}
	return out
}

// ListSpeakerOutputs asks the speaker's node for its outputs
// (listSpeakerOutputs; FR-PLAY-008, IR-PLAY-001, NFR-PLAY-002). The router
// has applied use:speaker. An offline speaker is 409 speaker_offline without
// a call; node failures map as nodeFailure says.
func (s *appServer) ListSpeakerOutputs(ctx context.Context, req appapi.ListSpeakerOutputsRequestObject) (appapi.ListSpeakerOutputsResponseObject, error) {
	const op = "listSpeakerOutputs"
	c, ok := CallerFrom(ctx)
	if !ok || s.queries == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	ir, err := RightsOn(s.queries).Speaker(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if !ir.Use {
		return errNotFound, nil
	}
	t, answer, ok := s.speakerTarget(dctx, op, id)
	if !ok {
		return answer, nil
	}
	cancel()
	if !s.liveness.Online(t.SpeakerID) {
		return speakerError{code: errcode.SpeakerOffline, msg: "The speaker is offline.", speaker: id}, nil
	}
	o, err := s.nodeCaller.ListOutputs(ctx, t)
	if err != nil {
		return s.nodeFailure(ctx, op, id, err), nil
	}
	return jsonOK{body: toSpeakerOutputs(o)}, nil
}

// SelectSpeakerOutput selects a speaker's output (selectSpeakerOutput;
// FR-PLAY-008, IR-PLAY-001, NFR-PLAY-002):
//
//  1. no adopted speaker, or no Use: 404; Use without Manage: 403;
//  2. an outputId outside the OutputId format: 400 validation_failed;
//  3. the speaker in a playback session (any member, origin or capture
//     row): 409 speaker_not_idle, without a call;
//  4. offline: 409 speaker_offline, without a call;
//  5. selectNodeOutput; the node's 400 output_unknown and 409
//     speaker_not_idle keep their code, other failures map as nodeFailure;
//     a 2xx that does not show the requested output as selected is a
//     contract violation (502 node_refused) and stores nothing;
//  6. the selection the node confirmed is stored in output_method, and
//     after the commit the speaker's audience gets speaker changed.
//
// A refused request changes nothing.
func (s *appServer) SelectSpeakerOutput(ctx context.Context, req appapi.SelectSpeakerOutputRequestObject) (appapi.SelectSpeakerOutputResponseObject, error) {
	const op = "selectSpeakerOutput"
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	ir, err := RightsOn(s.queries).Speaker(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	switch {
	case !ir.Use:
		return errNotFound, nil
	case !ir.Manage:
		return apiError{code: errcode.Forbidden, msg: "Selecting the output needs the right to manage the speaker."}, nil
	}
	t, answer, ok := s.speakerTarget(dctx, op, id)
	if !ok {
		return answer, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body needs outputId.", FieldProblem{Field: "/outputId", Problem: ProblemRequired}), nil
	}
	outputID := req.Body.OutputId
	if !nodes.ValidOutputID(outputID) {
		return fieldErrors(errcode.ValidationFailed, "The output ID has an invalid format.", FieldProblem{Field: "/outputId", Problem: ProblemInvalidFormat}), nil
	}
	busy, err := s.queries.SpeakerInLiveSession(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if busy {
		return errSpeakerNotIdle, nil
	}
	cancel()
	if !s.liveness.Online(t.SpeakerID) {
		return speakerError{code: errcode.SpeakerOffline, msg: "The speaker is offline.", speaker: id}, nil
	}

	o, err := s.nodeCaller.SelectOutput(ctx, t, outputID)
	if err != nil {
		return s.nodeFailure(ctx, op, id, err), nil
	}

	sctx, scancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer scancel()
	tx, err := s.pool.Begin(sctx)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	defer store.RollbackLive(tx, sctx)
	q := s.queries.WithTx(tx)
	n, err := q.SetSpeakerOutputMethod(sctx, db.SetSpeakerOutputMethodParams{ID: id, OutputMethod: o.Selected, Now: s.now()})
	switch {
	case err != nil:
		return s.storeFailure(ctx, op, err), nil
	case n == 0:
		return errNotFound, nil // removed during the node call
	}
	aud, err := audience.Speaker(sctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	if err := tx.Commit(sctx); err != nil {
		return s.storeFailure(ctx, op, err), nil
	}
	s.publish(ctx, events.Changed(events.ResourceSpeaker, store.UUIDOf(id)), aud)
	return jsonOK{body: toSpeakerOutputs(o)}, nil
}
