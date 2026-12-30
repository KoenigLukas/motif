//go:build linux

package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"sync"
	"time"
)

const (
	// The format Soloist plays in: 32-bit float, 44.1 kHz, stereo.
	toneRate = 44100
	// toneLevel is the amplitude of the tone at full scale 1.
	toneLevel = 0.4
)

// player plays one tone, with PipeWire's own player in place of Soloist's.
type player struct {
	mu      sync.Mutex
	hz      float64
	playing bool
	cancel  context.CancelFunc // nil without a tone
	ended   chan struct{}
}

func (p *player) play(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.set(on, p.hz)
}

// tone chooses the tone, also while it plays.
func (p *player) tone(hz float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.set(p.playing, hz)
}

func (p *player) set(on bool, hz float64) {
	if on == p.playing && hz == p.hz {
		return
	}
	before := p.ended
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.playing, p.hz = on, hz
	if !on {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	p.cancel, p.ended = cancel, ended
	go func() {
		defer close(ended)
		if before != nil {
			<-before
		}
		sound(ctx, hz)
	}()
}

// close ends the sound before the program does.
func (p *player) close() {
	p.play(false)
	if p.ended != nil {
		<-p.ended
	}
}

func sound(ctx context.Context, hz float64) {
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, "pw-cat", "-p", "--raw", "--target", "motif", "--rate", fmt.Sprint(toneRate), "--channels", "2", "--format", "f32", "-") // #nosec G204 -- fixed arguments.
		cmd.Stdin = &tone{hz: hz}
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "fakesoloist: pw-cat ended: %v\n", err)
			time.Sleep(200 * time.Millisecond)
		}
	}
}

// tone is an endless sine.
type tone struct {
	hz float64
	n  int
}

func (t *tone) Read(b []byte) (int, error) {
	const frame = 8
	if len(b) < frame {
		return 0, io.ErrShortBuffer
	}
	size := len(b) / frame * frame
	for i := 0; i < size; i += frame {
		v := math.Float32bits(float32(toneLevel * math.Sin(2*math.Pi*t.hz*float64(t.n)/toneRate)))
		binary.LittleEndian.PutUint32(b[i:], v)
		binary.LittleEndian.PutUint32(b[i+4:], v)
		t.n++
	}
	return size, nil
}
