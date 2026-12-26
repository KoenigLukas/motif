package session

import (
	"context"
	"crypto/sha256"
	"net/http"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

// The cover of the phone's song (FR-AUDIO-023, FR-PLAY-007, ADR 0125). Once
// the server acknowledged a song, its picture is fetched by the handle the
// phone names now, held for coverSettle, and uploaded with the song's
// trackId if song and handle are still the same: a phone answers an old
// handle with the next song's picture for a moment. A missing or refused
// cover is no fault. Handles, pictures and their sizes never go to a log.

const (
	coverSettle        = 500 * time.Millisecond
	coverUploadTimeout = 10 * time.Second // both attempts together
)

// CoverFetcher fetches the picture of a cover handle from the phone;
// *bluetooth.Covers implements it. It returns once ctx ends.
type CoverFetcher interface {
	Fetch(ctx context.Context, handle string) ([]byte, error)
}

// CoverUploader is the Client API side of the covers, implemented by an
// Authority that can upload them.
type CoverUploader interface {
	UploadBluetoothCover(ctx context.Context, credential string, sessionID, runtimeID, trackID common.Id, picture []byte) error
}

// coverKey is the song and the handle a transfer is for.
type coverKey struct {
	track  common.Id
	handle string
}

// sentCover is a picture handed over for a song.
type sentCover struct {
	track common.Id
	sum   [sha256.Size]byte
}

// coverJob is the one transfer in flight: a fetch with its settle time, or
// an upload. Its goroutine sends on done once: the picture it fetched or the
// server took, else nil.
type coverJob struct {
	key       coverKey
	cancel    context.CancelFunc
	done      chan []byte
	cancelled bool
	upload    *sentCover // nil while fetching
}

// trackAcked records that the server took the song id of the session.
func (m *Manager) trackAcked(sessionID, id common.Id) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sess; s != nil && s.capture != nil && s.binding.SessionId == sessionID {
		s.capture.ackedTrack = id
		s.capture.poke()
	}
}

// wantedCover is the transfer that should be done now, zero for none.
func (r *captureRun) wantedCover() coverKey {
	if !r.connected || r.failed || r.m.cfg.Covers == nil || r.handle == "" || r.trackID == (common.Id{}) {
		return coverKey{}
	}
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	if r.c.ackedTrack != r.trackID {
		return coverKey{}
	}
	return coverKey{track: r.trackID, handle: r.handle}
}

// steerCover cancels a transfer whose song or handle is gone and starts the
// wanted one, one at a time.
func (r *captureRun) steerCover() {
	want := r.wantedCover()
	if j := r.job; j != nil {
		if j.key != want && !j.cancelled {
			j.cancelled = true
			j.cancel()
		}
		return
	}
	if want != (coverKey{}) && want != r.coverDone {
		r.fetchCover(want)
	}
}

// coverResult is the channel of the transfer in flight, nil without one.
func (r *captureRun) coverResult() <-chan []byte {
	if r.job == nil {
		return nil
	}
	return r.job.done
}

func (r *captureRun) startCoverJob(key coverKey, upload *sentCover, run func(context.Context) []byte) {
	ctx, cancel := context.WithCancel(r.ctx)
	j := &coverJob{key: key, cancel: cancel, done: make(chan []byte, 1), upload: upload}
	r.job = j
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		j.done <- run(ctx)
	}()
}

func (r *captureRun) fetchCover(key coverKey) {
	clock, covers := r.m.clock, r.m.cfg.Covers
	r.startCoverJob(key, nil, func(ctx context.Context) []byte {
		picture, err := covers.Fetch(ctx, key.handle)
		if err != nil {
			return nil
		}
		t := clock.TimerAt(clock.Now().Add(coverSettle))
		defer t.Stop()
		select {
		case <-t.C():
			return picture
		case <-ctx.Done():
			return nil
		}
	})
}

// onCover takes the end of the transfer in flight.
func (r *captureRun) onCover(picture []byte) {
	j := r.job
	r.job = nil
	j.cancel()
	if j.cancelled || r.ctx.Err() != nil {
		return
	}
	if j.upload != nil {
		// Failed or not, this handle is not sent again. Only a picture the
		// server took counts for the next handle.
		r.coverDone = j.key
		if picture != nil {
			r.sent = *j.upload
		}
		return
	}
	// A change of song or handle may wait beside the fetched picture: it
	// is taken first.
	r.drainEvents()
	if r.wantedCover() != j.key {
		return
	}
	up, ok := r.m.cfg.Authority.(CoverUploader)
	next := sentCover{track: j.key.track, sum: sha256.Sum256(picture)}
	if !ok || len(picture) == 0 || next == r.sent {
		r.coverDone = j.key
		return
	}
	r.uploadCover(up, j.key, &next, picture)
}

func (r *captureRun) drainEvents() {
	for {
		select {
		case ev, ok := <-r.events:
			if !ok {
				r.events = nil
				return
			}
			r.onEvent(ev)
		default:
			return
		}
	}
}

// uploadCover sends the picture, once more after a network failure or a
// 5xx. A refusal is dropped.
func (r *captureRun) uploadCover(up CoverUploader, key coverKey, next *sentCover, picture []byte) {
	m, session, sid := r.m, r.s.req.Session, r.sid
	r.startCoverJob(key, next, func(ctx context.Context) []byte {
		ctx, cancel := withClockDeadline(ctx, m.clock, m.clock.Now().Add(coverUploadTimeout))
		defer cancel()
		for attempt := 1; ; attempt++ {
			err := up.UploadBluetoothCover(ctx, m.cfg.Credential(), session.SessionId, session.RuntimeId, key.track, picture)
			if err == nil {
				return picture
			}
			_, status, answered := controlclient.StatusOf(err)
			if attempt > 1 || ctx.Err() != nil || answered && status < http.StatusInternalServerError {
				m.log.Debug("capture: the cover was not taken", "session", sid, "error", err)
				return nil
			}
		}
	})
}
