//go:build integration

package httpapi

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

// Verifies: BUG-005 (two room deletions racing two crosswise updateSpeaker
// moves deadlocked in PostgreSQL, SQLSTATE 40P01, and one request answered
// 500), NFR-ROOM-001 (a deleted room leaves no member behind). Each round
// deletes rooms one and two while speaker A moves from one to two and B from
// two to one, all four requests released together. Every request must answer
// without a server error, and both speakers end without a room.
func TestRoomDeletesRaceCrosswiseSpeakerMovesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	client := newClient(t, f.srv, "")
	const rounds = 30
	for round := range rounds {
		r1 := d.room(fmt.Sprintf("Race one %d", round))
		r2 := d.room(fmt.Sprintf("Race two %d", round))
		a := d.speaker(fmt.Sprintf("Race A %d", round), "adopted", r1)
		b := d.speaker(fmt.Sprintf("Race B %d", round), "adopted", r2)
		for _, p := range [][2]pgtype.UUID{{r1, a}, {r2, b}} {
			d.exec(`INSERT INTO room_plans (room_id, width, height, updated_at) VALUES ($1, 400, 300, now())`, p[0])
			d.exec(`INSERT INTO speaker_positions (speaker_id, room_id, x, y) VALUES ($1, $2, 10, 10)`, p[1], p[0])
		}
		type call struct{ method, path, body string }
		calls := []call{
			{"DELETE", "/rooms/" + r1.String(), ""},
			{"DELETE", "/rooms/" + r2.String(), ""},
			{"PATCH", "/speakers/" + a.String(), `{"roomId":"` + r2.String() + `"}`},
			{"PATCH", "/speakers/" + b.String(), `{"roomId":"` + r1.String() + `"}`},
		}
		start := make(chan struct{})
		answers := make([]string, len(calls))
		var wg sync.WaitGroup
		for i, c := range calls {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var body io.Reader
				if c.body != "" {
					body = strings.NewReader(c.body)
				}
				req, err := http.NewRequestWithContext(t.Context(), c.method, f.srv.URL+"/api/v1"+c.path, body)
				if err != nil {
					answers[i] = err.Error()
					return
				}
				for k, v := range stateChanging(access(f.admin.access)) {
					req.Header.Set(k, v)
				}
				<-start
				resp, err := client.Do(req)
				if err != nil {
					answers[i] = err.Error()
					return
				}
				defer func() { _ = resp.Body.Close() }()
				msg, _ := io.ReadAll(resp.Body)
				answers[i] = fmt.Sprintf("%d %s", resp.StatusCode, msg)
				switch {
				case c.method == "DELETE" && resp.StatusCode == http.StatusOK,
					c.method == "PATCH" && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusBadRequest):
					answers[i] = ""
				}
			}()
		}
		close(start)
		wg.Wait()
		for i, ans := range answers {
			if ans != "" {
				t.Errorf("round %d: %s %s answered %s", round, calls[i].method, calls[i].path, ans)
			}
		}
		var left int
		if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM speakers WHERE id = ANY($1) AND room_id IS NOT NULL`, []pgtype.UUID{a, b}).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left != 0 {
			t.Errorf("round %d: %d speakers still in a room after both deletions", round, left)
		}
		if t.Failed() {
			return
		}
	}
}
