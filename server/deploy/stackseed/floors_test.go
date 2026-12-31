package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/deploy/internal/appclient"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
)

// The rooms of a floor stand beside each other: 26 cm of wall between them.
// Verifies: FR-ROOM-012
func TestSeedRoomsFitOnTheirFloor(t *testing.T) {
	type box struct{ left, right, back, front int }
	const wall = 26
	placed := map[string]map[string]box{}
	for _, r := range seedRooms {
		if !slices.Contains(seedFloors, r.Floor) {
			t.Errorf("room %q: unknown floor %q", r.Name, r.Floor)
		}
		w, d := 420, 340 // as the house draws a room without a plan
		if r.Plan != nil {
			w, d = r.Plan.Width, r.Plan.Height
		}
		b := box{r.Place.X - w/2, r.Place.X + w/2, r.Place.Z - d/2, r.Place.Z + d/2}
		for name, o := range placed[r.Floor] {
			if b.left < o.right+wall && o.left < b.right+wall && b.back < o.front+wall && o.back < b.front+wall {
				t.Errorf("%q stands in %q", r.Name, name)
			}
		}
		if placed[r.Floor] == nil {
			placed[r.Floor] = map[string]box{}
		}
		placed[r.Floor][r.Name] = b
	}
	for _, f := range seedFloors {
		if len(placed[f]) == 0 {
			t.Errorf("no room on %q", f)
		}
	}
}

// Only rooms on no floor get one; a build without floors is seeded without.
// Verifies: FR-ROOM-011, FR-ROOM-012
func TestSeedFloors(t *testing.T) {
	for name, known := range map[string]bool{"a build with floors": true, "a build without": false} {
		t.Run(name, func(t *testing.T) {
			var sent []string
			mux := http.NewServeMux()
			answer := func(w http.ResponseWriter, status int, body any) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(body)
			}
			s, out := &seeder{roomIDs: map[string]common.Id{}}, &bytes.Buffer{}
			s.out = out
			for _, r := range seedRooms {
				s.roomIDs[strings.ToLower(r.Name)] = uuid.New()
			}
			kitchen := s.roomIDs["kitchen"].String()
			if known {
				mux.HandleFunc("GET /floors", func(w http.ResponseWriter, _ *http.Request) {
					answer(w, 200, map[string]any{"items": []any{map[string]string{"id": "f-ground", "name": "ground FLOOR"}}})
				})
				mux.HandleFunc("GET /rooms/{id}", func(w http.ResponseWriter, r *http.Request) {
					var on any
					if r.PathValue("id") == kitchen {
						on = "f-elsewhere"
					}
					answer(w, 200, map[string]any{"floorId": on})
				})
				note := func(status int) http.HandlerFunc {
					return func(w http.ResponseWriter, r *http.Request) {
						b, _ := io.ReadAll(r.Body)
						sent = append(sent, r.Method+" "+r.URL.Path+" "+string(b))
						answer(w, status, map[string]string{"id": "f-new", "name": "new"})
					}
				}
				mux.HandleFunc("POST /floors", note(201))
				mux.HandleFunc("PATCH /rooms/{id}", note(200))
				mux.HandleFunc("PATCH /house/places", note(200))
			}
			srv := httptest.NewTLSServer(http.StripPrefix("/api/v1", mux))
			defer srv.Close()
			admin, err := appclient.New(srv.URL, srv.URL, srv.Client(), false)
			if err != nil {
				t.Fatal(err)
			}
			s.admin = admin
			if err := s.floors(t.Context()); err != nil {
				t.Fatal(err)
			}
			all := strings.Join(sent, "\n")
			if !known {
				if len(sent) > 0 || !strings.Contains(out.String(), "no floors") {
					t.Fatalf("sent %q, said %q", all, out)
				}
				return
			}
			// Two floors are missing, and five rooms are on none.
			if n := strings.Count(all, "POST /floors"); n != 2 {
				t.Errorf("%d floors made, want 2", n)
			}
			if n := strings.Count(all, "PATCH /house/places"); n != len(seedRooms)-1 {
				t.Errorf("%d rooms placed, want %d", n, len(seedRooms)-1)
			}
			if strings.Contains(all, kitchen) {
				t.Error("moved the kitchen, which has a floor")
			}
			if living := s.roomIDs["living room"].String(); !strings.Contains(all, `"floorId":"f-ground","places":[{"place":{"x":0,"z":0},"roomId":"`+living+`"}]`) {
				t.Errorf("the living room is not placed: %s", all)
			}
		})
	}
}
