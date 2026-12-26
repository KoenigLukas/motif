package sim

import (
	"encoding/json"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// checkCapture validates the capture member of prepareNodeSession
// (node-api.yaml CaptureSettings, D-194): required for role capture, absent
// for role output, three members and the optional phones (D-253), no others.
// role is "" when it is itself invalid, which skips the role rule.
func checkCapture(obj map[string]json.RawMessage, role string) (*simclient.CaptureSettings, []fieldProblem) {
	const pre = "/capture"
	raw, present := obj["capture"]
	switch {
	case !present:
		if role == simclient.RoleCapture {
			return nil, []fieldProblem{{Field: pre, Problem: "required"}}
		}
		return nil, nil
	case role == simclient.RoleOutput:
		return nil, []fieldProblem{{Field: pre, Problem: "not_allowed"}}
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil || members == nil {
		return nil, []fieldProblem{{Field: pre, Problem: "invalid_type"}}
	}
	problems := unknownMembers(members, pre, "sourceWaitMs", "reconnectGraceMs", "deviceName", "phones")
	cs := &simclient.CaptureSettings{}
	ms := func(key string, dst *int, lo, hi int64) {
		r, ok := members[key]
		if !ok {
			problems = append(problems, fieldProblem{Field: pre + "/" + key, Problem: "required"})
			return
		}
		v, p := intValue(r, pre+"/"+key, lo, hi)
		problems = append(problems, p...)
		*dst = int(v)
	}
	ms("sourceWaitMs", &cs.SourceWaitMs, nodeapi.RuleCaptureSettingsSourceWaitMsMinimum, nodeapi.RuleCaptureSettingsSourceWaitMsMaximum)
	ms("reconnectGraceMs", &cs.ReconnectGraceMs, nodeapi.RuleCaptureSettingsReconnectGraceMsMinimum, nodeapi.RuleCaptureSettingsReconnectGraceMsMaximum)
	if r, ok := members["deviceName"]; !ok {
		problems = append(problems, fieldProblem{Field: pre + "/deviceName", Problem: "required"})
	} else if err := json.Unmarshal(r, &cs.DeviceName); err != nil || isNull(r) {
		problems = append(problems, fieldProblem{Field: pre + "/deviceName", Problem: "invalid_type"})
	} else if n := utf8.RuneCountInString(cs.DeviceName); n < nodeapi.RuleCaptureSettingsDeviceNameMinLength || n > nodeapi.RuleCaptureSettingsDeviceNameMaxLength {
		problems = append(problems, fieldProblem{Field: pre + "/deviceName", Problem: "out_of_range"})
	}
	if r, ok := members["phones"]; ok {
		var p []fieldProblem
		cs.Phones, p = checkPhones(r, pre+"/phones")
		problems = append(problems, p...)
	}
	return cs, problems
}

// checkPhones validates CaptureSettings.phones (FR-AUDIO-024).
func checkPhones(raw json.RawMessage, pre string) (*simclient.CapturePhones, []fieldProblem) {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil || members == nil {
		return nil, []fieldProblem{{Field: pre, Problem: "invalid_type"}}
	}
	problems := unknownMembers(members, pre, "known", "starter")
	ids := func(key string, most int) []string {
		field := pre + "/" + key
		r, ok := members[key]
		if !ok {
			problems = append(problems, fieldProblem{Field: field, Problem: "required"})
			return nil
		}
		var items []json.RawMessage
		if err := json.Unmarshal(r, &items); err != nil || items == nil {
			problems = append(problems, fieldProblem{Field: field, Problem: "invalid_type"})
			return nil
		}
		if len(items) > most {
			problems = append(problems, fieldProblem{Field: field, Problem: "out_of_range"})
			return nil
		}
		out := make([]string, len(items))
		for i, item := range items {
			at := field + "/" + strconv.Itoa(i)
			if err := json.Unmarshal(item, &out[i]); err != nil || isNull(item) {
				problems = append(problems, fieldProblem{Field: at, Problem: "invalid_type"})
			} else if !uuidPattern.MatchString(out[i]) {
				problems = append(problems, fieldProblem{Field: at, Problem: "invalid_format"})
			}
		}
		return out
	}
	return &simclient.CapturePhones{
		Known:   ids("known", nodeapi.RuleCaptureSettingsPhonesKnownMaxItems),
		Starter: ids("starter", nodeapi.RuleCaptureSettingsPhonesStarterMaxItems),
	}, problems
}

func cloneCapture(c *simclient.CaptureSettings) *simclient.CaptureSettings {
	if c == nil {
		return nil
	}
	v := *c
	if c.Phones != nil {
		// Never null on the wire, also when empty.
		v.Phones = &simclient.CapturePhones{Known: append([]string{}, c.Phones.Known...), Starter: append([]string{}, c.Phones.Starter...)}
	}
	return &v
}

func sameCapture(a, b *simclient.CaptureSettings) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.SourceWaitMs == b.SourceWaitMs && a.ReconnectGraceMs == b.ReconnectGraceMs && a.DeviceName == b.DeviceName &&
		samePhones(a.Phones, b.Phones)
}

func samePhones(a, b *simclient.CapturePhones) bool {
	if a == nil || b == nil {
		return a == b
	}
	return slices.Equal(a.Known, b.Known) && slices.Equal(a.Starter, b.Starter)
}
