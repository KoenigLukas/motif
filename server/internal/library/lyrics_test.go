package library

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"unicode/utf16"
)

func line(ms int, text string) LyricsLine {
	return LyricsLine{At: time.Duration(ms) * time.Millisecond, Text: text}
}

// Verifies: FR-AUDIO-003
func TestParseLyrics(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, text string
		want       Lyrics
	}{
		{"times, notes and a line sung twice", "\uFEFF[ar:Ada]\r\n[00:12.50]Second\r\n[00:01.2][01:02:345]First\r\n", Lyrics{true, []LyricsLine{line(1200, "First"), line(12500, "Second"), line(62345, "First")}}},
		{"an offset lets the words come earlier", "[offset:+500]\n[00:00.10]A\n[00:02]B", Lyrics{true, []LyricsLine{line(0, "A"), line(1500, "B")}}},
		{"a time for each word", "[00:01.00]<00:01.00>One <00:01.50>two", Lyrics{true, []LyricsLine{line(1000, "One two")}}},
		{"a pause stays", "[00:01.00]One\n[00:05.00]\n[00:09.00]Two", Lyrics{true, []LyricsLine{line(1000, "One"), line(5000, ""), line(9000, "Two")}}},
		{"no times", "\n\nOne\nTwo\n\n\nThree\n\n", Lyrics{false, []LyricsLine{{Text: "One"}, {Text: "Two"}, {Text: ""}, {Text: "Three"}}}},
		{"only times", "[00:01.00]\n[00:02.00]", Lyrics{}},
		{"nothing", " \n", Lyrics{}},
	} {
		if got := ParseLyrics(c.text); got.Timed != c.want.Timed || !slices.Equal(got.Lines, c.want.Lines) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

// Verifies: FR-AUDIO-003
func TestLyricsInTags(t *testing.T) {
	t.Parallel()
	utf16LE := func(s string) string {
		b := []byte{0xFF, 0xFE}
		for _, u := range utf16.Encode([]rune(s)) {
			b = append(b, byte(u), byte(u>>8)) //nolint:gosec // test text
		}
		return string(b)
	}
	timed := "\x03eng\x02\x01\x00" + "One\x00\x00\x00\x03\xe8" + "Two\x00\x00\x00\x07\xd0"
	for name, c := range map[string]struct {
		id, frame string
		want      Lyrics
	}{
		"words":           {"USLT", "\x03engnote\x00One\nTwo", Lyrics{false, []LyricsLine{{Text: "One"}, {Text: "Two"}}}},
		"words in UTF-16": {"USLT", "\x01eng" + utf16LE("") + "\x00\x00" + utf16LE("Öl"), Lyrics{false, []LyricsLine{{Text: "Öl"}}}},
		"with times":      {"SYLT", timed, Lyrics{true, []LyricsLine{line(1000, "One"), line(2000, "Two")}}},
		"cut off":         {"SYLT", timed[:len(timed)-2], Lyrics{true, []LyricsLine{line(1000, "One")}}},
		"broken":          {"USLT", "\x03en", Lyrics{}},
	} {
		if got := id3Lyrics(c.id, []byte(c.frame)); got.Timed != c.want.Timed || !slices.Equal(got.Lines, c.want.Lines) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

// The file beside the song wins over its tags, and a song without words has
// none.
//
// Verifies: FR-AUDIO-003
func TestReadLyrics(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	frame := "\x03eng\x00In the tag"
	tag := "ID3\x03\x00\x00\x00\x00\x00" + string(rune(10+len(frame))) + "USLT\x00\x00\x00" + string(rune(len(frame))) + "\x00\x00" + frame //nolint:gosec // short
	put("a.mp3", tag)
	put("b.mp3", tag)
	put("b.lrc", "[00:01.00]In the file")
	put("c.mp3", "none")
	r := newRoot(t, KindServerFolder, dir, "", Options{})
	for rel, want := range map[string]string{"a.mp3": "In the tag", "b.mp3": "In the file", "c.mp3": ""} {
		l, err := r.ReadLyrics(t.Context(), rel)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if len(l.Lines) > 0 {
			got = l.Lines[0].Text
		}
		if got != want || l.Timed != (rel == "b.mp3") {
			t.Errorf("%s: %+v, want %q", rel, l, want)
		}
	}
}
