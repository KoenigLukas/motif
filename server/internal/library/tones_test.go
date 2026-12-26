package library

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// tones are the committed tone fixtures (deploy/library-fixture/tones, FEAT-040.3)
// with the SHA-256 their README records.
var tones = []struct {
	name   string
	format string
	sha256 string
}{
	{"tone-440hz.mp3", "mp3", "9908eac1b2b243f01defa8b87c4da3830781be31d6051f35fb79c67b55db7a56"},
	{"tone-523hz.flac", "flac", "b467a10943958b96358b6aabf7224f5a7737c30dbde7819008024af0e99a2ab2"},
	{"tone-587hz-16bit.wav", "wav", "82c18e4bd628d3d267af44cc122cc622c7fe17b6426976ac15e5a18c40a31df6"},
	{"tone-659hz-24bit.wav", "wav", "9f7d8006ffcd6514146aeedc87189c9f6ec4b7f63e0933c963982e4f971f0cc4"},
	{"tone-698hz.m4a", "m4a", "bb443c5cb49866272725c7dc373a799b90eec8ea0f37ff0c3ae2df633ecb694c"},
	{"tone-784hz.ogg", "vorbis", "016fd6bd32de43e2b866a13122c3a656a5be6be7863cd52b6107bb8efb48d52c"},
	{"tone-880hz.opus", "opus", "7540fc2a042e3d901e74338c37102ceb03a13f2bf6f9d03dbe36ec2184f80a57"},
}

func readTone(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "library-fixture", "tones", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Verifies: FR-AUDIO-011, FR-AUDIO-022 (the probe accepts every tone and the
// duration reader reads about 3 s from it); settles the FEAT-017 backlog
// acceptance "M4A and MP3 acceptances wait for the real decoder" at the
// probe level.
func TestToneFixturesProbeAndDuration(t *testing.T) {
	for _, tc := range tones {
		b := readTone(t, tc.name)
		p := Probe(bytes.NewReader(b))
		// ffmpeg 7's M4A carries an explicit SBR extension with
		// sbrPresentFlag 0 (12 10 56 e5 00): plain AAC-LC, supported.
		want := tc.format
		if want == "m4a" {
			want = "aac-lc" // the probe names an M4A by its codec
		}
		if p.Verdict != ProbeSupported || p.Format != want {
			t.Errorf("%s: probe %+v, want supported %s", tc.name, p, want)
		}
		d, ok := Duration(bytes.NewReader(b), int64(len(b)))
		if !ok || d < 2900*time.Millisecond || d > 3100*time.Millisecond {
			t.Errorf("%s: duration %s %v, want 3 s within 100 ms", tc.name, d, ok)
		}
	}
}
