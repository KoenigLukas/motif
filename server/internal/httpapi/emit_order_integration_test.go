//go:build integration

package httpapi

import (
	"slices"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/events"
)

// More emitter tests on the fixture of emit_integration_test.go: the
// invitation side effects of account deletion, the order of administrator
// status changes on the hub, and the idle expiry of refreshSession.

// expectUnordered checks that sub received exactly want, in any order.
func expectUnordered(t *testing.T, name string, sub *events.Subscription, want ...change) {
	t.Helper()
	strs := func(c []change) []string {
		s := make([]string, 0, len(c))
		for _, x := range c {
			s = append(s, x.String())
		}
		slices.Sort(s)
		return s
	}
	if g, w := strs(received(sub)), strs(want); !slices.Equal(g, w) {
		t.Errorf("%s received %v, want %v (any order)", name, g, w)
	}
}
