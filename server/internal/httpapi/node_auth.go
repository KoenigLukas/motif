package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Defaults of the Client API request limits, equal to the defaults of the
// configuration keys nodes.* (client-api.yaml "Request rules", NFR-SEC-001,
// FR-OPS-014). They apply when ClientOptions leaves a limit at zero.
const (
	DefaultClientMaxBodyBytes       = 16 << 10
	DefaultClientMaxLogBodyBytes    = 64 << 10
	DefaultClientUnadoptedPerMinute = 60
	DefaultClientAdoptedPerMinute   = 600
	DefaultClientLogsPerMinute      = 20
)

// logUploadOperation is the operation with the larger body limit and its own
// per-speaker rate (FR-OPS-014).
const logUploadOperation = "uploadNodeLogs"

// captureUploadOperation is the one operation whose body has no size limit
// (client-api.yaml "Request rules", D-194): the capture node's audio stream,
// which lasts as long as the phone plays. The exemption applies only to it,
// only under rule kind node and only once the node is admitted.
const captureUploadOperation = "uploadCaptureAudio"

// coverUploadOperation is the operation with the smaller body limit
// maxCoverUploadBytes of its own (client-api.yaml uploadBluetoothCover); its
// body is a picture, not JSON.
const (
	coverUploadOperation = "uploadBluetoothCover"
	maxCoverUploadBytes  = 512 << 10
)

// unknownNodeNotFound are the operations of rule kind node that answer an
// unknown node identity with 404 not_found, as their contract text says
// (sendHeartbeat: "the identity is unknown, for example after removal",
// IR-DISC-001). Every other node operation declares no 404 and answers 401
// unauthenticated. TestUnknownNodeAnswersMatchTheContract keeps this list
// equal to the operations that declare 404.
var unknownNodeNotFound = map[string]bool{"sendHeartbeat": true}

// Node is the speaker node of a request the Client API listener admitted
// (rule kinds node_key, node_key_adopted and node, ADR 0015).
type Node struct {
	// Identity is "sha256:" plus the lowercase hex SHA-256 of the TLS client
	// certificate's public key (SPKI), taken from the handshake only
	// (FR-DISC-003, NFR-DISC-004).
	Identity string
	// Address is the TCP peer address of the connection (NFR-DISC-004).
	Address netip.Addr
	// Known reports whether the router looked the speaker up: always for
	// node_key_adopted and node, never for node_key, whose handlers read or
	// create the speaker themselves.
	Known bool
	// SpeakerID is speakers.id; set when Known.
	SpeakerID pgtype.UUID
	// AdoptionState is speakers.adoption_state; "adopted" when Known.
	AdoptionState string
	// CredentialClaimed reports whether the node credential has had its
	// first successful use (speakers.credential_first_used_at), as read on
	// this request. Under rule kind node it is always true: this request
	// used it. The pairing exchange re-checks it in its own transaction.
	CredentialClaimed bool
}

type nodeKey struct{}

// NodeFrom returns the node the router admitted. Handlers of operations with
// rule kind node_key, node_key_adopted or node can rely on it being present.
func NodeFrom(ctx context.Context) (Node, bool) {
	n, ok := ctx.Value(nodeKey{}).(Node)
	return n, ok
}

// NodeSpeaker is the part of a speakers row the Client API authenticator
// needs.
type NodeSpeaker struct {
	ID                    pgtype.UUID
	AdoptionState         string
	CredentialHMAC        []byte
	CredentialFirstUsedAt *time.Time
}

// ErrNoSpeaker means no speaker has the node identity.
var ErrNoSpeaker = errors.New("httpapi: no speaker for the node identity")

// NodeStore finds speakers by node identity and records the first use of a
// node credential (ADR 0015) and conflicting identity claims (FR-DISC-003).
type NodeStore interface {
	// SpeakerByIdentity returns ErrNoSpeaker when no speaker matches.
	SpeakerByIdentity(ctx context.Context, identity string) (NodeSpeaker, error)
	// StampCredentialFirstUse sets credential_first_used_at to at unless it
	// is set, provided the adopted speaker still stores credentialHMAC. It
	// reports false when that credential is no longer the stored one.
	StampCredentialFirstUse(ctx context.Context, id pgtype.UUID, credentialHMAC []byte, at time.Time) (bool, error)
	// RecordIdentityConflict stores a conflicting identity claim made at at
	// from address on the adopted speaker id (D-227). It reports false when
	// nothing changed: the speaker is not adopted, or its stored claim is
	// less than a minute older than at.
	RecordIdentityConflict(ctx context.Context, id pgtype.UUID, address netip.Addr, at time.Time) (bool, error)
}

