package playback

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
)

// NodeCaller is the part of nodes.Caller the Coordinator uses; tests pass a
// fake.
type NodeCaller interface {
	GetStatus(ctx context.Context, t nodes.Target) (nodeapi.NodeStatus, error)
	ListOutputs(ctx context.Context, t nodes.Target) (nodes.Outputs, error)
	PrepareSession(ctx context.Context, t nodes.Target, req nodeapi.PrepareSessionRequest) (nodeapi.LocalSession, error)
	StopSession(ctx context.Context, t nodes.Target, sessionID uuid.UUID, idleVolume *int) (nodeapi.StopSessionResult, error)
	Timeout() time.Duration
}

// Coordinator runs the node side of playback sessions: the parallel
// prepare of a start and the stops that compensate a failed start
// (NFR-PLAY-001, NFR-PLAY-002). It holds no state and never touches the
// database; the handlers call it outside any transaction. Safe for
// concurrent use.
type Coordinator struct {
	nodes NodeCaller
	// mediaHost and mediaPort are the media endpoint every prepared node is
	// told (config audio.media_host and audio.media_port).
	mediaHost string
	mediaPort int
}

// Option configures a Coordinator.
type Option func(*Coordinator)

// WithMedia sets the media endpoint sent in every prepareNodeSession
// (IR-AUDIO-002): the host without brackets and the stream port.
func WithMedia(host string, port int) Option {
	return func(c *Coordinator) { c.mediaHost, c.mediaPort = host, port }
}

// NewCoordinator returns a Coordinator calling the nodes through c.
func NewCoordinator(c NodeCaller, opts ...Option) *Coordinator {
	co := &Coordinator{nodes: c}
	for _, o := range opts {
		o(co)
	}
	return co
}

// ErrNoMediaClientID is the outcome of preparing a participant that
// admission gave no media client ID: a programming error, so the node is
// not called.
var ErrNoMediaClientID = errors.New("playback: participant without a media client ID")

// Participant is one admitted member of a session as its node is prepared.
type Participant struct {
	Target nodes.Target
	// Role is capture for the required source node of a Bluetooth session
	// (FR-PLAY-004), output otherwise.
	Role nodeapi.SessionRole
	// OutputID is the stored selected output (speakers.output_method); empty
	// means none is stored, and the node's own selection (its status) is
	// used.
	OutputID string
	// Volume is the initial output level (FR-PLAY-012).
	Volume int
	// MediaClientID is the 128-bit media client host ID issued for this node
	// and session (32 lowercase hex digits), issued and stored at admission.
	// Never logged. Empty is a programming error: Prepare refuses it
	// (ErrNoMediaClientID) without calling the node.
	MediaClientID string
	// Capture is the capture node's source settings (D-194); sent with the
	// prepare for role capture, never for role output.
	Capture *nodeapi.CaptureSettings
}

// Outcome is what a node call left on the node.
type Outcome int

const (
	// Done means the node confirmed (prepared, or cleared on a stop).
	Done Outcome = iota + 1
	// Refused means the node answered an error with the documented envelope, so
	// it did not do what was asked (prepare: nothing prepared; stop: the
	// cleanup failed, FR-AUDIO-008).
	Refused
	// Unknown means no usable answer (timeout, unreachable, wrong key, contract
	// violation); the node may or may not have acted.
	Unknown
)

// Result is the outcome of one node call of a fan-out.
type Result struct {
	SpeakerID uuid.UUID
	Outcome   Outcome
	// Err is the call's error (a *nodes.CallError) unless Outcome is Done.
	Err error
}

// outcomeOf classifies a node call error.
func outcomeOf(err error) Outcome {
	var ce *nodes.CallError
	switch {
	case err == nil:
		return Done
	case errors.As(err, &ce) && ce.Kind == nodes.FailNodeError:
		return Refused
	}
	return Unknown
}

