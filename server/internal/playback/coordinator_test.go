package playback

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
)

// fakeNodes answers per speaker: an error to return, or a block until the
// context ends; it records the prepare requests. getNodeStatus answers
// status[id] (paired and idle when unset) or statusFail[id].
type fakeNodes struct {
	timeout    time.Duration
	outputs    nodes.Outputs
	fail       map[uuid.UUID]error
	block      map[uuid.UUID]bool
	status     map[uuid.UUID]nodeapi.NodeStatus
	statusFail map[uuid.UUID]error

	mu        sync.Mutex
	prepared  map[uuid.UUID]nodeapi.PrepareSessionRequest
	attempted []uuid.UUID // every prepareNodeSession call, answered or not
	stopped   []uuid.UUID
	listed    []uuid.UUID
	statused  []uuid.UUID
}

func (f *fakeNodes) Timeout() time.Duration { return f.timeout }

func (f *fakeNodes) GetStatus(_ context.Context, t nodes.Target) (nodeapi.NodeStatus, error) {
	f.mu.Lock()
	f.statused = append(f.statused, t.SpeakerID)
	f.mu.Unlock()
	if err := f.statusFail[t.SpeakerID]; err != nil {
		return nodeapi.NodeStatus{}, err
	}
	if s, ok := f.status[t.SpeakerID]; ok {
		return s, nil
	}
	return nodeapi.NodeStatus{Paired: true, Volume: 40}, nil
}

func (f *fakeNodes) wait(ctx context.Context, id uuid.UUID) error {
	if f.block[id] {
		<-ctx.Done()
		return &nodes.CallError{Kind: nodes.FailTimeout, Err: ctx.Err()}
	}
	return f.fail[id]
}

func (f *fakeNodes) ListOutputs(_ context.Context, t nodes.Target) (nodes.Outputs, error) {
	f.mu.Lock()
	f.listed = append(f.listed, t.SpeakerID)
	f.mu.Unlock()
	return f.outputs, nil
}

func (f *fakeNodes) PrepareSession(ctx context.Context, t nodes.Target, req nodeapi.PrepareSessionRequest) (nodeapi.LocalSession, error) {
	f.mu.Lock()
	f.attempted = append(f.attempted, t.SpeakerID)
	f.mu.Unlock()
	if err := f.wait(ctx, t.SpeakerID); err != nil {
		return nodeapi.LocalSession{}, err
	}
	f.mu.Lock()
	f.prepared[t.SpeakerID] = req
	f.mu.Unlock()
	return nodeapi.LocalSession{Session: req.Session, Role: req.Role}, nil
}

func (f *fakeNodes) StopSession(ctx context.Context, t nodes.Target, _ uuid.UUID, _ *int) (nodeapi.StopSessionResult, error) {
	f.mu.Lock()
	f.stopped = append(f.stopped, t.SpeakerID)
	f.mu.Unlock()
	return nodeapi.StopSessionResult{}, f.wait(ctx, t.SpeakerID)
}

func target(i byte) nodes.Target { return nodes.Target{SpeakerID: uuid.UUID{i}} }

