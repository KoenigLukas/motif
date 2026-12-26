package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// Limits of FR-OPS-014 and the schemas (client-api.yaml `LogBatch`).
const (
	maxSubmissionBytes   = 64 << 10 // a submission over this is 413
	submissionsPerMinute = 20       // more per minute is 429
	maxLineText          = clientapi.RuleNodeLogLineTextMaxLength
	maxBatchLines        = clientapi.RuleLogBatchLinesMaxItems
	maxKeptLines         = 2000 // lines readNodeLogs can serve
	maxPendingLines      = 5000 // lines waiting for upload; the oldest are dropped
)

type logLine struct {
	seq   int
	at    time.Time
	level string
	text  string
}

// wireLine and wireBatch are the JSON of client-api.yaml `NodeLogLine` and
// `LogBatch`.
type wireLine struct {
	LoggedAt time.Time `json:"loggedAt"`
	Level    string    `json:"level"`
	Text     string    `json:"text"`
}

type wireBatch struct {
	Lines []wireLine `json:"lines"`
}

// logLocked records one line of the node's own log (FR-OPS-013). Callers never
// pass credentials or pairing codes (NFR-OPS-002).
func (n *Node) logLocked(level, text string) {
	if r := []rune(text); len(r) > maxLineText {
		text = string(r[:maxLineText])
	}
	n.logSeq++
	l := logLine{seq: n.logSeq, at: time.Now().UTC(), level: level, text: text}
	n.lines = append(n.lines, l)
	if len(n.lines) > maxKeptLines {
		n.lines = append([]logLine(nil), n.lines[len(n.lines)-maxKeptLines:]...)
	}
	n.pending = append(n.pending, l)
	if len(n.pending) > maxPendingLines {
		n.pending = append([]logLine(nil), n.pending[len(n.pending)-maxPendingLines:]...)
	}
}

func encodeBatch(lines []wireLine) []byte {
	b, _ := json.Marshal(wireBatch{Lines: lines}) // plain strings and times: cannot fail
	return b
}

// nextBatchLocked takes the oldest pending lines that fit one submission:
// at most maxBatchLines, the node's current batch limit, and 63 KiB encoded.
func (n *Node) nextBatchLocked() []logLine {
	limit := min(maxBatchLines, n.batchMax)
	size := len(encodeBatch(nil))
	var out []logLine
	for _, l := range n.pending {
		if len(out) >= limit {
			break
		}
		one, _ := json.Marshal(wireLine{LoggedAt: l.at, Level: l.level, Text: l.text})
		if size+len(one)+1 > maxSubmissionBytes-1024 && len(out) > 0 {
			break
		}
		size += len(one) + 1
		out = append(out, l)
	}
	return out
}

func toWire(ls []logLine) []wireLine {
	out := make([]wireLine, len(ls))
	for i, l := range ls {
		out[i] = wireLine{LoggedAt: l.at, Level: l.level, Text: l.text}
	}
	return out
}

// bearer returns the request editor that adds the node credential. A
// wrong_credential or no_credential rule for op changes it (one call); the
// kind applied is returned for the journal.
func (n *Node) bearer(op, credential string) (clientapi.RequestEditorFn, string) {
	f, ok := n.takeFault(op, simclient.FaultWrongCredential, simclient.FaultNoCredential)
	switch {
	case ok && f.Kind == simclient.FaultNoCredential:
		return func(context.Context, *http.Request) error { return nil }, f.Kind
	case ok:
		credential = strings.Repeat("B", len(credential))
	}
	kind := ""
	if ok {
		kind = f.Kind
	}
	return func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+credential)
		return nil
	}, kind
}

// budgetOK reports whether another submission stays within the node's own
// 20-per-minute budget, and counts it. A minute is real time, not scaled by the interval unit.
func (n *Node) budgetOK(force bool) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now()
	cut := now.Add(-time.Minute)
	kept := n.logSends[:0]
	for _, t := range n.logSends {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	n.logSends = kept
	if !force && len(n.logSends) >= submissionsPerMinute {
		return false
	}
	n.logSends = append(n.logSends, now)
	return true
}

