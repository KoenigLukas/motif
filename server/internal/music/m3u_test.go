package music

import (
	"testing"
)

// Verifies: FR-AUDIO-013 (songs of a playlist file from another device are
// found by their file names, folders and names)
func TestSongsOfM3ULines(t *testing.T) {
	t.Parallel()
	byFile := map[string][]indexed{}
	for _, file := range []string{"Ada/Orbit/01 Moon.flac", "Ada/Orbit/01.flac", "Bo/Zoo/01.flac", "Bo/Zoo/01.mp3", "Bo/Áct.ogg"} {
		s := indexed{Ref: Ref{ItemID: file}}
		var stem string
		s.folders, stem, s.ext = parts(file)
		if file == "Bo/Zoo/01.flac" {
			s.name = "bo - tiger"
		}
		byFile[stem] = append(byFile[stem], s)
	}
	text := "\ufeff#EXTM3U\r\n#EXTINF:12,Ada - Moon\r\nD:\\Music\\Ada\\Orbit\\01 Moon.mp3\r\n\r\n/Volumes/NAS/Zoo/01.mp3\n" +
		"file:///home/x/Bo/%C3%81ct.ogg\n#EXTINF:3,Bo - Tiger\n01.wma\nX/01.flac\nhttp://radio.example/live\n"
	want := []string{"Ada/Orbit/01 Moon.flac", "Bo/Zoo/01.mp3", "Bo/Áct.ogg", "Bo/Zoo/01.flac", "", ""}
	lines := readM3U(text)
	if len(lines) != len(want) {
		t.Fatalf("lines = %v, want %d", lines, len(want))
	}
	for i, l := range lines {
		got, ok := l.in(byFile)
		if ok != (want[i] != "") || ok && got.ItemID != want[i] {
			t.Errorf("%v = %q (%v), want %q", l, got.ItemID, ok, want[i])
		}
	}
	if lines[0].String() != "Ada - Moon" || lines[1].String() != "01.mp3" {
		t.Errorf("names = %v", lines)
	}
}
