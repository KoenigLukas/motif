package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implement(operations.Client, clientImplemented, []string{"registerNode", "requestPairingCode", "issueNodeCredential"})
}

// registerAttempts bounds the read-then-write loop of RegisterNode: the
// write finds the state changed only when a concurrent call inserted the
// identity, or the row was removed, adopted or rejected in between; the
// next read then sees the new state.
const registerAttempts = 3

// placeholderPrefix starts the placeholder name of a pending speaker
// (FR-DISC-001), followed by the first 8 hex digits of its node identity, so
// administrators can tell pending speakers apart and match them with node
// setup.
const placeholderPrefix = "New speaker "

// problemOutOfRange: a number outside the schema's minimum and maximum.
const problemOutOfRange = "out_of_range"

// Pairing codes (ADR 0015 point 4, client-api.yaml PairingCode): 40 random
// bits as 8 characters of Crockford's base32 alphabet in two groups of four,
// for example "7KQ2-M9XD". This grouped upper-case form is the canonical
// form: the stored speakers.pairing_code_hmac is pairingCodeHMAC of it, so
// the App API adoption normalizes an entered code to it (case, hyphen)
// before comparing.
const pairingCodeBytes = 5

var pairingCodeEncoding = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

// newPairingCode returns a new pairing code from rnd (crypto/rand.Reader when
// nil) in its canonical form.
func newPairingCode(rnd io.Reader) (string, error) {
	if rnd == nil {
		rnd = rand.Reader
	}
	b := make([]byte, pairingCodeBytes)
	if _, err := io.ReadFull(rnd, b); err != nil {
		return "", fmt.Errorf("%w: %w", auth.ErrRandom, err)
	}
	s := pairingCodeEncoding.EncodeToString(b)
	return s[:4] + "-" + s[4:], nil
}

// pairingCodeHMAC is the stored form of a pairing code in canonical form
// (ADR 0010): only this keyed hash is kept, bound to the speaker's row.
func pairingCodeHMAC(k *auth.KeyedHash, canonical string) []byte { return k.Sum(canonical) }

// placeholderName is the server-chosen name of a new pending speaker.
func placeholderName(identity string) string {
	const prefix = len("sha256:")
	if len(identity) < prefix+8 {
		return placeholderPrefix + identity
	}
	return placeholderPrefix + identity[prefix:prefix+8]
}

// heartbeatSeconds is nodes.heartbeat_interval in whole seconds, within the
// contract's HeartbeatInterval bounds (1 to 60).
func (s *clientServer) heartbeatSeconds() int {
	return min(max(int(s.nodes.HeartbeatInterval.Std()/time.Second), clientapi.RuleHeartbeatIntervalMinimum), clientapi.RuleHeartbeatIntervalMaximum)
}

// RegisterNode registers the node identity from the TLS handshake, or reads
// its state (registerNode; FR-DISC-001, FR-DISC-003, DR-DISC-001,
// IR-DISC-001, NFR-DISC-004, NFR-SEC-001):
//
//   - unknown identity: a new pending speaker with a placeholder name, the
//     TCP peer address and the body's nodeApiPort, unless the pending
//     speakers fill nodes.pending_max (registerNew: 429 rate_limited with
//     Retry-After); concurrent first calls insert one row (INSERT … ON
//     CONFLICT). A pendingSpeaker change event goes to administrators.
//   - pending: address and nodeApiPort are updated from this call; a change
//     publishes a pendingSpeaker change event. An unchanged call records the
//     contact (touchPending).
//   - adopted: nothing changes (address updates come only from authenticated
//     heartbeats); pairingComplete tells whether the credential was used.
//   - rejected: nothing changes and no pending speaker is created.
//
// A known identity never meets the cap. The answer never contains a
// credential (IR-DISC-001).
func (s *clientServer) RegisterNode(ctx context.Context, req clientapi.RegisterNodeRequestObject) (clientapi.RegisterNodeResponseObject, error) {
	node, ok := NodeFrom(ctx)
	if !ok {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request body lacks the required member /nodeApiPort.", FieldProblem{Field: "/nodeApiPort", Problem: ProblemRequired}), nil
	}
	port := req.Body.NodeApiPort
	if port < clientapi.RuleRegistrationRequestNodeApiPortMinimum || port > clientapi.RuleRegistrationRequestNodeApiPortMaximum {
		return fieldErrors(errcode.ValidationFailed, fmt.Sprintf("nodeApiPort must be between %d and %d.", clientapi.RuleRegistrationRequestNodeApiPortMinimum, clientapi.RuleRegistrationRequestNodeApiPortMaximum), FieldProblem{Field: "/nodeApiPort", Problem: problemOutOfRange}), nil
	}
	if s.queries == nil || !node.Address.IsValid() {
		return s.storeFailure(ctx, "registerNode", errors.New("no database or no peer address")), nil
	}
	now := s.now()
	for range registerAttempts {
		sp, err := s.queries.GetSpeakerByNodeIdentity(ctx, node.Identity)
		if errors.Is(err, pgx.ErrNoRows) {
			id, err := store.NewID()
			if err != nil {
				return s.storeFailure(ctx, "registerNode", err), nil
			}
			res, refusal := s.registerNew(ctx, db.RegisterPendingSpeakerParams{
				ID: id, NodeIdentity: node.Identity, Address: node.Address, NodeApiPort: int32(port),
				Name: placeholderName(node.Identity), Now: now,
			})
			if refusal != nil {
				return *refusal, nil
			}
			if !res.found {
				continue // inserted meanwhile by a concurrent call, unchanged: read it
			}
			if res.row.Inserted {
				s.log.LogAttrs(ctx, slog.LevelInfo, "new pending speaker",
					slog.String("speaker_id", res.row.ID.String()), slog.String("node_identity", node.Identity), slog.String("address", node.Address.String()))
			}
			s.publish(ctx, events.Changed(events.ResourcePendingSpeaker, store.UUIDOf(res.row.ID)), events.Administrators())
			return s.registration(res.row.ID, clientapi.AdoptionStatePending, nil), nil
		}
		if err != nil {
			return s.storeFailure(ctx, "registerNode", err), nil
		}
		state := clientapi.AdoptionState(sp.AdoptionState)
		var complete *bool
		switch state {
		case clientapi.AdoptionStatePending:
			id, err := s.queries.UpdatePendingSpeakerAddress(ctx, db.UpdatePendingSpeakerAddressParams{
				Address: node.Address, NodeApiPort: int32(port), Now: now, NodeIdentity: node.Identity,
			})
			switch {
			case err == nil:
				s.publish(ctx, events.Changed(events.ResourcePendingSpeaker, store.UUIDOf(id)), events.Administrators())
				return s.registration(id, state, nil), nil
			case !errors.Is(err, pgx.ErrNoRows):
				return s.storeFailure(ctx, "registerNode", err), nil
			}
			if !s.touchPending(ctx, node.Identity, now) {
				continue // removed, adopted or rejected since the read: read it again
			}
		case clientapi.AdoptionStateAdopted:
			used := sp.CredentialFirstUsedAt != nil
			complete = &used
		}
		return s.registration(sp.ID, state, complete), nil
	}
	return s.storeFailure(ctx, "registerNode", errors.New("speaker removed during every registration attempt")), nil
}