// Verifies: NFR-PLAY-002 (the prepare fan-out runs in parallel and ends
// within one node-call limit), NFR-PLAY-001 (outcomes tell prepared,
// refused and unknown apart), FR-PLAY-004 (roles pass through)
func TestCoordinatorPrepare(t *testing.T) {
	hdmi := "hdmi"
	tests := []struct {
		name    string
		fail    map[uuid.UUID]error
		block   map[uuid.UUID]bool
		outputs nodes.Outputs
		want    []Outcome
		output  string // output prepared on speaker 2 (no stored output)
	}{
		{name: "all prepared", outputs: nodes.Outputs{Selected: &hdmi}, want: []Outcome{Done, Done, Done}, output: "hdmi"},
		{name: "first output when none selected", outputs: nodes.Outputs{Items: []nodes.Output{{ID: "analog"}}}, want: []Outcome{Done, Done, Done}, output: "analog"},
		{name: "no output offered", want: []Outcome{Done, Unknown, Done}},
		{
			name: "refused and unreachable", outputs: nodes.Outputs{Selected: &hdmi},
			fail: map[uuid.UUID]error{
				{1}: &nodes.CallError{Kind: nodes.FailNodeError, Code: "speaker_busy"},
				{3}: &nodes.CallError{Kind: nodes.FailUnreachable},
			},
			want: []Outcome{Refused, Done, Unknown}, output: "hdmi",
		},
		{name: "one hangs", outputs: nodes.Outputs{Selected: &hdmi}, block: map[uuid.UUID]bool{{1}: true, {3}: true}, want: []Outcome{Unknown, Done, Unknown}, output: "hdmi"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeNodes{timeout: 200 * time.Millisecond, outputs: tt.outputs, fail: tt.fail, block: tt.block, prepared: map[uuid.UUID]nodeapi.PrepareSessionRequest{}}
			ps := []Participant{
				{Target: target(1), Role: nodeapi.Capture, OutputID: "analog", Volume: 30, MediaClientID: mediaID(1)},
				{Target: target(2), Role: nodeapi.Output, Volume: 40, MediaClientID: mediaID(2)},
				{Target: target(3), Role: nodeapi.Output, OutputID: "analog", Volume: 50, MediaClientID: mediaID(3)},
			}
			b := common.SessionBinding{SessionId: uuid.UUID{9}, RuntimeId: uuid.UUID{8}, Incarnation: 1}
			began := time.Now()
			got := NewCoordinator(f).Prepare(t.Context(), b, nodeapi.Bluetooth, ps)
			if d := time.Since(began); d > 2*f.timeout {
				t.Errorf("fan-out took %v, want within one limit", d)
			}
			for i, r := range got {
				if r.SpeakerID != ps[i].Target.SpeakerID || r.Outcome != tt.want[i] || (r.Outcome == Done) != (r.Err == nil) {
					t.Errorf("result %d = %+v, want %v", i, r, tt.want[i])
				}
			}
			if req, ok := f.prepared[uuid.UUID{2}]; tt.output != "" && (!ok || req.OutputId != tt.output || req.Volume != 40 || req.Session != b || req.Role != nodeapi.Output) {
				t.Errorf("prepare of 2 = %+v", req)
			}
			if req, ok := f.prepared[uuid.UUID{1}]; ok && req.Role != nodeapi.Capture {
				t.Errorf("prepare of 1 = %+v", req)
			}
			if len(f.listed) != 1 || f.listed[0] != (uuid.UUID{2}) {
				t.Errorf("outputs asked of %v, want only speaker 2", f.listed)
			}
		})
	}
}

