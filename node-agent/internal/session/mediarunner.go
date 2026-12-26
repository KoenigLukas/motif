package session

import (
	"context"
	"fmt"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/media"
)

// MediaRunner is the Runner over the snapclient supervisor (ADR 0076
// point 2). It only reports what the supervisor sees: the Manager kills the
// client on every fault (onFault), so a missing card, which the supervisor
// reports without killing, ends the client in exactly one place.
type MediaRunner struct {
	sup *media.Supervisor
}

// NewMediaRunner returns a Runner that starts clients through sup.
func NewMediaRunner(sup *media.Supervisor) *MediaRunner { return &MediaRunner{sup: sup} }

var _ Runner = (*MediaRunner)(nil)

// Start resolves the output, validates the arguments and spawns snapclient;
// it returns as soon as the process runs (it is called under the Manager's
// lock). A missing output or a refused argument is an error, which the
// Manager treats as an output fault.
func (r *MediaRunner) Start(_ context.Context, p MediaParams, authority time.Duration) (Handle, error) {
	c, err := r.sup.Start(media.Spec{
		Host: p.Host, Port: p.Port, HostID: p.MediaClientID, Output: p.OutputID,
		Deadline: time.Now().Add(authority),
	})
	if err != nil {
		return nil, err
	}
	h := &mediaHandle{c: c, faults: make(chan error, 2)}
	go h.forward()
	return h, nil
}

// mediaHandle is one running snapclient as a Handle.
type mediaHandle struct {
	c      *media.Client
	faults chan error // DeviceMissing and Exited, each at most once per client
}

// forward turns the client's events into faults until the client is reaped.
// The channel holds both possible events, so it never blocks.
func (h *mediaHandle) forward() {
	for ev := range h.c.Events() {
		var err error
		switch e := ev.(type) {
		case media.DeviceMissing:
			err = fmt.Errorf("output device %s missing (%s)", e.Device, e.Source)
		case media.Exited:
			err = fmt.Errorf("the media client exited with code %d", e.Code)
			if e.LastFatal != "" {
				err = fmt.Errorf("%w: %s", err, e.LastFatal)
			}
		default:
			continue
		}
		select {
		case h.faults <- err:
		default:
		}
	}
}

func (h *mediaHandle) Kill() error             { return h.c.Kill() }
func (h *mediaHandle) Extend(d time.Duration)  { h.c.SetDeadline(time.Now().Add(d)) }
func (h *mediaHandle) Faults() <-chan error    { return h.faults }
func (h *mediaHandle) Exited() <-chan struct{} { return h.c.Done() }
