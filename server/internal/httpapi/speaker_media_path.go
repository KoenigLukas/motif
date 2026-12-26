package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

func init() { implementApp("testSpeakerMediaPath") }

// The media path test of a speaker (testSpeakerMediaPath; NFR-AUDIO-002,
// D-214, D-239, ADR 0120): the control channel (getNodeStatus), then the
// node's own test (testNodeMediaPath) while the server watches the media
// server for the test's client.

const (
	// mediaPathPoll is how often the media server is asked for the test's
	// client while the node tests.
	mediaPathPoll = 250 * time.Millisecond
	// mediaPathStatus bounds one of these calls.
	mediaPathStatus = time.Second
	// mediaPathForget bounds the deletion of the client's record, which runs
	// after the answer.
	mediaPathForget = 10 * time.Second
	// maxEngineVersion is the length of MediaPathTest.serverEngineVersion.
	maxEngineVersion = 64
)

func (e apiError) VisitTestSpeakerMediaPathResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitTestSpeakerMediaPathResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// mediaPathEngine is what the media path test needs of the media server
// (audio.Manager).
type mediaPathEngine interface {
	// BeginTest registers the test's client, so the reconcile leaves it alone.
	BeginTest(mediaClientID string)
	// TestStatus is the media server's version and whether it lists the
	// client as connected.
	TestStatus(ctx context.Context, mediaClientID string) (audio.TestStatus, error)
	// EndTest deletes the client's record and forgets the client.
	EndTest(ctx context.Context, mediaClientID string) error
}

// mediaPathNodes is what the test needs of the nodes (nodes.Caller).
type mediaPathNodes interface {
	Timeout() time.Duration
	GetStatus(ctx context.Context, t nodes.Target) (nodeapi.NodeStatus, error)
	TestMediaPath(ctx context.Context, t nodes.Target, req nodeapi.MediaPathTestRequest) (nodeapi.MediaPathTestResult, error)
}

