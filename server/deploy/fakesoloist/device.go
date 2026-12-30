//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"

	"github.com/KoenigLukas/motif/server/deploy/fakesoloist/soloistfake"
)

// song is what a phone plays.
type song struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	// ToneHz is what it sounds like. The tests of server/e2e know 440, 523, 587,
	// 659, 698, 784 and 880.
	ToneHz float64 `json:"toneHz"`
	// NoCover leaves the cover out.
	NoCover bool `json:"noCover"`
}

// accountSongs is what an account plays unless it is told otherwise.
var accountSongs = map[string]song{
	"A": {Title: "Song of A", Artist: "Artist A", Album: "Album A", ToneHz: 523},
	"B": {Title: "Song of B", Artist: "Artist B", Album: "Album B", ToneHz: 659},
}

func (s song) item() map[string]any {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s.Title + "\n" + s.Artist + "\n" + s.Album))
	id := fmt.Sprintf("%022x", h.Sum64())
	var covers []map[string]any
	if !s.NoCover {
		covers = append(covers, soloistfake.CoverOf("large", "https://"+coverHost+"/image/"+id))
	}
	return soloistfake.PlayItem("track", "spotify:track:"+id, s.Title, s.Album, []string{s.Artist}, covers...)
}

// newDevice answers for one receiver, in the receiver's own process. phone.go
// lists the calls; each answers with the state after it.
func newDevice(f *soloistfake.Fake, p *player) http.Handler {
	send := func(events ...map[string]any) []soloistfake.Order {
		var orders []soloistfake.Order
		for _, e := range events {
			b, err := json.Marshal(e)
			if err != nil {
				panic(err)
			}
			orders = append(orders, soloistfake.Order{Send: b})
		}
		return orders
	}
	state := func(status string, item any, active bool) map[string]any {
		return soloistfake.PlaybackState(status, item, f.State().Volume, active)
	}
	calls := map[string]func(r *http.Request) ([]soloistfake.Order, error){
		"connect": func(r *http.Request) ([]soloistfake.Order, error) {
			body := struct {
				Account string `json:"account"`
			}{"A"}
			if err := readCall(r, &body); err != nil {
				return nil, err
			}
			s, ok := accountSongs[body.Account]
			if !ok {
				return nil, errors.New("account must be A or B")
			}
			p.tone(s.ToneHz)
			yes := true
			return append([]soloistfake.Order{{SignIn: &yes, Account: body.Account}}, send(state("paused", s.item(), true))...), nil
		},
		"play": func(*http.Request) ([]soloistfake.Order, error) {
			if !f.State().Active {
				return nil, errors.New("connect first")
			}
			return send(soloistfake.PlaybackChanged("playing")), nil
		},
		"pause": func(*http.Request) ([]soloistfake.Order, error) {
			return send(soloistfake.PlaybackChanged("paused")), nil
		},
		"disconnect": func(*http.Request) ([]soloistfake.Order, error) {
			return send(state("idle", soloistfake.EmptyItem, false)), nil
		},
		"volume": func(r *http.Request) ([]soloistfake.Order, error) {
			var body struct {
				Volume *int `json:"volume"`
			}
			if err := readCall(r, &body); err != nil {
				return nil, err
			}
			if body.Volume == nil || *body.Volume < 0 || *body.Volume > 100 {
				return nil, errors.New("volume must be 0 to 100")
			}
			return send(soloistfake.VolumeChanged(*body.Volume)), nil
		},
		"song": func(r *http.Request) ([]soloistfake.Order, error) {
			s := song{ToneHz: 523}
			if err := readCall(r, &s); err != nil {
				return nil, err
			}
			p.tone(s.ToneHz)
			return send(soloistfake.TrackChanged(s.item())), nil
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+soloistfake.ControlPath+"state", func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusOK, f.State()) })
	mux.HandleFunc("POST "+soloistfake.ControlPath+"crash", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, f.State())
		_ = http.NewResponseController(w).Flush() // the process is gone after this
		f.Do(soloistfake.Order{Exit: 1})
	})
	for name, call := range calls {
		mux.HandleFunc("POST "+soloistfake.ControlPath+name, func(w http.ResponseWriter, r *http.Request) {
			orders, err := call(r)
			if err != nil {
				answer(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			answer(w, http.StatusOK, f.Do(orders...))
		})
	}
	return mux
}

// readCall reads an optional JSON body.
func readCall(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
