package spotifyd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

const (
	// coverHost is the only host covers come from.
	coverHost    = "i.scdn.co"
	coverTimeout = 5 * time.Second
)

var errCoverHost = errors.New("cover address refused: only https://" + coverHost)

// allowedCover reports an address the service may fetch.
func allowedCover(u *url.URL) bool {
	return u.Scheme == "https" && u.Host == coverHost && u.User == nil
}

// coverClient fetches covers. transport is nil outside tests.
func coverClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if !allowedCover(r.URL) || len(via) > 3 {
				return errCoverHost
			}
			return nil
		},
	}
}

func fetchCover(ctx context.Context, client *http.Client, address string) (spotify.Cover, error) {
	ctx, cancel := context.WithTimeout(ctx, coverTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || !allowedCover(req.URL) {
		return spotify.Cover{}, errCoverHost
	}
	resp, err := client.Do(req)
	if err != nil {
		return spotify.Cover{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return spotify.Cover{}, fmt.Errorf("cover: status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, spotify.MaxCoverBytes+1))
	if err != nil {
		return spotify.Cover{}, err
	}
	return spotify.NewCover(data)
}

// coverState is the cover of the song a receiver plays. Service.mu guards it.
type coverState struct {
	// url is where the current song's cover is, empty without one.
	url string
	// item is the URI of the song.
	item string
	// fetch changes with every cover to fetch, so that a late answer is
	// recognized.
	fetch int
	// done: the fetch for url has ended, with or without a cover.
	done bool
	// fetching: fetchCovers runs. cancel ends its request.
	fetching bool
	cancel   context.CancelFunc

	id    uuid.UUID // uuid.Nil without a cover
	cover spotify.Cover
}

// setTrack takes over what Soloist names. The caller holds Service.mu. A song
// with another cover loses the old one at once and gets the new one later, in
// an update of its own.
func (r *receiver) setTrack(ctx context.Context, item *entity) {
	track, address := item.track()
	c := &r.cover
	// Songs of one album share a cover, which then stays. One that could not
	// be fetched is tried again with the next song.
	failed := c.done && c.id == uuid.Nil && item.uri() != c.item
	c.item = item.uri()
	if address != c.url || failed {
		if c.cancel != nil {
			c.cancel()
		}
		c.url, c.fetch, c.done, c.id, c.cover = address, c.fetch+1, false, uuid.Nil, spotify.Cover{}
	}
	if track == nil {
		r.live.Track = nil
		return
	}
	track.CoverID = c.id
	r.live.Track = track
	if address != "" && !c.done && !c.fetching {
		c.fetching = true
		r.tasks.Go(func() {
			_ = supervise.Recover(r.log, "spotify cover", func() error { r.fetchCovers(ctx); return nil })
		})
	}
}

// fetchCovers fetches the cover of the current song, and goes on while the
// song has changed meanwhile. One runs per receiver at most.
func (r *receiver) fetchCovers(ctx context.Context) {
	for {
		var address string
		var fetch int
		var request context.Context
		r.s.update(func() {
			c := &r.cover
			if ctx.Err() != nil || c.url == "" || c.done {
				c.fetching, c.cancel = false, nil
				return
			}
			address, fetch = c.url, c.fetch
			request, c.cancel = context.WithCancel(ctx)
		})
		if request == nil {
			return
		}
		cover, err := fetchCover(request, r.s.covers, address)
		r.s.update(func() {
			c := &r.cover
			c.cancel()
			if c.fetch != fetch {
				return // a late cover of an old song
			}
			if err != nil {
				r.log.Debug("no cover", "error", err)
			}
			c.done = true
			if err == nil && r.live.Track != nil {
				c.id, c.cover = uuid.New(), cover
				track := *r.live.Track
				track.CoverID = c.id
				r.live.Track = &track
			}
		})
	}
}
