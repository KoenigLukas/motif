//go:build integration

package httpapi

import (
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// The review fixes D-6 to D-8 of FEAT-040.9 (transport and natural end)
// against real PostgreSQL.

// Verifies: FR-AUDIO-017 (a pause whose store fails after the engine paused
// ends the session as a source failure at once: the failed transaction is
// rolled back before mediaLost, so failSource does not wait on its row lock
// until store.QueryTimeout; review D-8 of FEAT-040.9)
func TestTransportStoreFailureRollsBackFirstWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEndsFixture(t, 4*time.Second, 4*time.Second)
	f.rdb.exec(`CREATE FUNCTION refuse_pause() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused pause'; END $$`)
	f.rdb.exec(`CREATE TRIGGER refuse_pause BEFORE UPDATE ON playback_sessions FOR EACH ROW WHEN (NEW.source_status = 'paused') EXECUTE FUNCTION refuse_pause()`)
	began := time.Now()
	checkAnswer(t, f.transport("pause", f.s.ID, f.incarnation(f.s.ID), f.bert), 500, errcode.InternalError)
	if took := time.Since(began); took > store.QueryTimeout/2 {
		t.Errorf("the failed pause answered after %s", took)
	}
	if c := f.sessionCount(); c != 0 {
		t.Errorf("sessions after the lost media = %d", c)
	}
}
