package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/identity"
)

// syncBuffer is a buffer that the running agent and the test may use at once.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func cfgFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Verifies: ADR 0028 (run logs starting and stopped and exits 0)
func TestRunStartsAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out syncBuffer
	var errb bytes.Buffer
	done := make(chan int, 1)
	n := newNode(t)
	id, err := identity.Generate()
	if err == nil {
		err = id.Save(n.state)
	}
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		done <- Run(ctx, []string{"run", "-config", n.cfg}, nil, &out, &errb)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), `"msg":"starting"`) {
		if time.Now().After(deadline) {
			t.Fatal("no starting record")
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-done:
		t.Fatal("run returned before cancel")
	default:
	}
	cancel()
	select {
	case code := <-done:
		if code != ExitOK {
			t.Fatalf("exit %d, stderr %q", code, errb.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop")
	}
	s := out.String()
	if !strings.Contains(s, `"component":"agent"`) || !strings.Contains(s, `"msg":"stopped"`) {
		t.Errorf("log %q", s)
	}
}
