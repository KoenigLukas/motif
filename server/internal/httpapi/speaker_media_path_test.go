package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
)

// pathNode is a hand-written mediaPathNodes.
type pathNode struct {
	limit     time.Duration
	unpaired  bool
	statusErr *nodes.CallError
	testErr   *nodes.CallError
	result    nodeapi.MediaPathTestResult
	// during runs inside testNodeMediaPath with the request.
	during func(nodeapi.MediaPathTestRequest)
	tests  int
}

func (n *pathNode) Timeout() time.Duration { return n.limit }

func (n *pathNode) GetStatus(context.Context, nodes.Target) (nodeapi.NodeStatus, error) {
	if n.statusErr != nil {
		return nodeapi.NodeStatus{}, n.statusErr
	}
	return nodeapi.NodeStatus{Paired: !n.unpaired}, nil
}

func (n *pathNode) TestMediaPath(_ context.Context, _ nodes.Target, req nodeapi.MediaPathTestRequest) (nodeapi.MediaPathTestResult, error) {
	n.tests++
	if n.during != nil {
		n.during(req)
	}
	if n.testErr != nil {
		return nodeapi.MediaPathTestResult{}, n.testErr
	}
	return n.result, nil
}

// Verifies: NFR-AUDIO-002 (every value of every stage; the stages after a
// failed one are not tested), NFR-AUTH-003 (the test's ID is never logged and
// its record is deleted), CON-AUDIO-001 (release comparison)
func TestMediaPathStages(t *testing.T) {
	fail := func(kind nodes.FailureKind, status int) *nodes.CallError {
		return &nodes.CallError{Kind: kind, Status: status}
	}
	result := func(port nodeapi.MediaPathTestResultMediaPort, version string, stream bool) nodeapi.MediaPathTestResult {
		r := nodeapi.MediaPathTestResult{MediaPort: port, StreamReceived: stream}
		if version != "" {
			r.MediaClientVersion = &version
		}
		return r
	}
	good := result(nodeapi.Reachable, "0.31.0", true)
	covered := [4]map[string]bool{{}, {}, {}, {}}
	for _, tc := range []struct {
		name string
		node pathNode
		// engine is snapserver's release, "" while it does not answer; listed:
		// it lists the client while the node tests.
		engine string
		listed bool
		want   string // controlChannel mediaPort mediaClient engineVersions
	}{
		{"everything works", pathNode{result: good}, "0.31.0", true, "reachable reachable connected match"},
		{"node unreachable", pathNode{statusErr: fail(nodes.FailUnreachable, 0)}, "0.31.0", false, "unreachable not_tested not_tested unknown"},
		{"node silent", pathNode{statusErr: fail(nodes.FailTimeout, 0)}, "0.31.0", false, "timeout not_tested not_tested unknown"},
		{"another node key", pathNode{statusErr: fail(nodes.FailWrongKey, 0)}, "0.31.0", false, "authentication_failed not_tested not_tested unknown"},
		{"server key refused", pathNode{statusErr: fail(nodes.FailNodeError, 401)}, "0.31.0", false, "authentication_failed not_tested not_tested unknown"},
		{"node forbids", pathNode{statusErr: fail(nodes.FailNodeError, 403)}, "0.31.0", false, "authentication_failed not_tested not_tested unknown"},
		{"node not paired", pathNode{unpaired: true}, "0.31.0", false, "authentication_failed not_tested not_tested unknown"},
		{"status breaks the contract", pathNode{statusErr: fail(nodes.FailContractViolation, 200)}, "0.31.0", false, "invalid_answer not_tested not_tested unknown"},
		{"status answers an undocumented error", pathNode{statusErr: fail(nodes.FailNodeError, 409)}, "0.31.0", false, "invalid_answer not_tested not_tested unknown"},
		{"status is rate limited", pathNode{statusErr: fail(nodes.FailNodeError, 429), testErr: fail(nodes.FailNodeError, 429)}, "0.31.0", false, "reachable not_tested not_tested unknown"},
		{"status fails inside the node", pathNode{statusErr: fail(nodes.FailNodeError, 500), testErr: fail(nodes.FailNodeError, 500)}, "0.31.0", false, "reachable not_tested not_tested unknown"},
		{"older node, 404", pathNode{testErr: fail(nodes.FailNodeError, 404)}, "0.31.0", false, "reachable not_tested not_tested unknown"},
		{"older node, 405 without envelope", pathNode{testErr: fail(nodes.FailContractViolation, 405)}, "0.31.0", false, "reachable not_tested not_tested unknown"},
		{"node busy with another test", pathNode{testErr: fail(nodes.FailNodeError, 409)}, "0.31.0", false, "reachable not_tested not_tested unknown"},
		{"node lost during the test", pathNode{testErr: fail(nodes.FailTimeout, 0)}, "0.31.0", false, "timeout not_tested not_tested unknown"},
		{"test breaks the contract", pathNode{testErr: fail(nodes.FailContractViolation, 200)}, "0.31.0", false, "invalid_answer not_tested not_tested unknown"},
		{"port refused", pathNode{result: result(nodeapi.Unreachable, "0.31.0", false)}, "0.31.0", false, "reachable unreachable not_tested match"},
		{"port blocked", pathNode{result: result(nodeapi.Timeout, "0.31.0", false)}, "0.31.0", false, "reachable timeout not_tested match"},
		{"another client release", pathNode{result: result(nodeapi.Reachable, "0.30.0", false)}, "0.31.0", false, "reachable reachable not_tested mismatch"},
		{"another server release", pathNode{result: good}, "0.32.0", true, "reachable reachable not_tested mismatch"},
		{"media client missing", pathNode{result: result(nodeapi.Reachable, "", false)}, "0.31.0", false, "reachable reachable not_tested unknown"},
		{"no stream header", pathNode{result: result(nodeapi.Reachable, "0.31.0", false)}, "0.31.0", true, "reachable reachable not_connected match"},
		{"client not listed", pathNode{result: good}, "0.31.0", false, "reachable reachable not_connected match"},
		{"engine silent", pathNode{result: good}, "", false, "reachable reachable unknown unknown"},
		{"engine silent, another client release", pathNode{result: result(nodeapi.Reachable, "0.30.0", false)}, "", false, "reachable reachable not_tested unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.node.limit = 5 * time.Second
			var id string
			var inTest atomic.Bool
			polled := make(chan struct{}, 100)
			media := newFakeMedia()
			media.testStatus = func(string) (audio.TestStatus, error) {
				if tc.engine == "" {
					return audio.TestStatus{}, errors.New("snapserver down")
				}
				connected := tc.listed && inTest.Load()
				if connected {
					polled <- struct{}{}
				}
				return audio.TestStatus{Version: tc.engine, Connected: connected}, nil
			}
			tc.node.during = func(req nodeapi.MediaPathTestRequest) {
				id = req.MediaClientId
				if req.Host != "media.test" || req.Port != 1704 || !nodeapi.RuleMediaPathTestRequestMediaClientId.MatchString(id) {
					t.Errorf("request %+v", req)
				}
				inTest.Store(true)
				if tc.listed {
					// One answer can be the version read beside the status, which
					// does not count; the second is the watch's own.
					<-polled
					<-polled
				}
			}
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
			res, err := mediaPathTest{
				nodes: &tc.node, engine: media, host: "media.test", port: 1704, now: func() time.Time { return at }, log: log,
				nodeFailed: func(err error) *nodes.CallError { return nodes.CallErrorOf("testSpeakerMediaPath", err) },
			}.run(t.Context(), nodes.Target{SpeakerID: uuid.New()})
			if err != nil {
				t.Fatal(err)
			}
			got := []string{string(res.ControlChannel), string(res.MediaPort), string(res.MediaClient), string(res.EngineVersions)}
			if strings.Join(got, " ") != tc.want {
				t.Errorf("result %v, want %s", got, tc.want)
			}
			for i, v := range got {
				covered[i][v] = true
			}
			if (res.ServerEngineVersion == nil) != (tc.engine == "") || res.ServerEngineVersion != nil && *res.ServerEngineVersion != tc.engine || !res.TestedAt.Equal(at) {
				t.Errorf("server release %v at %v", res.ServerEngineVersion, res.TestedAt)
			}
			if res.NodeEngineVersion != tc.node.result.MediaClientVersion {
				t.Errorf("node release %v", res.NodeEngineVersion)
			}
			if tc.node.tests == 0 {
				if c := media.takeCalls(); len(c) != 0 {
					t.Errorf("media calls %q without a node test", c)
				}
				return
			}
			var calls []string
			waitFor(t, "the record's deletion", func() bool {
				calls = append(calls, media.takeCalls()...)
				return len(calls) == 2
			})
			if !slices.Equal(calls, []string{"test begin " + id, "test end " + id}) {
				t.Errorf("media calls %q", calls)
			}
			if strings.Contains(logs.String(), id) {
				t.Errorf("the ID was logged: %s", logs.String())
			}
		})
	}
	for i, all := range [][]string{appapi.RuleMediaPathTestControlChannelEnum, appapi.RuleMediaPathTestMediaPortEnum, appapi.RuleMediaPathTestMediaClientEnum, appapi.RuleMediaPathTestEngineVersionsEnum} {
		for _, v := range all {
			if !covered[i][v] {
				t.Errorf("no case reaches %q of stage %d", v, i)
			}
		}
	}
}