// uploadLogs ships pending lines through uploadNodeLogs (FR-OPS-013,
// FR-OPS-014): one submission of at most 64 KiB per period, within 20 per
// minute, with the credential bearer. A failure keeps the lines and retries at
// the next period; 413 halves the batch, 429 waits for Retry-After.
func (n *Node) uploadLogs(ctx context.Context, s snap) {
	const op = "uploadNodeLogs"
	n.mu.Lock()
	has := len(n.pending) > 0
	wait := time.Now().Before(n.retryAfter)
	n.mu.Unlock()

	if n.hasFault(op, simclient.FaultLogBurst) {
		if f, ok := n.takeFault(op, simclient.FaultLogBurst); ok {
			n.logBurst(ctx, s, f.Kind)
		}
		return
	}
	oversize := n.hasFault(op, simclient.FaultOversizeLogs)
	if (!has && !oversize) || (wait && !oversize) {
		return
	}
	if !oversize && !n.budgetOK(false) {
		return
	}
	var f simclient.Fault
	if oversize {
		f, _ = n.takeFault(op, simclient.FaultOversizeLogs)
		n.budgetOK(true)
	}
	bearer, credFault := n.bearer(op, s.credential)
	n.mu.Lock()
	batch := n.nextBatchLocked()
	n.mu.Unlock()
	lines := toWire(batch)
	kind := credFault
	if oversize {
		kind = f.Kind
		filler := strings.Repeat("x", maxLineText)
		for len(encodeBatch(lines)) <= maxSubmissionBytes {
			lines = append(lines, wireLine{LoggedAt: time.Now().UTC(), Level: "debug", Text: filler})
		}
	}
	if len(lines) == 0 {
		return
	}
	status, retry := n.sendLogs(ctx, s, lines, kind, bearer)
	n.afterUpload(status, retry, batch, oversize)
}

// sendLogs posts one submission and returns the status (0 without an answer)
// and the Retry-After header.
func (n *Node) sendLogs(ctx context.Context, s snap, lines []wireLine, fault string, bearer clientapi.RequestEditorFn) (int, string) {
	body := encodeBatch(lines)
	var retry string
	status, _ := n.callF(ctx, s, "uploadNodeLogs", fault, func(c context.Context) (int, error) {
		r, err := s.client.UploadNodeLogsWithBodyWithResponse(c, "application/json", bytes.NewReader(body), bearer)
		if err != nil {
			return 0, err
		}
		retry = r.HTTPResponse.Header.Get("Retry-After")
		return r.StatusCode(), nil
	})
	return status, retry
}

func (n *Node) afterUpload(status int, retry string, batch []logLine, oversize bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case status == http.StatusNoContent && len(batch) > 0:
		last := batch[len(batch)-1].seq
		i := 0
		for i < len(n.pending) && n.pending[i].seq <= last {
			i++
		}
		n.pending = append([]logLine(nil), n.pending[i:]...)
	case status == http.StatusRequestEntityTooLarge && !oversize:
		n.batchMax = max(1, len(batch)/2)
	case status == http.StatusTooManyRequests:
		secs, err := strconv.Atoi(retry)
		if err != nil || secs < 1 {
			secs = 60
		}
		n.retryAfter = time.Now().Add(time.Duration(secs) * time.Second)
	}
}

// logBurst sends more than 20 submissions at once (the log_burst fault), each
// with one line, to provoke 429 (FR-OPS-014).
func (n *Node) logBurst(ctx context.Context, s snap, kind string) {
	for i := 1; i <= submissionsPerMinute+1; i++ {
		if ctx.Err() != nil {
			return
		}
		n.budgetOK(true)
		bearer, _ := n.bearer("uploadNodeLogs", s.credential)
		line := wireLine{LoggedAt: time.Now().UTC(), Level: "debug", Text: fmt.Sprintf("log burst %d", i)}
		n.sendLogs(ctx, s, []wireLine{line}, kind, bearer)
	}
}

// readLines returns the newest limit lines, oldest first (readNodeLogs).
func (n *Node) readLines(limit int) []wireLine {
	n.mu.Lock()
	defer n.mu.Unlock()
	ls := n.lines
	if len(ls) > limit {
		ls = ls[len(ls)-limit:]
	}
	return toWire(ls)
}
