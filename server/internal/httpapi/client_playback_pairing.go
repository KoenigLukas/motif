package httpapi

import (
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// pairingEnded applies the outcome the capture node reports for an attempt
// (bluetooth_pairing_ended; FR-AUDIO-002, D-194). paired keeps the attempt
// shown as accepted until the source connects; failed shows it failed until
// its expiry or a newer attempt; expired ends it. An attempt the session does
// not currently hold (unknown, already over, replaced) changes nothing shown;
// a failure still takes back its accepted comparison (FR-AUDIO-024).
func (s *clientServer) pairingEnded(p db.PlaybackSession, capture bool, ev *clientapi.SessionEvent, now time.Time) eventEffect {
	if !capture || p.Source != string(appapi.SourceKindBluetooth) {
		return eventEffect{}
	}
	id, sid := ev.PairingOutcome.AttemptId, store.UUIDOf(p.ID)
	uncompare := func() {}
	if ev.PairingOutcome.Outcome != clientapi.Paired {
		uncompare = s.sessions.NotCompared(sid, id)
	}
	if a, ok := s.sessions.Pairing(sid, now); !ok || a.AttemptID != id {
		return eventEffect{undo: uncompare}
	}
	switch ev.PairingOutcome.Outcome {
	case clientapi.Paired:
		changed, undo := s.sessions.SetPairingStatus(sid, id, playback.PairingPaired, false)
		return eventEffect{changed: changed, undo: undo}
	case clientapi.Failed:
		changed, undo := s.sessions.SetPairingStatus(sid, id, playback.PairingFailed, false)
		return eventEffect{changed: changed, undo: func() { undo(); uncompare() }}
	case clientapi.Expired:
		changed, undo := s.sessions.ClearPairingUndo(sid, id)
		return eventEffect{changed: changed, undo: func() { undo(); uncompare() }}
	}
	return eventEffect{}
}
