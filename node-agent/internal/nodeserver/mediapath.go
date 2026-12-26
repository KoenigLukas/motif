package nodeserver

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/media"
)

// mediaPathBody is testNodeMediaPath's body with every member left raw; its
// members are those of nodeapi.MediaPathTestRequest.
type mediaPathBody struct {
	Host          json.RawMessage `json:"host"`
	Port          json.RawMessage `json:"port"`
	MediaClientID json.RawMessage `json:"mediaClientId"`
}

func mediaPathProblems(m map[string]json.RawMessage) []fieldProblem {
	return sortProblems(mediaServerProblems(m, ""))
}

// TestNodeMediaPath tests the node's path to the media server (NFR-AUDIO-002,
// ADR 0120). It never asks Sessions: the test runs beside a session in any
// state and changes nothing of it. The media client ID is not logged.
func (h *handlers) TestNodeMediaPath(ctx context.Context, req nodeapi.TestNodeMediaPathRequestObject) (nodeapi.TestNodeMediaPathResponseObject, error) {
	if h.s.opts.TestMediaPath == nil {
		return nil, errNotAvailable
	}
	res, err := h.s.opts.TestMediaPath(ctx, *req.Body)
	if errors.Is(err, media.ErrPathTestRunning) {
		return nil, &handlerError{code: codeSpeakerBusy, msg: "Another media path test is running on this node."}
	}
	if err != nil {
		return nil, err
	}
	h.s.log.Info("node api: media path tested", "media_port", string(res.MediaPort), "stream_received", res.StreamReceived)
	return nodeapi.TestNodeMediaPath200JSONResponse(res), nil
}