// Verifies: NFR-PLAY-001 (compensating stops reach every target, refusals
// are told apart, a cancelled request still compensates)
func TestCoordinatorStop(t *testing.T) {
	f := &fakeNodes{timeout: 200 * time.Millisecond, fail: map[uuid.UUID]error{
		{2}: &nodes.CallError{Kind: nodes.FailNodeError, Code: "cleanup_failed"},
		{3}: errors.New("connection refused"),
	}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got := NewCoordinator(f).Stop(ctx, uuid.UUID{9}, []nodes.Target{target(1), target(2), target(3)})
	want := []Outcome{Done, Refused, Unknown}
	for i, r := range got {
		if r.Outcome != want[i] {
			t.Errorf("stop %d = %+v, want %v", i, r, want[i])
		}
	}
	if len(f.stopped) != 3 {
		t.Errorf("stopped %v", f.stopped)
	}
}

// mediaID is a media client ID of the contract's form, distinct per n.
func mediaID(n byte) string { return strings.Repeat(fmt.Sprintf("%02x", n), 16) }

// The transport names the configured media endpoint, the media client ID
// admission issued per node and the request's own session (IR-AUDIO-002).
//
// Verifies: IR-AUDIO-002, FR-AUDIO-007
func TestPrepareSendsTheTypedTransport(t *testing.T) {
	f := &fakeNodes{timeout: time.Second, outputs: nodes.Outputs{}, prepared: map[uuid.UUID]nodeapi.PrepareSessionRequest{}}
	ps := []Participant{
		{Target: target(1), Role: nodeapi.Output, OutputID: "analog", Volume: 30, MediaClientID: mediaID(1)},
		{Target: target(2), Role: nodeapi.Output, OutputID: "analog", Volume: 30, MediaClientID: mediaID(2)},
		{Target: target(3), Role: nodeapi.Output, OutputID: "analog", Volume: 30, MediaClientID: mediaID(3)},
	}
	b := common.SessionBinding{SessionId: uuid.UUID{9}, RuntimeId: uuid.UUID{8}, Incarnation: 4}
	for _, r := range NewCoordinator(f, WithMedia("fd00::1", 1704)).Prepare(t.Context(), b, nodeapi.File, ps) {
		if r.Outcome != Done {
			t.Fatalf("prepare = %+v", r)
		}
	}
	seen := map[string]bool{}
	for i, p := range ps {
		tr := f.prepared[p.Target.SpeakerID].Transport
		if tr.Engine != nodeapi.Snapcast || tr.EngineVersion != nodeapi.N0310 || tr.Host != "fd00::1" || tr.Port != 1704 {
			t.Errorf("transport %d = %+v", i, tr)
		}
		if tr.Session != b || tr.Session != f.prepared[p.Target.SpeakerID].Session {
			t.Errorf("transport %d session %+v, want the request's %+v", i, tr.Session, b)
		}
		if tr.MediaClientId != p.MediaClientID || seen[tr.MediaClientId] {
			t.Errorf("transport %d does not carry its issued media client ID", i)
		}
		seen[tr.MediaClientId] = true
	}
}

// statusParticipants are four participants with a stored output, for the
// status checks.
func statusParticipants() []Participant {
	ps := make([]Participant, 4)
	for i := range ps {
		ps[i] = Participant{Target: target(byte(i + 1)), Role: nodeapi.Output, OutputID: "analog", Volume: 30, MediaClientID: mediaID(byte(i + 1))}
	}
	return ps
}

// Before each prepare the coordinator reads the node's status: an unpaired
// node is refused as its prepare's 403 would be, a node holding another
// session as its prepare's 409 speaker_busy would be, both without a
// prepare; a node holding this same session (a repeat, here a higher
// incarnation) and an idle node are prepared.
//
// Verifies: NFR-PLAY-001, FR-PLAY-008 (ADR 0075 point 6: getNodeStatus before
// prepareNodeSession)
func TestPrepareReadsTheNodeStatusFirst(t *testing.T) {
	b := common.SessionBinding{SessionId: uuid.UUID{9}, RuntimeId: uuid.UUID{8}, Incarnation: 2}
	other := common.SessionBinding{SessionId: uuid.UUID{7}, RuntimeId: uuid.UUID{8}, Incarnation: 1}
	same := common.SessionBinding{SessionId: b.SessionId, RuntimeId: b.RuntimeId, Incarnation: 1}
	f := &fakeNodes{timeout: time.Second, prepared: map[uuid.UUID]nodeapi.PrepareSessionRequest{}, status: map[uuid.UUID]nodeapi.NodeStatus{
		{1}: {Paired: false, Volume: 40},
		{2}: {Paired: true, Volume: 40, LocalSession: &nodeapi.LocalSession{Session: other, Role: nodeapi.Output, State: nodeapi.Playing}},
		{3}: {Paired: true, Volume: 40, LocalSession: &nodeapi.LocalSession{Session: same, Role: nodeapi.Output, State: nodeapi.Prepared}},
	}}
	ps := statusParticipants()
	got := NewCoordinator(f).Prepare(t.Context(), b, nodeapi.File, ps)

	// The shapes the nodes.Caller gives prepareNodeSession's own refusals (the
	// nodes send no details for either).
	want := []*nodes.CallError{
		{Kind: nodes.FailNodeError, Operation: "prepareNodeSession", Status: 403, Code: "forbidden"},
		{Kind: nodes.FailNodeError, Operation: "prepareNodeSession", Status: 409, Code: "speaker_busy"},
	}
	for i, w := range want {
		var ce *nodes.CallError
		if got[i].Outcome != Refused || !errors.As(got[i].Err, &ce) ||
			ce.Kind != w.Kind || ce.Operation != w.Operation || ce.Status != w.Status || ce.Code != w.Code || ce.Details != nil {
			t.Errorf("result %d = %+v, want Refused with %+v", i, got[i], w)
		}
	}
	for i := 2; i < 4; i++ {
		if got[i].Outcome != Done {
			t.Errorf("result %d = %+v, want Done", i, got[i])
		}
	}
	slices.SortFunc(f.attempted, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	if !slices.Equal(f.attempted, []uuid.UUID{{3}, {4}}) {
		t.Errorf("prepareNodeSession called on %v, want only 3 and 4", f.attempted)
	}
	if len(f.statused) != 4 || len(f.listed) != 0 {
		t.Errorf("status read of %v, outputs listed of %v; want all four status reads and no list", f.statused, f.listed)
	}
}

// PrepareFrom prepares one participant from a status the caller read (the
// rejoin, ADR 0078 point 3): no status read of its own, the same refusals
// and output choice, the media client ID required.
//
// Verifies: FR-PLAY-012, NFR-PLAY-001
func TestPrepareFrom(t *testing.T) {
	b := common.SessionBinding{SessionId: uuid.UUID{9}, RuntimeId: uuid.UUID{8}, Incarnation: 5}
	analog := "analog"
	tests := []struct {
		name    string
		status  nodeapi.NodeStatus
		want    Outcome
		prepare bool
	}{
		{name: "idle node prepared", status: nodeapi.NodeStatus{Paired: true, Volume: 10, SelectedOutputId: &analog}, want: Done, prepare: true},
		{name: "unpaired refused", status: nodeapi.NodeStatus{Paired: false}, want: Refused},
		{name: "another session refused", status: nodeapi.NodeStatus{Paired: true, LocalSession: &nodeapi.LocalSession{Session: common.SessionBinding{SessionId: uuid.UUID{7}}}}, want: Refused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeNodes{timeout: time.Second, prepared: map[uuid.UUID]nodeapi.PrepareSessionRequest{}}
			p := Participant{Target: target(1), Role: nodeapi.Output, Volume: 40, MediaClientID: mediaID(1)}
			err := NewCoordinator(f, WithMedia("motif.local", 1704)).PrepareFrom(t.Context(), b, nodeapi.File, p, tt.status)
			if got := outcomeOf(err); got != tt.want {
				t.Fatalf("outcome = %v (%v), want %v", got, err, tt.want)
			}
			if len(f.statused) != 0 {
				t.Errorf("status read again: %v", f.statused)
			}
			req, ok := f.prepared[uuid.UUID{1}]
			if ok != tt.prepare {
				t.Fatalf("prepared = %v, want %v", ok, tt.prepare)
			}
			if ok && (req.Session != b || req.OutputId != analog || req.Volume != 40 || req.Transport.MediaClientId != mediaID(1) || req.Transport.Port != 1704) {
				t.Errorf("prepare = %+v", req)
			}
		})
	}
	f := &fakeNodes{timeout: time.Second, prepared: map[uuid.UUID]nodeapi.PrepareSessionRequest{}}
	err := NewCoordinator(f).PrepareFrom(t.Context(), b, nodeapi.File, Participant{Target: target(1)}, nodeapi.NodeStatus{Paired: true})
	if !errors.Is(err, ErrNoMediaClientID) || len(f.attempted) != 0 {
		t.Errorf("without a media client ID: %v, attempted %v", err, f.attempted)
	}
}
