package jobs

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Verifies: FR-PLAY-012 and ADR 0078 point 6 (only the documented refusals
// make a member output_fault; stale_incarnation is retried at once; every
// other failure leaves the member recovering), FEAT-043 review D-3 and D-4
func TestRejoinRefusal(t *testing.T) {
	nodeErr := func(op, code string) error {
		return fmt.Errorf("wrapped: %w", &nodes.CallError{Kind: nodes.FailNodeError, Operation: op, Status: 409, Code: code})
	}
	cases := []struct {
		op, code string
		err      error
		want     nodeRefusal
	}{
		{op: "prepareNodeSession", code: "output_unavailable", want: refusalFault},
		{op: "prepareNodeSession", code: "output_unknown", want: refusalFault},
		{op: "prepareNodeSession", code: "media_client_version_mismatch", want: refusalFault},
		{op: "prepareNodeSession", code: "speaker_busy", want: refusalFault},
		{op: "prepareNodeSession", code: "stale_incarnation", want: refusalStale},
		{op: "prepareNodeSession", code: "internal_error", want: refusalNone},
		{op: "prepareNodeSession", code: "validation_failed", want: refusalNone},
		{op: "prepareNodeSession", code: "forbidden", want: refusalNone},
		{op: "stopNodeSession", code: "cleanup_failed", want: refusalFault},
		{op: "stopNodeSession", code: "internal_error", want: refusalFault},
		{op: "stopNodeSession", code: "stale_incarnation", want: refusalNone},
		{op: "stopNodeSession", code: "validation_failed", want: refusalNone},
		{op: "setNodeVolume", code: "internal_error", want: refusalFault},
		{op: "setNodeVolume", code: "speaker_not_idle", want: refusalFault},
		{op: "setNodeVolume", code: "stale_incarnation", want: refusalStale},
		{op: "setNodeVolume", code: "session_not_active", want: refusalNone},
		{op: "prepareNodeSession", err: &nodes.CallError{Kind: nodes.FailUnreachable, Operation: "prepareNodeSession"}, want: refusalNone},
		{op: "setNodeVolume", err: &nodes.CallError{Kind: nodes.FailTimeout, Operation: "setNodeVolume"}, want: refusalNone},
		{op: "stopNodeSession", err: &nodes.CallError{Kind: nodes.FailContractViolation, Operation: "stopNodeSession", Code: "cleanup_failed"}, want: refusalNone},
		{op: "prepareNodeSession", err: errors.New("no media client ID"), want: refusalNone},
	}
	for _, tc := range cases {
		err := tc.err
		if err == nil {
			err = nodeErr(tc.op, tc.code)
		}
		t.Run(fmt.Sprintf("%s %s %v", tc.op, tc.code, err), func(t *testing.T) {
			if got := refusal(tc.op, err); got != tc.want {
				t.Errorf("refusal = %d, want %d", got, tc.want)
			}
		})
	}
}

// Verifies: FR-PLAY-012 and FR-PLAY-013 (the rejoin brings in starting,
// playing, recovering and output_fault members only; NodeReconciler hands
// over the same; ADR 0078 point 3, ADR 0126 point 1)
func TestRejoinable(t *testing.T) {
	for status, want := range map[string]bool{
		"starting": true, "playing": true, "recovering": true, "output_fault": true,
		"stop_unconfirmed": false, "offline": false, "": false,
	} {
		if got := rejoinable(status); got != want {
			t.Errorf("rejoinable(%q) = %t, want %t", status, got, want)
		}
	}
}

// Verifies: FR-PLAY-013 and FR-PLAY-012 (the sweep retries a member that
// stays starting, but calls no node of a normal start whose members play by
// the next sweep; a backoff of the session a speaker left does not hold up
// its new one)
func TestRejoinSweepDue(t *testing.T) {
	speaker, first, second := uuid.New(), uuid.New(), uuid.New()
	now := time.Now()
	live := nodes.NewLiveness(nodes.Options{Timeout: time.Hour})
	live.Beat(speaker, netip.MustParseAddr("127.0.0.1"), true)
	type sweep struct {
		session uuid.UUID
		status  string
		capture bool
		due     bool
	}
	for _, tc := range []struct {
		name   string
		fault  *rejoinFault
		sweeps []sweep
		// unstopped is the session a prepare of the speaker was not undone in.
		unstopped uuid.UUID
	}{
		{name: "started and granted", sweeps: []sweep{{session: first, status: "starting"}, {session: first, status: "playing"}}},
		{name: "stays starting", sweeps: []sweep{{session: first, status: "starting"}, {session: first, status: "starting", due: true}, {session: first, status: "starting", due: true}}},
		{name: "moved while starting", sweeps: []sweep{{session: first, status: "starting"}, {session: second, status: "starting"}, {session: second, status: "starting", due: true}}},
		{name: "starting capture node", sweeps: []sweep{{session: first, status: "starting", capture: true}, {session: first, status: "starting", capture: true}}},
		{name: "recovering", sweeps: []sweep{{session: first, status: "recovering", due: true}}},
		{name: "fault of the node itself", sweeps: []sweep{{session: first, status: "output_fault"}}},
		{name: "backoff runs", fault: &rejoinFault{session: first, next: now.Add(time.Minute)}, sweeps: []sweep{{session: first, status: "output_fault"}}},
		{name: "backoff over", fault: &rejoinFault{session: first, next: now}, sweeps: []sweep{{session: first, status: "output_fault", due: true}}},
		{name: "backoff of the session it left", fault: &rejoinFault{session: first, next: now.Add(time.Minute)}, sweeps: []sweep{{session: second, status: "recovering", due: true}}},
		{name: "not undone", unstopped: first, sweeps: []sweep{{session: first, status: "playing", due: true}, {session: first, status: "starting", due: true}, {session: first, status: "output_fault", due: true}}},
		{name: "not undone, backoff runs", unstopped: first, fault: &rejoinFault{session: first, next: now.Add(time.Minute)}, sweeps: []sweep{{session: first, status: "output_fault"}}},
		{name: "not undone in the session it left", unstopped: first, sweeps: []sweep{{session: second, status: "playing"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRejoiner(RejoinOptions{Liveness: live})
			if tc.fault != nil {
				r.faults[speaker] = *tc.fault
			}
			if tc.unstopped != uuid.Nil {
				r.unstopped[speaker] = unstoppedPrepare{session: tc.unstopped, client: "old"}
			}
			for i, s := range tc.sweeps {
				sid, id := pgtype.UUID{Bytes: s.session, Valid: true}, pgtype.UUID{Bytes: speaker, Valid: true}
				capture := map[pgtype.UUID]pgtype.UUID{sid: {}}
				if s.capture {
					capture[sid] = id
				}
				got := r.due([]db.ListSessionMembersRow{{SessionID: sid, SpeakerID: id, MemberStatus: s.status}}, capture, now)
				if slices.Contains(got, speaker) != s.due {
					t.Errorf("sweep %d: due = %v, want %t", i+1, got, s.due)
				}
			}
		})
	}
}

// Verifies: FR-PLAY-013 (a prepare that was not undone is remembered while its
// session is active, also while the speaker is in no session, and forgotten
// with it, so nothing piles up)
func TestRejoinUnstoppedEndsWithItsSession(t *testing.T) {
	speaker, session := uuid.New(), uuid.New()
	r := NewRejoiner(RejoinOptions{Liveness: nodes.NewLiveness(nodes.Options{Timeout: time.Hour})})
	r.unstopped[speaker] = unstoppedPrepare{session: session, client: "old"}
	r.due(nil, map[pgtype.UUID]pgtype.UUID{{Bytes: session, Valid: true}: {}}, time.Now())
	if len(r.unstopped) != 1 {
		t.Fatal("forgotten while the session is active")
	}
	r.due(nil, nil, time.Now())
	if len(r.unstopped) != 0 {
		t.Error("kept after the session ended")
	}
}
