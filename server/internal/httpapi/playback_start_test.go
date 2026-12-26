package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// Verifies: FR-PLAY-009 (missing, unknown and disabled sources are refused
// before any database or node access; bluetooth and file pass), IR-PLAY-001
// (400 for an invalid target)
func TestCheckStartRequest(t *testing.T) {
	const id = "0190a8c0-0000-7000-8000-000000000001"
	tests := []struct {
		name     string
		body     string
		wantKind appapi.SourceKind
		wantCode errcode.Code
	}{
		{"bluetooth", `{"target":{"kind":"room","id":"` + id + `"},"source":{"kind":"bluetooth"}}`, appapi.SourceKindBluetooth, ""},
		{"file", `{"target":{"kind":"speakerGroup","id":"` + id + `"},"source":{"kind":"file","libraryId":"` + id + `","itemId":"x"}}`, appapi.SourceKindFile, ""},
		{"file with unknown sort", `{"target":{"kind":"room","id":"` + id + `"},"source":{"kind":"file","libraryId":"` + id + `","itemId":"x","sort":"bogus"}}`, "", errcode.ValidationFailed},
		{"file with sort name", `{"target":{"kind":"room","id":"` + id + `"},"source":{"kind":"file","libraryId":"` + id + `","itemId":"x","sort":"name"}}`, appapi.SourceKindFile, ""},
		{"spotify", `{"target":{"kind":"speaker","id":"` + id + `"},"source":{"kind":"spotify"}}`, "", errcode.SourceUnsupported},
		{"unknown source", `{"target":{"kind":"speaker","id":"` + id + `"},"source":{"kind":"carrier-pigeon"}}`, "", errcode.SourceUnsupported},
		{"no source", `{"target":{"kind":"speaker","id":"` + id + `"}}`, "", errcode.SourceUnsupported},
		{"source without kind", `{"target":{"kind":"speaker","id":"` + id + `"},"source":{}}`, "", errcode.SourceUnsupported},
		{"no target", `{"source":{"kind":"bluetooth"}}`, "", errcode.ValidationFailed},
		{"unknown target kind", `{"target":{"kind":"house","id":"` + id + `"},"source":{"kind":"bluetooth"}}`, "", errcode.ValidationFailed},
		{"no body", ``, "", errcode.ValidationFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body *appapi.StartPlaybackRequest
			if tt.body != "" {
				body = &appapi.StartPlaybackRequest{}
				if err := json.Unmarshal([]byte(tt.body), body); err != nil {
					t.Fatal(err)
				}
			}
			_, kind, answer := checkStartRequest(body)
			var code errcode.Code
			if e, ok := answer.(apiError); ok {
				code = e.code
			}
			if kind != tt.wantKind || code != tt.wantCode || (answer == nil) != (tt.wantCode == "") {
				t.Errorf("kind = %q, answer = %+v, want %q %q", kind, answer, tt.wantKind, tt.wantCode)
			}
		})
	}
}