// Prepare calls prepareNodeSession on every participant in parallel, the
// whole fan-out bounded by the node-call limit (NFR-PLAY-002), and returns
// one Result per participant in their order. Each node's status is read
// first, inside the same bound (getNodeStatus, ADR 0075 point 6): an
// unpaired node or one holding another session is refused without a
// prepare. The output is the stored one, else the node's selected output
// from its status, else the first output listNodeOutputs offers. A capture
// node that does not know the remembered phones is prepared once more
// without them, inside the same bound.
func (c *Coordinator) Prepare(ctx context.Context, binding common.SessionBinding, source nodeapi.PrepareSessionRequestSourceKind, ps []Participant) []Result {
	ctx, cancel := context.WithTimeout(ctx, c.nodes.Timeout())
	defer cancel()
	out := make([]Result, len(ps))
	var wg sync.WaitGroup
	for i, p := range ps {
		wg.Go(func() {
			err := c.prepareOne(ctx, binding, source, p)
			out[i] = Result{SpeakerID: p.Target.SpeakerID, Outcome: outcomeOf(err), Err: err}
		})
	}
	wg.Wait()
	return out
}

// prepareOne reads the node's status first (getNodeStatus, ADR 0075 point
// 6), refuses an unpaired node or one holding another session the way
// prepareNodeSession would (refusedBeforePrepare), picks the output and
// then prepares. A failed status read fails the participant like a failed
// prepare of the same kind.
func (c *Coordinator) prepareOne(ctx context.Context, binding common.SessionBinding, source nodeapi.PrepareSessionRequestSourceKind, p Participant) error {
	if p.MediaClientID == "" {
		return ErrNoMediaClientID
	}
	status, err := c.nodes.GetStatus(ctx, p.Target)
	if err != nil {
		return err
	}
	return c.prepareWith(ctx, binding, source, p, status)
}

// PrepareFrom prepares one participant whose node status the caller has
// just read (the rejoin of ADR 0078 point 3, which reconciles the node's
// session first), bounded by the node-call limit. It refuses, picks the
// output and prepares as Prepare does for one participant, without reading
// the status again; pass the status with LocalSession nil after stopping the
// session the node held.
func (c *Coordinator) PrepareFrom(ctx context.Context, binding common.SessionBinding, source nodeapi.PrepareSessionRequestSourceKind, p Participant, status nodeapi.NodeStatus) error {
	if p.MediaClientID == "" {
		return ErrNoMediaClientID
	}
	ctx, cancel := context.WithTimeout(ctx, c.nodes.Timeout())
	defer cancel()
	return c.prepareWith(ctx, binding, source, p, status)
}

// prepareWith is prepareOne after the status read.
func (c *Coordinator) prepareWith(ctx context.Context, binding common.SessionBinding, source nodeapi.PrepareSessionRequestSourceKind, p Participant, status nodeapi.NodeStatus) error {
	switch {
	case !status.Paired:
		return refusedBeforePrepare(http.StatusForbidden, errcode.Forbidden, "the node reports it is not paired")
	case status.LocalSession != nil && status.LocalSession.Session.SessionId != binding.SessionId:
		return refusedBeforePrepare(http.StatusConflict, errcode.SpeakerBusy, "the node reports it holds another session")
	}
	output := p.OutputID
	if output == "" && status.SelectedOutputId != nil {
		output = *status.SelectedOutputId
	}
	if output == "" {
		o, err := c.nodes.ListOutputs(ctx, p.Target)
		if err != nil {
			return err
		}
		switch {
		case o.Selected != nil:
			output = *o.Selected
		case len(o.Items) > 0:
			output = o.Items[0].ID
		default:
			return &nodes.CallError{Kind: nodes.FailContractViolation, Operation: "listNodeOutputs", Err: errors.New("the node offers no output")}
		}
	}
	req := nodeapi.PrepareSessionRequest{
		Session: binding, Role: p.Role, SourceKind: source, OutputId: output, Volume: p.Volume,
		Transport: nodeapi.SessionTransport{
			Engine: nodeapi.Snapcast, EngineVersion: nodeapi.N0310,
			Host: c.mediaHost, Port: c.mediaPort, MediaClientId: p.MediaClientID, Session: binding,
		},
	}
	if p.Role == nodeapi.Capture {
		req.Capture = p.Capture
	}
	_, err := c.nodes.PrepareSession(ctx, p.Target, req)
	if req.Capture != nil && req.Capture.Phones != nil && refusesPhones(err) {
		capture := *req.Capture
		capture.Phones = nil
		req.Capture = &capture
		_, err = c.nodes.PrepareSession(ctx, p.Target, req)
	}
	return err
}