// QueriesNodeStore is the NodeStore of the database (speakers).
type QueriesNodeStore struct {
	Queries *db.Queries
}

// SpeakerByIdentity implements NodeStore.
func (s QueriesNodeStore) SpeakerByIdentity(ctx context.Context, identity string) (NodeSpeaker, error) {
	row, err := s.Queries.GetSpeakerByNodeIdentity(ctx, identity)
	if errors.Is(err, pgx.ErrNoRows) {
		return NodeSpeaker{}, ErrNoSpeaker
	}
	if err != nil {
		return NodeSpeaker{}, err
	}
	return NodeSpeaker{ID: row.ID, AdoptionState: row.AdoptionState, CredentialHMAC: row.CredentialHmac, CredentialFirstUsedAt: row.CredentialFirstUsedAt}, nil
}

// StampCredentialFirstUse implements NodeStore.
func (s QueriesNodeStore) StampCredentialFirstUse(ctx context.Context, id pgtype.UUID, credentialHMAC []byte, at time.Time) (bool, error) {
	n, err := s.Queries.StampCredentialFirstUse(ctx, db.StampCredentialFirstUseParams{UsedAt: at, ID: id, CredentialHmac: credentialHMAC})
	return n == 1, err
}

// RecordIdentityConflict implements NodeStore.
func (s QueriesNodeStore) RecordIdentityConflict(ctx context.Context, id pgtype.UUID, address netip.Addr, at time.Time) (bool, error) {
	n, err := s.Queries.RecordIdentityConflict(ctx, db.RecordIdentityConflictParams{At: at, Address: address, ID: id})
	return n == 1, err
}

// identityConflictShown is how long administrators see a speaker's latest
// conflicting identity claim (Speaker.identityConflict, D-227).
const identityConflictShown = 7 * 24 * time.Hour

// recordIdentityConflict records a conflicting identity claim on the adopted
// speaker id (FR-DISC-003, D-227) and, when the row changed, publishes
// speaker changed to administrators only. It never changes the answer of the
// refused call: a failed write is logged, and a claim without a parsable
// source address is not recorded (the columns hold both or neither).
func recordIdentityConflict(ctx context.Context, st NodeStore, hub *events.Hub, log *slog.Logger, id pgtype.UUID, address netip.Addr, at time.Time) {
	if st == nil || !address.IsValid() {
		return
	}
	changed, err := st.RecordIdentityConflict(ctx, id, address, at)
	if err != nil {
		log.LogAttrs(ctx, slog.LevelError, "identity conflict not recorded",
			slog.String("speaker_id", id.String()), slog.String("error", err.Error()))
		return
	}
	if changed && hub != nil {
		hub.PublishLogged(ctx, log, events.Changed(events.ResourceSpeaker, store.UUIDOf(id)), events.Administrators())
	}
}

// nodeAuthenticator is the Authenticator of the Client API listener
// (client-api.yaml "Node authentication" and "Request rules", ADR 0015,
// NFR-DISC-003, NFR-SEC-001). The router of the Client API runs no App API
// request rules, so this authenticator applies the Client API limits too, in
// this order; the first failing check answers:
//
//  1. Declared size: a Content-Length above the limit (nodes.max_log_body_bytes
//     on uploadNodeLogs, nodes.max_body_bytes elsewhere) answers 413
//     body_too_large without reading the body.
//  2. Rule kind and rate:
//     - public, node_key: one request from the per-source-address bucket
//     (nodes.unadopted_per_minute), else 429 rate_limited. node_key then
//     needs a TLS client certificate, else 401 unauthenticated; it admits
//     any key and looks nothing up.
//     - node_key_adopted, node: refused with 429 when the per-address bucket
//     of refused node calls is empty (checked before the lookup, charged
//     only by a 401, 404 or 409 refusal). Then the speaker is looked up by
//     the identity (see identify). An admitted speaker takes one request
//     from its per-speaker bucket (nodes.adopted_per_minute) and, on
//     uploadNodeLogs, from its log bucket (nodes.logs_per_minute), else 429.
//     - every other kind: 401 unauthenticated.
//  3. Body: an admitted request's body is read through http.MaxBytesReader
//     with the same limit; a longer body answers 413 body_too_large
//     (clientRequestError).
//
// The one exception is uploadCaptureAudio (captureUploadOperation): its
// audio stream has no size limit and counts as one request against the
// per-speaker bucket (D-194). Its declared size is not checked, and its body
// is left without MaxBytesReader, only after the node was admitted under
// rule kind node; any other operation, and this one under any other kind,
// keeps the limit. The listener's ReadTimeout and WriteTimeout are cleared for it (captureController), so no per-call time
// bound ends the stream either (a paused phone sends nothing for minutes).
//
// The admitted node is in the request context (NodeFrom).
type nodeAuthenticator struct {
	api        operations.API
	store      NodeStore // nil: no speaker is ever found
	keyed      *auth.KeyedHash
	maxBody    int64
	maxLogBody int64
	unadopted  *rateLimiter // per source address: public and node_key
	refused    *rateLimiter // per source address: refused node_key_adopted and node calls
	adopted    *rateLimiter // per speaker ID
	logs       *rateLimiter // per speaker ID, uploadNodeLogs only
	events     *events.Hub  // speaker changed to administrators on a recorded identity conflict
	now        func() time.Time
	log        *slog.Logger
}

