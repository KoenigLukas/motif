package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
)

// Invented words, put together line by line.
var (
	verse = []string{
		"The kitchen light is still on", "I hear the river through the wall", "You left your coat beside the door",
		"The last train hums a quiet song", "We count the windows, one by one", "The kettle knows our names by now",
		"A paper moon above the stairs", "The street is silver after rain", "I kept the letter in a shoe",
		"The garden sleeps with open eyes", "The radio forgot the time", "Your shadow learned to dance alone",
	}
	chorus = []string{
		"So turn it up in every room", "Let it follow where we go", "From the cellar to the moon",
		"There is a song the hallways know", "Turn it up in every room", "Softly now, and then once more",
	}
)

// words are the lines of a song with the time each is sung at, two bars a
// line, with a pause before each chorus.
func words(s tune) string {
	rng := rand.New(rand.NewPCG(s.seed, 7)) // #nosec G404 -- invented words.
	line := 60 / float64(sounds[s.style].bpm) * 8
	for line < 3 {
		line *= 2
	}
	var b strings.Builder
	from := rng.IntN(len(verse))
	for i, n := 0, 0; ; i++ {
		at := line * float64(i+1)
		if at > float64(s.seconds)-line/2 {
			break
		}
		text := ""
		switch part := i % 10; {
		case part < 4:
			text = verse[(from+n)%len(verse)]
			n++
		case part > 4 && part < 9:
			text = chorus[part-5]
		}
		fmt.Fprintf(&b, "[%02d:%05.2f]%s\n", int(at)/60, at-float64(int(at)/60*60), text)
	}
	return b.String()
}

// plainWords are the lines without their times.
func plainWords(s tune) string {
	var b strings.Builder
	for line := range strings.Lines(words(s)) {
		_, text, _ := strings.Cut(line, "]")
		b.WriteString(text)
	}
	return b.String()
}