// refusesPhones reports whether a node before Node API 1.6.0 refused a
// prepare only because it does not know CaptureSettings.phones (ADR 0143
// point 9). Prepared without them, it keeps no phone's bond.
func refusesPhones(err error) bool {
	var ce *nodes.CallError
	if !errors.As(err, &ce) || ce.Kind != nodes.FailNodeError || ce.Status != http.StatusBadRequest ||
		ce.Code != string(errcode.ValidationFailed) || ce.Details == nil || ce.Details.Fields == nil {
		return false
	}
	f := *ce.Details.Fields
	return len(f) == 1 && f[0].Field == "/capture/phones" && f[0].Problem == "unknown_member"
}

// refusedBeforePrepare is the error of a participant the coordinator refuses
// from the node's status without calling prepareNodeSession: the shape the
// node's own refusal of that prepare has (Kind FailNodeError, Operation
// prepareNodeSession, the documented status and code, no details; the nodes
// send none for 403 forbidden or 409 speaker_busy), so the start answers and
// compensates exactly as if the node had refused (the node is not stopped).
// Err tells the log that the refusal came from getNodeStatus.
//
// The early speaker_busy is not always the node's own answer: a node
// validates the transport before it compares the session with the one it
// holds (node-api.yaml, prepareNodeSession), and the nodes check the output
// first too, so a busy node whose media client is another release, or that
// does not offer the output, would have answered
// media_client_version_mismatch or output_unknown. The status shows neither
// fault, so the early refusal can hide it (ADR 0075 point 6 keeps it early).
func refusedBeforePrepare(status int, code errcode.Code, why string) error {
	return &nodes.CallError{
		Kind: nodes.FailNodeError, Operation: "prepareNodeSession", Status: status, Code: string(code), Message: why,
		Err: errors.New("refused before the call: " + why + " (getNodeStatus)"),
	}
}

// Stop calls stopNodeSession for the session on every target in parallel,
// the whole fan-out bounded by the node-call limit, and returns one Result
// per target in their order (Refused: cleanup_failed or another documented
// refusal). The context's cancellation is ignored, so a start whose client
// went away still compensates.
func (c *Coordinator) Stop(ctx context.Context, sessionID uuid.UUID, targets []nodes.Target) []Result {
	return c.StopIdle(ctx, sessionID, targets, nil)
}

// StopIdle is Stop that also gives each node the level it returns to: its
// speaker's saved volume, sent as idleVolume (FR-AUDIO-009). A speaker that
// is not in idle keeps the level its node has.
func (c *Coordinator) StopIdle(ctx context.Context, sessionID uuid.UUID, targets []nodes.Target, idle map[uuid.UUID]int) []Result {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.nodes.Timeout())
	defer cancel()
	out := make([]Result, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Go(func() {
			var level *int
			if v, ok := idle[t.SpeakerID]; ok {
				level = &v
			}
			_, err := c.nodes.StopSession(ctx, t, sessionID, level)
			out[i] = Result{SpeakerID: t.SpeakerID, Outcome: outcomeOf(err), Err: err}
		})
	}
	wg.Wait()
	return out
}
