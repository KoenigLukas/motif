package decoder

import (
	"fmt"
	"regexp"
)

// Analysis is what the helper's ffprobe found in a file, mapped to motif names.
type Analysis struct {
	// Format is the container: flac, wav, mp3, m4a, vorbis or opus (Ogg is
	// named by its codec) inside the profile; outside it another short name,
	// such as "mp4" for an MP4 file with a video track, "ogg" for an Ogg stream
	// that is neither Vorbis nor Opus, or the first name ffprobe gives.
	Format string `json:"format"`
	// Codec is ffprobe's codec name of the first audio stream (flac, mp3,
	// pcm_s16le, pcm_s24le, vorbis, opus, ...), except AAC, which is "aac-lc"
	// for the LC profile and "aac" for any other. Empty when the file has no
	// audio stream.
	Codec         string `json:"codec"`
	SampleRate    int    `json:"sampleRate"`
	Channels      int    `json:"channels"`
	BitsPerSample int    `json:"bitsPerSample"`
	// DurationMs is nil when ffprobe reports no duration.
	DurationMs *int64 `json:"durationMs,omitempty"`
}

// FailureKind classifies a refused or failed file. The values are the codes
// of lastItemError in the App API (contracts/openapi/app-api.yaml).
type FailureKind string

// The failure kinds.
const (
	KindUnsupported FailureKind = "unsupported"
	KindCorrupt     FailureKind = "corrupt"
	KindUnreadable  FailureKind = "unreadable"
)

// valid reports whether k is one of the three kinds.
func (k FailureKind) valid() bool {
	return k == KindUnsupported || k == KindCorrupt || k == KindUnreadable
}

// Error is a refused or failed file. Reason is a short phrase for logs and
// file errors; it never holds a host path (IR-AUDIO-003).
type Error struct {
	Kind   FailureKind
	Reason string
	// Timeout: the decoder gave nothing within the open's bound
	// (Client.FirstPCMTimeout). A slow host looks the same as a hung share or
	// a stuck decode, so it is no proof of a bad file (BUG-086).
	Timeout bool
}

func (e *Error) Error() string {
	if e.Reason == "" {
		return "decoder: " + string(e.Kind)
	}
	return "decoder: " + string(e.Kind) + ": " + e.Reason
}

// profileCodecs is the input profile of FR-AUDIO-011 (D-064): per container
// the codecs it may carry, and for each the bits per sample it must have
// (0: any; ffprobe reports none for lossy codecs, and native FLAC is accepted
// at any depth ffmpeg decodes).
var profileCodecs = map[string]map[string]int{
	"flac":   {"flac": 0},
	"wav":    {"pcm_s16le": 16, "pcm_s24le": 24}, // signed-integer 16/24-bit PCM only
	"mp3":    {"mp3": 0},
	"m4a":    {"aac-lc": 0}, // AAC-LC only: HE-AAC, ALAC and others are outside
	"vorbis": {"vorbis": 0},
	"opus":   {"opus": 0},
}

// Absolute bounds before the profile is applied, so a nonsensical analysis
// is called out as such in the reason.
const (
	maxSaneRate     = 768000
	maxSaneChannels = 64
)

// CheckProfile returns nil when a is in the FR-AUDIO-011 input profile, and
// an *Error of KindUnsupported otherwise. The limits:
//
//   - container and codec: native FLAC; WAV with signed-integer 16 or 24-bit
//     PCM (little-endian, as RIFF WAVE stores it); MP3; AAC-LC in M4A (an
//     MP4 with a video track is refused); Vorbis in Ogg; Opus in Ogg;
//   - channels: 1 or 2 (mono is mapped to both output channels; multichannel
//     has no first-release commitment, FR-AUDIO-011);
//   - sample rate: 44100 or 48000 Hz (44.1 kHz is resampled to 48 kHz,
//     NFR-AUDIO-004); Opus only at 48000 Hz, its decoded output rate, which is
//     what ffprobe reports for every Opus stream.
func CheckProfile(a Analysis) error {
	if a.Codec == "" {
		return unsupported("no audio stream")
	}
	codecs, ok := profileCodecs[a.Format]
	if !ok {
		return unsupported(fmt.Sprintf("container %s is not in the input profile", safeName(a.Format)))
	}
	wantBits, ok := codecs[a.Codec]
	if !ok {
		return unsupported(fmt.Sprintf("codec %s in %s is not in the input profile", safeName(a.Codec), a.Format))
	}
	if wantBits != 0 && a.BitsPerSample != 0 && a.BitsPerSample != wantBits {
		return unsupported(fmt.Sprintf("%d-bit samples", a.BitsPerSample))
	}
	switch {
	case a.Channels <= 0 || a.Channels > maxSaneChannels:
		return unsupported("invalid channel count")
	case a.Channels > 2:
		return unsupported(fmt.Sprintf("%d channels", a.Channels))
	}
	switch {
	case a.SampleRate <= 0 || a.SampleRate > maxSaneRate:
		return unsupported("invalid sample rate")
	case a.Format == "opus" && a.SampleRate != 48000:
		return unsupported(fmt.Sprintf("Opus decoded at %d Hz", a.SampleRate))
	case a.SampleRate != 44100 && a.SampleRate != 48000:
		return unsupported(fmt.Sprintf("sample rate %d Hz", a.SampleRate))
	}
	return nil
}

func unsupported(reason string) *Error {
	return &Error{Kind: KindUnsupported, Reason: reason}
}

var namePattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// reasonPattern is what a reason from the helper may look like: a short
// phrase without slashes, so it cannot carry a path.
var reasonPattern = regexp.MustCompile(`^[A-Za-z0-9 ,.()'-]{1,120}$`)

// safeName returns s when it is a short lower-case token, so a reason never
// carries anything a peer sent that could be a path.
func safeName(s string) string {
	if namePattern.MatchString(s) {
		return s
	}
	return "unknown"
}
