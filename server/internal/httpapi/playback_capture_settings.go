package httpapi

import (
	"time"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
)

// maxDeviceName is the longest Bluetooth name the contract allows
// (CaptureSettings.deviceName).
const maxDeviceName = nodeapi.RuleCaptureSettingsDeviceNameMaxLength

// captureSettings is what the capture node of a Bluetooth session is told
// in prepareNodeSession (D-194, FR-AUDIO-002): the server's source wait and
// reconnect grace (defaults when unset, held within the contract's 1 second
// to 10 minutes), the speaker's name, cut to 64 characters by runes, and the
// remembered phones (FR-AUDIO-024).
func (s *appServer) captureSettings(speakerName string, phones *capturePhones) *nodeapi.CaptureSettings {
	ms := func(d, def time.Duration, lo, hi int) int {
		if d <= 0 {
			d = def
		}
		return min(max(int(d.Milliseconds()), lo), hi)
	}
	name := []rune(speakerName)
	if len(name) > maxDeviceName {
		name = name[:maxDeviceName]
	}
	return &nodeapi.CaptureSettings{
		SourceWaitMs: ms(s.playbackCfg.SourceWait.Std(), config.DefaultSourceWait,
			nodeapi.RuleCaptureSettingsSourceWaitMsMinimum, nodeapi.RuleCaptureSettingsSourceWaitMsMaximum),
		ReconnectGraceMs: ms(s.playbackCfg.ReconnectGrace.Std(), config.DefaultReconnectGrace,
			nodeapi.RuleCaptureSettingsReconnectGraceMsMinimum, nodeapi.RuleCaptureSettingsReconnectGraceMsMaximum),
		DeviceName: string(name),
		Phones:     phones,
	}
}
