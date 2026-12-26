package decoder

import (
	"errors"
	"strings"
	"testing"
)

// Verifies: FR-AUDIO-011 (every format of the input profile accepted; others
// refused as unsupported), NFR-AUDIO-004 (mono and 44.1 kHz inputs accepted
// for mapping and resampling).
func TestCheckProfile(t *testing.T) {
	ok := func(format, codec string, rate, ch, bits int) Analysis {
		return Analysis{Format: format, Codec: codec, SampleRate: rate, Channels: ch, BitsPerSample: bits}
	}
	tests := []struct {
		name   string
		a      Analysis
		accept bool
		reason string
	}{
		{"MP3 stereo 44.1 kHz", ok("mp3", "mp3", 44100, 2, 0), true, ""},
		{"MP3 mono 48 kHz", ok("mp3", "mp3", 48000, 1, 0), true, ""},
		{"native FLAC 16-bit", ok("flac", "flac", 44100, 2, 16), true, ""},
		{"native FLAC 24-bit 48 kHz", ok("flac", "flac", 48000, 2, 24), true, ""},
		{"WAV 16-bit", ok("wav", "pcm_s16le", 44100, 2, 16), true, ""},
		{"WAV 24-bit mono", ok("wav", "pcm_s24le", 48000, 1, 24), true, ""},
		{"AAC-LC in M4A", ok("m4a", "aac-lc", 44100, 2, 0), true, ""},
		{"Vorbis in Ogg", ok("vorbis", "vorbis", 44100, 2, 0), true, ""},
		{"Opus in Ogg at 48 kHz output", ok("opus", "opus", 48000, 2, 0), true, ""},
		{"Opus mono", ok("opus", "opus", 48000, 1, 0), true, ""},

		{"no audio stream (video only)", ok("mp4", "", 0, 0, 0), false, "no audio stream"},
		{"MP4 with a video track", ok("mp4", "aac-lc", 44100, 2, 0), false, "container mp4"},
		{"unknown container", ok("matroska", "opus", 48000, 2, 0), false, "container matroska"},
		{"container name that is not a token", ok("/srv/music/x", "mp3", 44100, 2, 0), false, "container unknown"},
		{"FLAC in Ogg", ok("ogg", "flac", 44100, 2, 16), false, "container ogg"},
		{"HE-AAC in M4A", ok("m4a", "aac", 44100, 2, 0), false, "codec aac in m4a"},
		{"ALAC in M4A", ok("m4a", "alac", 44100, 2, 16), false, "codec alac"},
		{"float WAV", ok("wav", "pcm_f32le", 44100, 2, 32), false, "codec pcm_f32le"},
		{"8-bit WAV", ok("wav", "pcm_u8", 44100, 2, 8), false, "codec pcm_u8"},
		{"WAV with mismatched depth", ok("wav", "pcm_s24le", 44100, 2, 20), false, "20-bit"},
		{"zero channels", ok("flac", "flac", 44100, 0, 16), false, "invalid channel count"},
		{"absurd channel count", ok("flac", "flac", 44100, 1000, 16), false, "invalid channel count"},
		{"multichannel", ok("flac", "flac", 48000, 6, 24), false, "6 channels"},
		{"three channels", ok("wav", "pcm_s16le", 48000, 3, 16), false, "3 channels"},
		{"zero rate", ok("mp3", "mp3", 0, 2, 0), false, "invalid sample rate"},
		{"absurd rate", ok("flac", "flac", 10_000_000, 2, 24), false, "invalid sample rate"},
		{"96 kHz", ok("flac", "flac", 96000, 2, 24), false, "sample rate 96000 Hz"},
		{"32 kHz", ok("mp3", "mp3", 32000, 2, 0), false, "sample rate 32000 Hz"},
		{"Opus reported at 44.1 kHz", ok("opus", "opus", 44100, 2, 0), false, "Opus decoded at 44100 Hz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckProfile(tt.a)
			if tt.accept {
				if err != nil {
					t.Fatalf("CheckProfile = %v, want accepted", err)
				}
				return
			}
			var e *Error
			if !errors.As(err, &e) || e.Kind != KindUnsupported {
				t.Fatalf("CheckProfile = %v, want *Error of kind unsupported", err)
			}
			if !strings.Contains(e.Reason, tt.reason) {
				t.Errorf("reason = %q, want it to contain %q", e.Reason, tt.reason)
			}
			if strings.Contains(e.Reason, "/") {
				t.Errorf("reason %q holds a slash (IR-AUDIO-003)", e.Reason)
			}
		})
	}
}