// TestSpeakerMediaPath tests an adopted speaker's media path
// (testSpeakerMediaPath). The router has admitted an administrator only (rule
// admin). An offline speaker is tested too, and no failure of a stage is an
// error answer. A request while a test of the speaker runs gets that test's
// result.
func (s *appServer) TestSpeakerMediaPath(ctx context.Context, req appapi.TestSpeakerMediaPathRequestObject) (appapi.TestSpeakerMediaPathResponseObject, error) {
	const op = "testSpeakerMediaPath"
	if s.queries == nil {
		return errNotFound, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	t, answer, ok := s.speakerTarget(dctx, op, pgtype.UUID{Bytes: req.SpeakerId, Valid: true})
	if !ok {
		return answer, nil
	}
	cancel()
	res, err := s.mediaPaths.do(ctx, s.log, t.SpeakerID, func(ctx context.Context) (appapi.MediaPathTest, error) {
		return mediaPathTest{
			nodes: s.nodeCaller, engine: s.media, host: s.audio.MediaHost, port: s.audio.MediaPort,
			now: s.now, log: s.log,
			nodeFailed: func(err error) *nodes.CallError { return s.logNodeFailure(ctx, op, t.SpeakerID, err) },
		}.run(ctx, t)
	})
	if err != nil {
		if ctx.Err() == nil {
			s.log.LogAttrs(ctx, slog.LevelError, "media path test failed", slog.String("speaker_id", t.SpeakerID.String()), slog.String("error", err.Error()))
		}
		return apiError{code: errcode.InternalError, msg: "The media path could not be tested."}, nil
	}
	return jsonOK{body: res}, nil
}

// mediaPathTests are the running tests by speaker. The zero value is ready.
type mediaPathTests struct {
	mu      sync.Mutex
	running map[uuid.UUID]*mediaPathRun
}

type mediaPathRun struct {
	done chan struct{} // closed once res and err are set
	res  appapi.MediaPathTest
	err  error
}

// do joins the running test of the speaker or starts test, and waits for its
// result. The test runs without ctx's cancellation, so a caller that goes
// away ends only its own wait.
func (p *mediaPathTests) do(ctx context.Context, log *slog.Logger, speaker uuid.UUID, test func(context.Context) (appapi.MediaPathTest, error)) (appapi.MediaPathTest, error) {
	p.mu.Lock()
	r := p.running[speaker]
	if r == nil {
		r = &mediaPathRun{done: make(chan struct{})}
		if p.running == nil {
			p.running = map[uuid.UUID]*mediaPathRun{}
		}
		p.running[speaker] = r
		tctx := context.WithoutCancel(ctx)
		go func() {
			r.err = supervise.Recover(log, "media path test", func() (err error) {
				r.res, err = test(tctx)
				return err
			})
			p.mu.Lock()
			delete(p.running, speaker)
			p.mu.Unlock()
			close(r.done)
		}()
	}
	p.mu.Unlock()
	select {
	case <-r.done:
		return r.res, r.err
	case <-ctx.Done():
		return appapi.MediaPathTest{}, ctx.Err()
	}
}

// mediaPathTest is one test.
type mediaPathTest struct {
	nodes  mediaPathNodes
	engine mediaPathEngine
	// host and port are the media endpoint of SessionTransport.
	host string
	port int
	now  func() time.Time
	log  *slog.Logger
	// nodeFailed logs a failed node call and returns it as a CallError.
	nodeFailed func(error) *nodes.CallError
}

// run tests the stages in order, bounded by two node-call limits. The random
// media client ID is never admitted to a session and never logged.
func (p mediaPathTest) run(ctx context.Context, t nodes.Target) (appapi.MediaPathTest, error) {
	id, err := newMediaClientID()
	if err != nil {
		return appapi.MediaPathTest{}, err
	}
	rctx, cancel := context.WithTimeout(ctx, 2*p.nodes.Timeout())
	defer cancel()

	// The media server's version is read beside the node's status, so it is
	// in the result also when the node cannot be reached.
	watch := &engineWatch{engine: p.engine, id: id, log: p.log}
	first := make(chan struct{})
	go func() {
		defer close(first)
		watch.guard(func() { watch.poll(rctx) })
	}()

	out := appapi.MediaPathTest{
		ControlChannel: p.controlChannel(rctx, t),
		MediaPort:      appapi.MediaPathTestMediaPortNotTested,
		MediaClient:    appapi.MediaPathTestMediaClientNotTested,
		EngineVersions: appapi.MediaPathTestEngineVersionsUnknown,
	}
	var node *nodeapi.MediaPathTestResult
	answered, seen := false, false
	if out.ControlChannel == appapi.MediaPathTestControlChannelReachable {
		p.engine.BeginTest(id)
		defer func() { go p.forget(context.WithoutCancel(ctx), id) }()
		stop := watch.start(rctx)
		out.ControlChannel, node = p.nodeTest(rctx, t, id)
		answered, seen = stop()
	}
	<-first

	server := watch.serverVersion()
	if server != "" {
		out.ServerEngineVersion = &server
	}
	if node != nil {
		out.MediaPort = appapi.MediaPathTestMediaPort(node.MediaPort)
		out.NodeEngineVersion = node.MediaClientVersion
		out.EngineVersions = compareEngines(server, node.MediaClientVersion)
		out.MediaClient = mediaClientResult(*node, out.EngineVersions, answered, seen)
	}
	out.TestedAt = p.now().UTC()
	return out, nil
}

// controlChannel is the result of getNodeStatus. A node that says it is not
// paired holds no credential and refuses every other call.
func (p mediaPathTest) controlChannel(ctx context.Context, t nodes.Target) appapi.MediaPathTestControlChannel {
	st, err := p.nodes.GetStatus(ctx, t)
	switch {
	case err != nil:
		ce := p.nodeFailed(err)
		ch := channelFailure(ce)
		// Of the refusals only 429 and 500 are documented for getNodeStatus,
		// as for every operation: such a node is reached.
		if ch == appapi.MediaPathTestControlChannelReachable && ce.Status != http.StatusTooManyRequests && ce.Status != http.StatusInternalServerError {
			return appapi.MediaPathTestControlChannelInvalidAnswer
		}
		return ch
	case !st.Paired:
		return appapi.MediaPathTestControlChannelAuthenticationFailed
	}
	return appapi.MediaPathTestControlChannelReachable
}

// nodeTest runs testNodeMediaPath. A nil result leaves the media stages not
// tested: the call failed (the control channel then says how), the node's
// software does not know the operation (404, 405), or the node refused the
// test, as with 409 speaker_busy while another server's or an earlier test
// still runs on it. A refusal arrived over a working control channel and says
// nothing about the media path, so the channel stays reachable.
func (p mediaPathTest) nodeTest(ctx context.Context, t nodes.Target, id string) (appapi.MediaPathTestControlChannel, *nodeapi.MediaPathTestResult) {
	res, err := p.nodes.TestMediaPath(ctx, t, nodeapi.MediaPathTestRequest{Host: p.host, Port: p.port, MediaClientId: id})
	if err == nil {
		return appapi.MediaPathTestControlChannelReachable, &res
	}
	ce := p.nodeFailed(err)
	if ce.Status == http.StatusNotFound || ce.Status == http.StatusMethodNotAllowed {
		return appapi.MediaPathTestControlChannelReachable, nil
	}
	return channelFailure(ce), nil
}

// forget deletes the test client's record.
func (p mediaPathTest) forget(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(ctx, mediaPathForget)
	defer cancel()
	_ = supervise.Recover(p.log, "media path test cleanup", func() error {
		if err := p.engine.EndTest(ctx, id); err != nil {
			// The reconcile deletes the record once snapserver answers again.
			p.log.LogAttrs(ctx, slog.LevelWarn, "media path test client not deleted", slog.String("error", err.Error()))
		}
		return nil
	})
}

// channelFailure is the control channel's result of a failed node call; a
// documented refusal other than 401 and 403 means it works.
func channelFailure(ce *nodes.CallError) appapi.MediaPathTestControlChannel {
	switch {
	case ce.Kind == nodes.FailTimeout:
		return appapi.MediaPathTestControlChannelTimeout
	case ce.Kind == nodes.FailWrongKey, ce.Status == http.StatusUnauthorized, ce.Status == http.StatusForbidden:
		return appapi.MediaPathTestControlChannelAuthenticationFailed
	case ce.Kind == nodes.FailContractViolation:
		return appapi.MediaPathTestControlChannelInvalidAnswer
	case ce.Kind == nodes.FailNodeError:
		return appapi.MediaPathTestControlChannelReachable
	}
	return appapi.MediaPathTestControlChannelUnreachable
}

// compareEngines compares the media server's release ("": it did not answer)
// with the node's media client's.
func compareEngines(server string, node *string) appapi.MediaPathTestEngineVersions {
	switch {
	case server == "" || node == nil:
		return appapi.MediaPathTestEngineVersionsUnknown
	case server != *node:
		return appapi.MediaPathTestEngineVersionsMismatch
	}
	return appapi.MediaPathTestEngineVersionsMatch
}

// mediaClientResult combines both ends: whether the media server answered
// during the node's test and saw the client connected, and whether the client
// received the stream header. The node runs its client only with a reachable
// port and the required release.
func mediaClientResult(node nodeapi.MediaPathTestResult, versions appapi.MediaPathTestEngineVersions, answered, seen bool) appapi.MediaPathTestMediaClient {
	v := node.MediaClientVersion
	switch {
	case node.MediaPort != nodeapi.Reachable, v == nil || *v != audio.RequiredVersion, versions == appapi.MediaPathTestEngineVersionsMismatch:
		return appapi.MediaPathTestMediaClientNotTested
	case !answered:
		return appapi.MediaPathTestMediaClientUnknown
	case seen && node.StreamReceived:
		return appapi.MediaPathTestMediaClientConnected
	}
	return appapi.MediaPathTestMediaClientNotConnected
}

// engineWatch asks the media server for the test's client.
type engineWatch struct {
	engine mediaPathEngine
	id     string
	log    *slog.Logger

	mu      sync.Mutex
	version string
}

// guard runs fn, a goroutine's body: a panic counts as no answer of the media
// server (ADR 0110).
func (w *engineWatch) guard(fn func()) {
	_ = supervise.Recover(w.log, "media path test watch", func() error {
		fn()
		return nil
	})
}

func (w *engineWatch) serverVersion() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.version
}

// poll asks once; ok is false when the media server did not answer.
func (w *engineWatch) poll(ctx context.Context) (connected, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, mediaPathStatus)
	defer cancel()
	st, err := w.engine.TestStatus(ctx, w.id)
	if err != nil {
		return false, false
	}
	if n := utf8.RuneCountInString(st.Version); n >= 1 && n <= maxEngineVersion {
		w.mu.Lock()
		w.version = st.Version
		w.mu.Unlock()
	}
	return st.Connected, true
}

// start asks at once and then every mediaPathPoll until stop, which lets the
// call under way finish and reports whether any was answered and any saw the
// client connected.
func (w *engineWatch) start(ctx context.Context) (stop func() (answered, seen bool)) {
	quit, done := make(chan struct{}), make(chan struct{})
	var answered, seen bool
	go func() {
		defer close(done)
		w.guard(func() {
			tick := time.NewTicker(mediaPathPoll)
			defer tick.Stop()
			for {
				connected, ok := w.poll(ctx)
				answered, seen = answered || ok, seen || connected
				select {
				case <-quit:
					return
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
		})
	}()
	return func() (bool, bool) {
		close(quit)
		<-done
		return answered, seen
	}
}
