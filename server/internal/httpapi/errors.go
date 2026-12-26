package httpapi

import (
	"net/http"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// WriteError writes the error envelope of every motif HTTP API (IR-SEC-001)
// with the HTTP status the catalogue assigns to code (IR-SEC-003), without
// details. It and writeErrorDetails share one envelope writer, the only place
// that writes an error response, so a code and its status can never
// disagree. message is English for humans and must not contain
// secrets, host paths or credentials.
func WriteError(w http.ResponseWriter, code errcode.Code, message string) {
	writeErrorDetails(w, code, message, nil)
}
