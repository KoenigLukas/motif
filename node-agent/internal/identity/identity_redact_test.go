package identity

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestIdentityNeverPrintsTheKey(t *testing.T) {
	// Verifies: NFR-OPS-002
	id, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "id", id)
	out := buf.String() + fmt.Sprintf("%v %+v %#v %s", id, id, id, id)
	for _, bad := range []string{`"D"`, "PRIVATE", "Key:"} {
		if strings.Contains(out, bad) {
			t.Fatalf("identity output holds %q: %s", bad, out)
		}
	}
	if !strings.Contains(out, id.Fingerprint()) {
		t.Fatalf("fingerprint missing: %s", out)
	}
}
