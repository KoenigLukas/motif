package nodes

import (
	"errors"
	"fmt"
	"testing"
)

func TestAsCallError(t *testing.T) {
	timeout := &CallError{Kind: FailTimeout, Operation: "startNodeSession"}
	plain := errors.New("no route")
	tests := []struct {
		name string
		err  error
		want *CallError // nil: a new FailUnreachable wrapping err
	}{
		{"a CallError", timeout, timeout},
		{"a wrapped CallError", fmt.Errorf("start: %w", timeout), timeout},
		{"another error", plain, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AsCallError(tt.err)
			if tt.want != nil {
				if got != tt.want {
					t.Fatalf("AsCallError = %#v, want the CallError in the chain", got)
				}
				return
			}
			if got.Kind != FailUnreachable || got.Operation != "" || got.Status != 0 || got.Code != "" || !errors.Is(got, tt.err) {
				t.Fatalf("AsCallError = %#v, want FailUnreachable wrapping %v", got, tt.err)
			}
		})
	}
}