// touchPending records a contact of a pending speaker as its last contact
// for the expiry sweep, at most once per pendingTouchEvery. It reports
// whether the identity is still a pending speaker; false: it was removed,
// adopted or rejected since it was read. A failed write is logged and
// counts as still pending, so it never changes the answer.
func (s *clientServer) touchPending(ctx context.Context, identity string, now time.Time) bool {
	_, err := s.queries.TouchPendingSpeaker(ctx, db.TouchPendingSpeakerParams{
		Now: now, NodeIdentity: identity, StaleBefore: now.Add(-pendingTouchEvery),
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false
	case err != nil:
		logStoreFailure(ctx, s.log, "database operation failed", "registerNode contact", err)
	}
	return true
}

func (s *clientServer) registration(id pgtype.UUID, state clientapi.AdoptionState, complete *bool) clientapi.RegisterNode200JSONResponse {
	return clientapi.RegisterNode200JSONResponse{
		SpeakerId: openapi_types.UUID(id.Bytes), AdoptionState: state,
		HeartbeatIntervalSeconds: s.heartbeatSeconds(), PairingComplete: complete,
	}
}

// RequestPairingCode gives a pending speaker a new one-time pairing code
// (requestPairingCode; FR-DISC-002, IR-DISC-001, D-019, D-044, ADR 0015
// point 4). Only its keyed hash is stored, with the expiry
// nodes.pairing_code_validity from now; a new code replaces the previous
// one. The code is returned once and never logged (NFR-OPS-002). An unknown
// identity answers 404 not_found, an adopted or rejected speaker 409
// speaker_not_pending. Administrators get a pendingSpeaker change event
// (pairingCodeExpiresAt changed).
func (s *clientServer) RequestPairingCode(ctx context.Context, _ clientapi.RequestPairingCodeRequestObject) (clientapi.RequestPairingCodeResponseObject, error) {
	node, ok := NodeFrom(ctx)
	if !ok {
		return errUnauthenticated, nil
	}
	if s.queries == nil || s.keyed == nil {
		return s.storeFailure(ctx, "requestPairingCode", errors.New("no database or no keyed hash")), nil
	}
	code, err := newPairingCode(nil)
	if err != nil {
		return s.storeFailure(ctx, "requestPairingCode", err), nil
	}
	now := s.now()
	expires := now.Add(s.nodes.PairingCodeValidity.Std()).UTC().Truncate(time.Microsecond)
	id, err := s.queries.SetPairingCode(ctx, db.SetPairingCodeParams{
		PairingCodeHmac: pairingCodeHMAC(s.keyed, code), ExpiresAt: expires, Now: now, NodeIdentity: node.Identity,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = s.queries.GetSpeakerByNodeIdentity(ctx, node.Identity)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return apiError{code: errcode.NotFound, msg: "This node key has not registered."}, nil
		case err != nil:
			return s.storeFailure(ctx, "requestPairingCode", err), nil
		}
		return apiError{code: errcode.SpeakerNotPending, msg: "The speaker of this node key is not pending."}, nil
	}
	if err != nil {
		return s.storeFailure(ctx, "requestPairingCode", err), nil
	}
	s.publish(ctx, events.Changed(events.ResourcePendingSpeaker, store.UUIDOf(id)), events.Administrators())
	return clientapi.RequestPairingCode201JSONResponse{Code: code, ExpiresAt: expires}, nil
}

// IssueNodeCredential is the pairing exchange (issueNodeCredential;
// IR-DISC-001, NFR-DISC-003, DR-DISC-001, D-019, ADR 0015 point 5). The
// router admitted an adopted speaker's key (node_key_adopted). A new opaque
// 256-bit credential is generated, only its keyed hash stored, and it is
// returned in this answer only, with Cache-Control: no-store. Until the
// credential's first use a repeated call replaces it; after that the call
// answers 409 credential_already_claimed. A speaker removed or no longer
// adopted meanwhile answers 404 not_found or 409 speaker_not_adopted.
func (s *clientServer) IssueNodeCredential(ctx context.Context, _ clientapi.IssueNodeCredentialRequestObject) (clientapi.IssueNodeCredentialResponseObject, error) {
	node, ok := NodeFrom(ctx)
	if !ok || !node.Known {
		return errUnauthenticated, nil
	}
	if node.CredentialClaimed {
		return s.credentialClaimed(ctx, node), nil
	}
	if s.queries == nil || s.keyed == nil {
		return s.storeFailure(ctx, "issueNodeCredential", errors.New("no database or no keyed hash")), nil
	}
	credential, err := auth.NewToken(nil)
	if err != nil {
		return s.storeFailure(ctx, "issueNodeCredential", err), nil
	}
	_, err = s.queries.IssueNodeCredential(ctx, db.IssueNodeCredentialParams{CredentialHmac: s.keyed.Sum(credential), Now: s.now(), ID: node.SpeakerID})
	if errors.Is(err, pgx.ErrNoRows) {
		st, err := s.queries.GetSpeakerPairingState(ctx, node.SpeakerID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return apiError{code: errcode.NotFound, msg: nodeMessage(errcode.NotFound)}, nil
		case err != nil:
			return s.storeFailure(ctx, "issueNodeCredential", err), nil
		case st.AdoptionState != "adopted":
			return apiError{code: errcode.SpeakerNotAdopted, msg: nodeMessage(errcode.SpeakerNotAdopted)}, nil
		}
		return s.credentialClaimed(ctx, node), nil
	}
	if err != nil {
		return s.storeFailure(ctx, "issueNodeCredential", err), nil
	}
	s.log.LogAttrs(ctx, slog.LevelInfo, "node credential issued", slog.String("speaker_id", node.SpeakerID.String()))
	noStore := "no-store"
	return clientapi.IssueNodeCredential201JSONResponse{
		Body: clientapi.IssuedCredential{
			SpeakerId: openapi_types.UUID(node.SpeakerID.Bytes), Credential: credential, HeartbeatIntervalSeconds: s.heartbeatSeconds(),
		},
		Headers: clientapi.IssueNodeCredential201ResponseHeaders{CacheControl: &noStore},
	}, nil
}

var errCredentialClaimed = apiError{code: errcode.CredentialAlreadyClaimed, msg: "The node credential was already issued and used; set the node up again."}

// credentialClaimed answers 409 credential_already_claimed and records the
// repeated credential request as a conflicting identity claim on the
// adopted speaker (FR-DISC-003, D-227); the record never changes the answer.
func (s *clientServer) credentialClaimed(ctx context.Context, node Node) apiError {
	s.log.LogAttrs(ctx, slog.LevelWarn, "node credential request refused: the credential was already used",
		slog.String("speaker_id", node.SpeakerID.String()), slog.String("address", node.Address.String()))
	rctx, cancel := context.WithTimeout(ctx, SessionLookupTimeout)
	defer cancel()
	recordIdentityConflict(rctx, s.speakers, s.events, s.log, node.SpeakerID, node.Address, s.now())
	return errCredentialClaimed
}

// publish hands a change notification to the event hub after the commit
// (ADR 0012), as appServer.publish does.
func (s *clientServer) publish(ctx context.Context, ev events.ChangeEvent, aud events.Audience) {
	s.events.PublishLogged(ctx, s.log, ev, aud)
}

// storeFailure logs a failed database operation and returns its answer
// (the package's storeFailure).
func (s *clientServer) storeFailure(ctx context.Context, op string, err error) apiError {
	return storeFailure(ctx, s.log, op, err)
}

func (e apiError) VisitRegisterNodeResponse(w http.ResponseWriter) error        { return e.write(w) }
func (e apiError) VisitRequestPairingCodeResponse(w http.ResponseWriter) error  { return e.write(w) }
func (e apiError) VisitIssueNodeCredentialResponse(w http.ResponseWriter) error { return e.write(w) }
