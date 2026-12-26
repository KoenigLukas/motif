package library

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type errReader struct{ err error }

func (f errReader) ReadAt([]byte, int64) (int, error) { return 0, f.err }

// Verifies: FEAT-075 (one budgeted scanner for the duration and picture scans)
func TestBudgetScanRead(t *testing.T) {
	data := bytes.Repeat([]byte{7}, 100)
	cases := []struct {
		name  string
		limit int64
		off   int64
		n     int
		ok    bool
	}{
		{"inside", 100, 10, 10, true},
		{"whole file", 100, 0, 100, true},
		{"negative offset", 100, -1, 4, false},
		{"past the size", 100, 98, 4, false},
		{"longer than the file", 1000, 0, 101, false},
		{"over the limit", 8, 0, 9, false},
		{"exactly the limit", 8, 0, 8, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &budgetScan{r: bytes.NewReader(data), size: 100, limit: c.limit}
			if got := s.read(make([]byte, c.n), c.off); got != c.ok {
				t.Fatalf("read = %v, want %v", got, c.ok)
			}
		})
	}
	t.Run("budget is cumulative", func(t *testing.T) {
		s := &budgetScan{r: bytes.NewReader(data), size: 100, limit: 10}
		if !s.read(make([]byte, 6), 0) || s.read(make([]byte, 6), 0) {
			t.Fatal("second read must exceed the budget")
		}
	})
	t.Run("non-EOF error is kept", func(t *testing.T) {
		boom := errors.New("boom")
		s := &budgetScan{r: errReader{err: boom}, size: 100, limit: 100}
		if s.read(make([]byte, 4), 0) || !errors.Is(s.err, boom) {
			t.Fatalf("err = %v", s.err)
		}
	})
	t.Run("EOF is ignored", func(t *testing.T) {
		s := &budgetScan{r: errReader{err: io.EOF}, size: 100, limit: 100}
		if s.read(make([]byte, 4), 0) || s.err != nil {
			t.Fatalf("err = %v", s.err)
		}
	})
}
