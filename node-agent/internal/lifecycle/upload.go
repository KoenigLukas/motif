package lifecycle

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/logging"
)

// LogQueue is the upload queue of the agent's logs (ADR 0075 point 5).
// *logging.Sink implements it.
type LogQueue interface {
	// Take removes the oldest lines, at most maxLines and maxBytes by
	// logging.Line.Cost, and at least one while any wait.
	Take(maxLines, maxBytes int) []logging.Line
	// Return puts lines that were not stored back in front, in order.
	Return(lines []logging.Line)
	// Dropped is how many lines the queue has dropped since the start.
	Dropped() uint64
}

// Limits of one submission (client-api.yaml LogBatch, FR-OPS-014).
const (
	batchLines = controlclient.MaxLogLines
	// batchBytes keeps the body strictly under 64 KiB: Take's lines cost
	// the body minus the brackets plus one byte.
	batchBytes = controlclient.MaxLogBodyBytes - 1 - controlclient.LogBatchOverhead
	// budgetWindow and budgetSends: at most budgetSends submissions in any
	// budgetWindow, the server's 20 a minute.
	budgetWindow = time.Minute
	budgetSends  = controlclient.LogSubmissionsPerMinute
)

// uploader ships the queue through uploadNodeLogs. Only Run's goroutine
// uses it.
type uploader struct {
	logs LogQueue
	// quiet logs the upload failures: to standard output and the ring, never
	// into the queue, so a failure does not feed the next upload.
	quiet *slog.Logger
	// log is the lifecycle's logger; its lines are queued.
	log *slog.Logger

	maxLines, maxBytes int
	// sends are the start times of the submissions in the last window,
	// oldest first. A sliding window, not a token bucket: a full bucket
	// plus its refill would exceed 20 in one minute.
	sends       []time.Time
	pausedUntil time.Time
	reported    uint64 // Dropped already warned about
}

func newUploader(logs LogQueue, log *slog.Logger) *uploader {
	return &uploader{
		logs: logs, log: log, quiet: logging.WithoutUpload(log),
		maxLines: batchLines, maxBytes: batchBytes,
	}
}

// allow reports whether a submission at now stays within the budget.
func (u *uploader) allow(now time.Time) bool {
	cut := now.Add(-budgetWindow)
	i := 0
	for i < len(u.sends) && !u.sends[i].After(cut) {
		i++
	}
	u.sends = u.sends[i:]
	return len(u.sends) < budgetSends
}

// warnDrops logs one warning when the queue dropped lines since the last
// one. The warning is queued like any line; the drop it may cause itself is
// not warned about again.
func (u *uploader) warnDrops() {
	d := u.logs.Dropped()
	if d <= u.reported {
		return
	}
	u.log.Warn(fmt.Sprintf("%d log lines dropped", d-u.reported), "droppedTotal", d)
	u.reported = u.logs.Dropped()
}

// shrink halves the batch limits below the refused batch (floor one line).
func (u *uploader) shrink(batch []logging.Line) {
	cost := 0
	for _, l := range batch {
		cost += l.Cost()
	}
	u.maxLines = max(1, len(batch)/2)
	u.maxBytes = max(1, cost/2)
}

// grow doubles the batch limits back toward the contract's.
func (u *uploader) grow() {
	u.maxLines = min(batchLines, u.maxLines*2)
	u.maxBytes = min(batchBytes, u.maxBytes*2)
}

// uploadLogs runs after a successful heartbeat (ADR 0075 point 5): while
// the node is paired it sends batches until the queue is empty, the budget
// is spent, a submission fails or next (the next heartbeat's start) comes.
// Every call is bounded by the time left until next, so the upload never
// delays the next heartbeat. Lines of a submission that was not stored go
// back to the queue; 413 halves the batch, 429 pauses until Retry-After,
// a 400 drops the batch and a single line refused with 413 is dropped (both
// warn without queueing, so a bad batch cannot block the queue), and any
// other failure waits for the next heartbeat. 401 and 404 are left to
// the heartbeat, which handles a revoked or removed node.
func (l *Lifecycle) uploadLogs(ctx context.Context, api API, cred string, next time.Time) {
	u := l.up
	if u == nil || cred == "" {
		return
	}
	if st := l.Current(); !st.Paired || st.NeedsSetup {
		return
	}
	u.warnDrops()
	if l.clock.Now().Before(u.pausedUntil) {
		return
	}
	for ctx.Err() == nil {
		now := l.clock.Now()
		left := next.Sub(now)
		if left <= 0 || !u.allow(now) {
			return
		}
		batch := u.logs.Take(u.maxLines, u.maxBytes)
		if len(batch) == 0 {
			return
		}
		u.sends = append(u.sends, now)
		cctx, cancel := context.WithTimeout(ctx, left)
		err := api.UploadLogs(cctx, cred, toWire(batch))
		cancel()
		if err == nil {
			u.grow()
			continue
		}
		if controlclient.IsTooLarge(err) {
			if len(batch) == 1 {
				// One line the server never stores would block the queue. The
				// warning is not queued: it could be refused in turn.
				u.quiet.Warn("1 log line dropped: the server refused it as too large")
				continue
			}
			u.logs.Return(batch)
			u.shrink(batch)
			u.quiet.Debug("log upload too large, sending smaller batches", "lines", len(batch), "err", err)
			continue
		}
		if _, status, ok := controlclient.StatusOf(err); ok && status == http.StatusBadRequest {
			// A batch the server calls malformed would be refused forever and
			// block the queue; it is dropped, and the warning is not queued.
			u.quiet.Warn("log lines dropped: the server refused the batch as invalid", "lines", len(batch), "err", err)
			continue
		}
		u.logs.Return(batch)
		if d, ok := controlclient.RetryAfterOf(err); ok {
			u.pausedUntil = l.clock.Now().Add(d)
			u.quiet.Debug("log upload rate limited, pausing", "retryAfter", d.String(), "err", err)
			return
		}
		u.quiet.Debug("log upload failed, retrying after the next heartbeat", "err", err)
		return
	}
}

// toWire converts queued lines for the client; the two types have the
// same fields.
func toWire(ls []logging.Line) []controlclient.LogLine {
	out := make([]controlclient.LogLine, len(ls))
	for i, l := range ls {
		out[i] = controlclient.LogLine(l)
	}
	return out
}