func (a *nodeAuthenticator) Admit(w http.ResponseWriter, r *http.Request, kind string) *http.Request {
	op, _ := a.api.ByPattern(r.Pattern)
	limit := a.maxBody
	switch op.ID {
	case logUploadOperation:
		limit = a.maxLogBody
	case coverUploadOperation:
		limit = maxCoverUploadBytes
	}
	stream := op.ID == captureUploadOperation && kind == "node"
	if !stream && r.ContentLength > limit {
		WriteError(w, errcode.BodyTooLarge, "The request body is too large.")
		return nil
	}
	src := sourceAddress(r)
	var node Node
	switch kind {
	case "public", "node_key":
		if ok, retry := a.unadopted.allow(src); !ok {
			writeRateLimited(w, retry)
			return nil
		}
		if kind == "node_key" {
			id, ok := nodeIdentity(r)
			if !ok {
				WriteError(w, errcode.Unauthenticated, "A TLS client certificate is required.")
				return nil
			}
			node = Node{Identity: id, Address: peerAddress(r)}
		}
	case "node_key_adopted", "node":
		if ok, retry := a.refused.check(src); !ok {
			writeRateLimited(w, retry)
			return nil
		}
		var code errcode.Code
		var ok bool
		if node, code, ok = a.identify(r, kind, op.ID); !ok {
			if code == errcode.Unauthenticated || code == errcode.NotFound || code == errcode.SpeakerNotAdopted {
				a.refused.allow(src)
			}
			WriteError(w, code, nodeMessage(code))
			return nil
		}
		speaker := node.SpeakerID.String()
		if ok, retry := a.adopted.allow(speaker); !ok {
			writeRateLimited(w, retry)
			return nil
		}
		if op.ID == logUploadOperation {
			if ok, retry := a.logs.allow(speaker); !ok {
				writeRateLimited(w, retry)
				return nil
			}
		}
	default:
		WriteError(w, errcode.Unauthenticated, "Authentication is required.")
		return nil
	}
	// Only an admitted node reaches this point; its capture stream alone
	// keeps an unlimited body (see above).
	if r.Body != nil && r.Body != http.NoBody && (!stream || !node.Known) {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}
	if kind == "public" {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), nodeKey{}, node))
}

// noCode is the zero error code that identify returns with ok, so no
// string literal stands in for a code (errcatalog, IR-SEC-002).
var noCode errcode.Code

