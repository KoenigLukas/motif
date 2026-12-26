package bluetooth

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/KoenigLukas/motif/node-agent/internal/systemd"
)

// Rfkill blocks and unblocks the Bluetooth radio. Outside a Bluetooth
// session the controller stays soft-blocked (ADR 0077 point 1).
type Rfkill interface {
	Block(ctx context.Context) error
	Unblock(ctx context.Context) error
}

// RfkillDescriptor is the name of the /dev/rfkill descriptor in the unit
// (OpenFile=/dev/rfkill:rfkill:graceful, ADR 0121).
const RfkillDescriptor = "rfkill"

// ErrNoRfkill means systemd passed no /dev/rfkill descriptor: this process can
// never switch the radio.
var ErrNoRfkill = errors.New("bluetooth: no /dev/rfkill descriptor from systemd (OpenFile=/dev/rfkill:" + RfkillDescriptor + ":graceful)")

// struct rfkill_event of linux/rfkill.h: idx u32, type u8, op u8, soft u8,
// hard u8.
const (
	rfkillEventSize     = 8
	rfkillTypeBluetooth = 2
	rfkillOpChangeAll   = 3
)

// FDRfkill switches every Bluetooth radio through the /dev/rfkill descriptor
// that systemd opened: the agent's user may not open the device (ADR 0121).
// The zero value has no descriptor and fails with ErrNoRfkill.
type FDRfkill struct {
	mu sync.Mutex
	f  *os.File
}

// NewFDRfkill returns the Rfkill on the descriptor of sd.
func NewFDRfkill(sd *systemd.Service) *FDRfkill {
	return &FDRfkill{f: sd.File(RfkillDescriptor)}
}

// Block implements Rfkill.
func (r *FDRfkill) Block(ctx context.Context) error { return r.set(ctx, true) }

// Unblock implements Rfkill.
func (r *FDRfkill) Unblock(ctx context.Context) error { return r.set(ctx, false) }

// set writes one CHANGE_ALL event. The kernel applies it before the write
// returns, so ctx is only checked before.
func (r *FDRfkill) set(ctx context.Context, block bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return ErrNoRfkill
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("bluetooth: rfkill: %w", err)
	}
	// The kernel queues every radio change on every open descriptor until
	// it is read; the agent needs none of them.
	if err := drainEvents(r.f); err != nil {
		return fmt.Errorf("bluetooth: rfkill: read the queued events: %w", err)
	}
	var ev [rfkillEventSize]byte
	binary.NativeEndian.PutUint32(ev[0:4], 0) // idx: not used by CHANGE_ALL
	ev[4], ev[5] = rfkillTypeBluetooth, rfkillOpChangeAll
	if block {
		ev[6] = 1
	}
	if _, err := r.f.Write(ev[:]); err != nil {
		return fmt.Errorf("bluetooth: rfkill: %w", err)
	}
	return nil
}
