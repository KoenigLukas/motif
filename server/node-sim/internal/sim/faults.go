package sim

import (
	"fmt"
	"slices"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// Operation IDs the fault rules can name (contracts/node-sim.md).
var (
	nodeOps = []string{
		"getNodeStatus", "listNodeOutputs", "selectNodeOutput", "getNodeVolume", "setNodeVolume",
		"readNodeLogs", "prepareNodeSession", "stopNodeSession", "answerBluetoothPairing",
		"controlBluetoothPlayback", "testNodeMediaPath",
	}
	clientOps = []string{
		"registerNode", "requestPairingCode", "issueNodeCredential", "sendHeartbeat", "uploadNodeLogs",
		"renewPlaybackAuthority", "reportSessionEvent", "uploadCaptureAudio",
		"uploadBluetoothCover",
	}
	// credentialOps are the Client API operations that carry the bearer.
	credentialOps = []string{"sendHeartbeat", "uploadNodeLogs", "renewPlaybackAuthority", "reportSessionEvent", "uploadCaptureAudio", "uploadBluetoothCover"}
	// answerKinds are the fault kinds that change what a Node API call answers.
	answerKinds = []string{
		simclient.FaultSucceed, simclient.FaultRefuse, simclient.FaultDelay, simclient.FaultHang,
		simclient.FaultDrop, simclient.FaultSoftFailure,
	}
)

const maxDelayMs = 10 * 60 * 1000

// validateFault checks a rule against the operation it is set for.
func validateFault(op string, f simclient.Fault) error {
	switch {
	case op == simclient.AllOperations:
		if f.Kind != simclient.FaultWrongKey {
			return fmt.Errorf("operation %q takes only the wrong_key fault: the key is presented in the TLS handshake", op)
		}
		return nil
	case f.Kind == simclient.FaultWrongKey:
		return fmt.Errorf("wrong_key is set under operation %q", simclient.AllOperations)
	case f.Kind == "foreign_controller":
		return fmt.Errorf("foreign_controller is an action, not a rule: use POST .../foreign-controller")
	}
	isNode, isClient := slices.Contains(nodeOps, op), slices.Contains(clientOps, op)
	if !isNode && !isClient {
		return fmt.Errorf("unknown operationId %q", op)
	}
	ok := false
	switch f.Kind {
	case simclient.FaultSucceed:
		ok = true
	case simclient.FaultRefuse, simclient.FaultDelay, simclient.FaultHang, simclient.FaultDrop, simclient.FaultSoftFailure:
		ok = isNode
	case simclient.FaultCleanupFails:
		ok = op == "stopNodeSession"
	case simclient.FaultWrongCredential, simclient.FaultNoCredential:
		ok = slices.Contains(credentialOps, op)
	case simclient.FaultNoRenewal:
		ok = op == "renewPlaybackAuthority"
	case simclient.FaultOversizeLogs, simclient.FaultLogBurst:
		ok = op == "uploadNodeLogs"
	default:
		return fmt.Errorf("unknown fault kind %q", f.Kind)
	}
	if !ok {
		return fmt.Errorf("fault %q does not apply to operation %q", f.Kind, op)
	}
	if f.Kind == simclient.FaultRefuse && !errcode.Code(f.Code).Valid() {
		return fmt.Errorf("refuse needs a code of the error catalogue, got %q", f.Code)
	}
	if f.Kind == simclient.FaultDelay && (f.DelayMs < 1 || f.DelayMs > maxDelayMs) {
		return fmt.Errorf("delayMs must be between 1 and %d", maxDelayMs)
	}
	return nil
}

// SetFault stores a rule for an operationId, replacing an earlier one.
// cleanup_fails is stored without effect until sessions exist (A5).
func (n *Node) SetFault(op string, f simclient.Fault) error {
	if err := validateFault(op, f); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.faults[op] = f
	return nil
}

// ClearFault removes the rule of one operationId.
// Clearing the cleanup_fails rule (also one that was consumed) cleans a node
// that is held in cleanup_failed.
func (n *Node) ClearFault(op string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.faults, op)
	if op == "stopNodeSession" {
		n.cleanDirtyLocked()
	}
}

// ClearFaults removes all rules and cleans a node held in cleanup_failed.
func (n *Node) ClearFaults() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.faults = map[string]simclient.Fault{}
	n.cleanDirtyLocked()
}

// cleanDirtyLocked ends a session whose cleanup failed: the node "until the
// fault is cleared" refuses new sessions (contracts/node-sim.md). The saved
// volume comes back; a later stop answers cleared, as for any unknown session.
func (n *Node) cleanDirtyLocked() {
	if n.sess != nil && n.sess.state == simclient.SessionCleanupFailed {
		n.logLocked("info", "session "+n.sess.sessionID+" cleaned: the cleanup fault was cleared")
		n.clearSessionLocked()
	}
}

// Faults returns the rules still set.
func (n *Node) Faults() map[string]simclient.Fault {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make(map[string]simclient.Fault, len(n.faults))
	for k, v := range n.faults {
		out[k] = v
	}
	return out
}

// takeFault returns the rule of op if its kind is one of kinds, and removes it
// when it is one-shot. A rule of another kind stays untouched.
func (n *Node) takeFault(op string, kinds ...string) (simclient.Fault, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	f, ok := n.faults[op]
	if !ok || !slices.Contains(kinds, f.Kind) {
		return simclient.Fault{}, false
	}
	if !f.Sticky {
		delete(n.faults, op)
	}
	return f, true
}

// hasFault reports whether a rule of one of the kinds is set, without taking it.
func (n *Node) hasFault(op string, kinds ...string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	f, ok := n.faults[op]
	return ok && slices.Contains(kinds, f.Kind)
}
