package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
)

// The length of MediaPathTestResult.mediaClientVersion (node-api.yaml).
const maxMediaClientVersion = 64

// TestMediaPath calls testNodeMediaPath: the node dials req's media port and
// runs its media client for about 2.5 s (NFR-AUDIO-002, ADR 0120). The answer
// is checked against MediaPathTestResult: every required member present
// (mediaClientVersion may be null), no unknown member, a known mediaPort and
// a version of 1 to 64 characters. Anything else is a contract violation.
func (c *Caller) TestMediaPath(ctx context.Context, t Target, req nodeapi.MediaPathTestRequest) (nodeapi.MediaPathTestResult, error) {
	const op = "testNodeMediaPath"
	var out nodeapi.MediaPathTestResult
	err := c.call(ctx, t, op, func(ctx context.Context, cl *nodeapi.Client) (*http.Response, error) {
		return cl.TestNodeMediaPath(ctx, req)
	}, func(body []byte) error {
		var err error
		if out, err = decodeMediaPath(body); err != nil {
			out = nodeapi.MediaPathTestResult{}
		}
		return err
	})
	return out, err
}

// decodeMediaPath reads a MediaPathTestResult body.
func decodeMediaPath(body []byte) (nodeapi.MediaPathTestResult, error) {
	var r nodeapi.MediaPathTestResult
	if err := decodeRequired(body, &r, "mediaPort", "streamReceived"); err != nil {
		return r, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return r, err
	}
	// Null is allowed: the generated struct cannot tell it from a missing one.
	if _, ok := m["mediaClientVersion"]; !ok {
		return r, errors.New(`lacks the required member "mediaClientVersion"`)
	}
	if !r.MediaPort.Valid() {
		return r, errors.New("unknown mediaPort")
	}
	if v := r.MediaClientVersion; v != nil && (*v == "" || utf8.RuneCountInString(*v) > maxMediaClientVersion) {
		return r, errors.New("mediaClientVersion is not 1 to 64 characters")
	}
	return r, nil
}
