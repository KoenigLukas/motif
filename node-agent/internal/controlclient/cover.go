package controlclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
)

// UploadBluetoothCover calls uploadBluetoothCover (FR-AUDIO-023, ADR 0125)
// with the node credential: the picture as the phone sent it, for the song
// trackID of the session. 204 is nil, a 429 a *RateLimitedError, every
// other answer an *APIError. The error never holds the credential, the
// picture or its size.
func (c *Client) UploadBluetoothCover(ctx context.Context, credential string, sessionID, runtimeID, trackID common.Id, picture []byte) error {
	if credential == "" {
		return errors.New("upload cover: no credential")
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	params := clientapi.UploadBluetoothCoverParams{SessionId: sessionID, RuntimeId: runtimeID, TrackId: trackID}
	rsp, err := c.api.UploadBluetoothCoverWithBody(ctx, &params, "application/octet-stream", bytes.NewReader(picture), bearerOf(credential))
	if err != nil {
		return callError("upload cover", err)
	}
	defer func() { _ = rsp.Body.Close() }()
	if rsp.StatusCode == http.StatusNoContent {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(rsp.Body, maxErrorBody))
	if err != nil {
		body = nil // the status says enough
	}
	if rsp.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("upload cover: %w", &RateLimitedError{
			API: apiError(rsp.StatusCode, body), RetryAfter: retryAfter(rsp.Header.Get("Retry-After")),
		})
	}
	return answerError("upload cover", rsp.StatusCode, body)
}