// identify applies rule kinds node_key_adopted and node. When it refuses, it
// returns false and the code to answer:
//   - no TLS client certificate: 401 unauthenticated;
//   - node only: no well-formed "Authorization: Bearer" credential: 401
//     unauthenticated, whatever the lookup finds; the identity is looked up
//     only to record a conflicting claim on an adopted speaker (see below),
//     and a failed lookup is logged without changing the answer;
//   - unknown identity: node_key_adopted 404 not_found
//     (issueNodeCredential); node 404 not_found on the operations in
//     unknownNodeNotFound, else 401 unauthenticated;
//   - a pending or rejected speaker: node_key_adopted 409
//     speaker_not_adopted; node 401 unauthenticated (FR-DISC-004);
//   - node only: no stored credential yet, or the bearer's keyed hash is not
//     the stored credential_hmac (compared in constant time): 401
//     unauthenticated, logged as a conflicting identity claim without the
//     credential (NFR-DISC-003, NFR-OPS-002), and recorded (below).
//   - an unreachable database: 503 database_unavailable; another store
//     failure 500 internal_error.
//
// A node refusal of an adopted speaker's key for a missing, malformed or
// wrong credential, or with no credential stored yet, records a conflicting
// identity claim with the peer address (recordIdentityConflict, FR-DISC-003,
// D-227); nothing else of the speaker changes. Unknown, pending and rejected
// identities record nothing.
//
// On the first successful use of a credential, credential_first_used_at is
// set (StampCredentialFirstUse), which closes the pairing exchange; when a
// concurrent pairing exchange has replaced the credential meanwhile, the
// call is refused with 401.
func (a *nodeAuthenticator) identify(r *http.Request, kind, operationID string) (Node, errcode.Code, bool) {
	id, ok := nodeIdentity(r)
	if !ok {
		return Node{}, errcode.Unauthenticated, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), SessionLookupTimeout)
	defer cancel()
	var bearer string
	if kind == "node" {
		if bearer, ok = bearerToken(r); !ok {
			a.conflictWithoutBearer(ctx, r, id, operationID)
			return Node{}, errcode.Unauthenticated, false
		}
	}
	sp := NodeSpeaker{}
	err := ErrNoSpeaker
	if a.store != nil {
		sp, err = a.store.SpeakerByIdentity(ctx, id)
	}
	switch {
	case errors.Is(err, ErrNoSpeaker):
		if kind == "node_key_adopted" || unknownNodeNotFound[operationID] {
			return Node{}, errcode.NotFound, false
		}
		return Node{}, errcode.Unauthenticated, false
	case err != nil:
		return Node{}, logStoreFailure(r.Context(), a.log, "speaker lookup failed", operationID, err), false
	}
	if sp.AdoptionState != "adopted" {
		if kind == "node_key_adopted" {
			return Node{}, errcode.SpeakerNotAdopted, false
		}
		return Node{}, errcode.Unauthenticated, false
	}
	node := Node{
		Identity: id, Address: peerAddress(r), Known: true,
		SpeakerID: sp.ID, AdoptionState: sp.AdoptionState, CredentialClaimed: sp.CredentialFirstUsedAt != nil,
	}
	if kind == "node_key_adopted" {
		return node, noCode, true
	}
	if len(sp.CredentialHMAC) == 0 || a.keyed == nil || !a.keyed.Equal(bearer, sp.CredentialHMAC) {
		a.log.LogAttrs(r.Context(), slog.LevelWarn, "node credential refused: the credential does not belong to the speaker of this node key",
			slog.String("speaker_id", sp.ID.String()), slog.String("address", node.Address.String()))
		recordIdentityConflict(ctx, a.store, a.events, a.log, sp.ID, node.Address, a.now())
		return Node{}, errcode.Unauthenticated, false
	}
	if sp.CredentialFirstUsedAt == nil {
		stamped, err := a.store.StampCredentialFirstUse(ctx, sp.ID, sp.CredentialHMAC, a.now())
		if err != nil {
			return Node{}, logStoreFailure(r.Context(), a.log, "credential first-use stamp failed", operationID, err), false
		}
		if !stamped {
			return Node{}, errcode.Unauthenticated, false
		}
	}
	node.CredentialClaimed = true
	return node, noCode, true
}

// conflictWithoutBearer records a conflicting identity claim when a node
// call without a well-formed bearer credential uses an adopted speaker's
// key. The caller answers 401 whatever happens here.
func (a *nodeAuthenticator) conflictWithoutBearer(ctx context.Context, r *http.Request, id, operationID string) {
	if a.store == nil {
		return
	}
	sp, err := a.store.SpeakerByIdentity(ctx, id)
	switch {
	case errors.Is(err, ErrNoSpeaker):
		return
	case err != nil:
		logStoreFailure(r.Context(), a.log, "speaker lookup for an identity conflict failed", operationID, err)
		return
	case sp.AdoptionState != "adopted":
		return
	}
	address := peerAddress(r)
	a.log.LogAttrs(r.Context(), slog.LevelWarn, "node credential refused: no bearer credential with the node key of an adopted speaker",
		slog.String("speaker_id", sp.ID.String()), slog.String("address", address.String()))
	recordIdentityConflict(ctx, a.store, a.events, a.log, sp.ID, address, a.now())
}

// nodeIdentity is the node identity of the TLS client certificate
// (keys.SPKIFingerprint, ADR 0015); false without one.
func nodeIdentity(r *http.Request) (string, bool) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return "", false
	}
	return keys.SPKIFingerprint(r.TLS.PeerCertificates[0]), true
}

// peerAddress is the TCP peer address of the connection, IPv4-mapped
// addresses unmapped; the zero Addr when RemoteAddr does not parse.
func peerAddress(r *http.Request) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr().Unmap()
}

// bearerToken returns the credential of the single "Authorization: Bearer
// <credential>" header. A missing, repeated, overlong or otherwise malformed
// header yields false.
func bearerToken(r *http.Request) (string, bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || len(token) > maxTokenLength || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}

func nodeMessage(code errcode.Code) string {
	switch code {
	case errcode.NotFound:
		return "No speaker has this node key."
	case errcode.SpeakerNotAdopted:
		return "The speaker of this node key is not adopted."
	default:
		return authMessage(code)
	}
}