// Verifies: NFR-AUDIO-002, NFR-PLAY-002 (requests for one speaker share one
// test; a caller that goes away ends only its own wait; a panic is an error)
func TestMediaPathSharedRun(t *testing.T) {
	var p mediaPathTests
	speaker, runs := uuid.New(), atomic.Int32{}
	release := make(chan struct{})
	test := func(ctx context.Context) (appapi.MediaPathTest, error) {
		runs.Add(1)
		<-release
		return appapi.MediaPathTest{MediaPort: "reachable"}, ctx.Err()
	}
	gone, cancel := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() {
		_, err := p.do(gone, discard(), speaker, test)
		first <- err
	}()
	waitFor(t, "the first test", func() bool { return runs.Load() == 1 })
	type answer struct {
		res appapi.MediaPathTest
		err error
	}
	second := make(chan answer, 1)
	go func() {
		res, err := p.do(t.Context(), discard(), speaker, test)
		second <- answer{res, err}
	}()
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled caller: %v", err)
	}
	// Another speaker is not held up.
	if _, err := p.do(t.Context(), discard(), uuid.New(), func(context.Context) (appapi.MediaPathTest, error) { panic("boom") }); err == nil {
		t.Error("a panic gave no error")
	}
	select {
	case a := <-second:
		t.Fatalf("answered before the test ended: %+v", a)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if a := <-second; a.err != nil || a.res.MediaPort != "reachable" || runs.Load() != 1 {
		t.Errorf("joined request: %+v after %d tests", a, runs.Load())
	}
}
