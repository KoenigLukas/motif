package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
)

// GetStatus calls getNodeStatus: the node's speaker ID, pairing, selected
// output, volume and local session (ADR 0075 point 6). The answer is checked
// against NodeStatus: every required member present (speakerId,
// selectedOutputId and localSession may be null), no unknown member, the
// volume within 0..100, the selected output in the OutputId format,
// agentVersion at most 64 characters and a local session as decodeLocalSession
// checks it. Anything else is a contract violation.
func (c *Caller) GetStatus(ctx context.Context, t Target) (nodeapi.NodeStatus, error) {
	const op = "getNodeStatus"
	var out nodeapi.NodeStatus
	err := c.call(ctx, t, op, func(ctx context.Context, cl *nodeapi.Client) (*http.Response, error) {
		return cl.GetNodeStatus(ctx)
	}, func(body []byte) error {
		var err error
		if out, err = decodeNodeStatus(body); err != nil {
			out = nodeapi.NodeStatus{}
		}
		return err
	})
	return out, err
}

// decodeNodeStatus reads a NodeStatus body.
func decodeNodeStatus(body []byte) (nodeapi.NodeStatus, error) {
	var s nodeapi.NodeStatus
	if err := strictDecode(body, &s); err != nil {
		return nodeapi.NodeStatus{}, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nodeapi.NodeStatus{}, err
	}
	// Present, but null allowed: the generated struct cannot tell a missing
	// member from a null one.
	for _, k := range []string{"speakerId", "selectedOutputId", "localSession"} {
		if _, ok := m[k]; !ok {
			return nodeapi.NodeStatus{}, fmt.Errorf("lacks the required member %q", k)
		}
	}
	// Present and not null.
	if err := requireMembers(body, "paired", "volume"); err != nil {
		return nodeapi.NodeStatus{}, err
	}
	switch {
	case s.Volume < common.RulePercentMinimum || s.Volume > common.RulePercentMaximum:
		return nodeapi.NodeStatus{}, errors.New("volume is outside 0..100")
	case s.SelectedOutputId != nil && !ValidOutputID(*s.SelectedOutputId):
		return nodeapi.NodeStatus{}, errors.New("selectedOutputId is not an output ID or null")
	case s.AgentVersion != nil && utf8.RuneCountInString(*s.AgentVersion) > nodeapi.RuleNodeStatusAgentVersionMaxLength:
		return nodeapi.NodeStatus{}, errors.New("agentVersion is longer than 64 characters")
	}
	if s.LocalSession != nil {
		ls, err := decodeLocalSession(m["localSession"])
		if err != nil {
			return nodeapi.NodeStatus{}, fmt.Errorf("localSession: %w", err)
		}
		s.LocalSession = &ls
	}
	return s, nil
}
