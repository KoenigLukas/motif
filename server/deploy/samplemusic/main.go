// Command samplemusic makes the music of staging (deploy/internal/samples):
// invented songs played by a small synthesizer, with drawn covers, words and
// real tags. The same files come out every time. stackseed runs it in the
// audio image, which has ffmpeg, on the volume of the server's libraries.
//
//	samplemusic -out /data/<library>
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/deploy/internal/samples"
)

func main() {
	out := flag.String("out", "", "folder for the music; it must exist")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "usage: samplemusic -out <folder>")
		os.Exit(2)
	}
	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "samplemusic:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	songs := samples.Songs()
	for i := range samples.Albums {
		a := &samples.Albums[i]
		dir := filepath.Dir(filepath.Join(out, samples.Find(songs, a.Titles[0]).Path))
		if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G301 -- the server reads it as another user.
			return err
		}
		if !a.NoCover && !a.NoTags {
			if err := writeCover(filepath.Join(dir, coverName(a)), uint64(i)); err != nil { // #nosec G115 -- small.
				return err
			}
		}
	}
	work, failed := make(chan samples.Song), make(chan error, len(songs))
	var wg sync.WaitGroup
	// Six at once: each holds a whole song in memory.
	for range min(runtime.NumCPU(), 6) {
		wg.Go(func() {
			for s := range work {
				failed <- writeSong(out, s)
			}
		})
	}
	for _, s := range songs {
		work <- s
	}
	close(work)
	wg.Wait()
	close(failed)
	var err error
	for e := range failed {
		err = errors.Join(err, e)
	}
	for i := range samples.Albums {
		if a := &samples.Albums[i]; a.EmbeddedCover {
			err = errors.Join(err, os.Remove(filepath.Join(out, filepath.Dir(samples.Find(songs, a.Titles[0]).Path), coverName(a))))
		}
	}
	if err != nil {
		return err
	}
	// The server takes the time of a file for the day it was added: every album
	// has a day of its own, the first of the catalogue the newest.
	for _, s := range songs {
		day := time.Now().AddDate(0, 0, -1)
		if s.Album != nil {
			day = time.Now().AddDate(0, 0, -1-9*slices.IndexFunc(samples.Albums, func(a samples.Album) bool { return a.Name == s.Album.Name }))
		}
		day = day.Truncate(24 * time.Hour).Add(time.Duration(s.Track) * time.Minute)
		if err := os.Chtimes(filepath.Join(out, filepath.FromSlash(s.Path)), day, day); err != nil {
			return err
		}
	}
	fmt.Printf("made %d files\n", len(songs))
	return give(out)
}

// coverName names the picture beside the songs. One that belongs into the
// files has a name that the server would not take for a cover.
func coverName(a *samples.Album) string {
	if a.EmbeddedCover {
		return ".picture.jpg"
	}
	return "cover.jpg"
}

func writeSong(out string, s samples.Song) error {
	path := filepath.Join(out, filepath.FromSlash(s.Path))
	if s.Junk {
		return os.WriteFile(path, []byte("This is no music.\n"), 0o644) // #nosec G306 -- as above.
	}
	a := s.Album
	rng := rand.New(rand.NewPCG(uint64(s.Index), 42))                                                     // #nosec G115,G404 -- invented music.
	t := tune{style: a.Style, seed: uint64(s.Index), seconds: a.Seconds + rng.IntN(15), gain: a.Loudness} // #nosec G115 -- small.
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-f", "s16le", "-ar", strconv.Itoa(rate), "-ac", "2", "-i", "-"}
	if a.EmbeddedCover {
		args = append(args, "-i", filepath.Join(filepath.Dir(filepath.Join(out, filepath.FromSlash(samples.Find(samples.Songs(), a.Titles[0]).Path))), coverName(a)),
			"-map", "0:a", "-map", "1:v", "-c:v", "copy", "-disposition:v", "attached_pic")
	}
	args = append(args, map[string][]string{
		"mp3":  {"-c:a", "libmp3lame", "-b:a", "96k", "-id3v2_version", "3"},
		"flac": {"-c:a", "flac", "-sample_fmt", "s16"},
		"m4a":  {"-c:a", "aac", "-b:a", "96k"},
		"ogg":  {"-c:a", "libvorbis", "-q:a", "2"},
		"opus": {"-c:a", "libopus", "-b:a", "64k"},
	}[a.Codec]...)
	args = append(args, "-map_metadata", "-1", "-fflags", "+bitexact", "-flags:a", "+bitexact")
	if !a.NoTags {
		tags := []string{"title=" + s.Title, "artist=" + s.Artist, "album=" + a.Name, "album_artist=" + a.Artist, "genre=" + a.Genre, "date=" + strconv.Itoa(a.Year), "track=" + strconv.Itoa(s.Track)}
		if s.Disc > 0 {
			tags = append(tags, fmt.Sprintf("disc=%d/%d", s.Disc, a.Discs))
		}
		if a.Words == samples.PlainWords {
			tags = append(tags, "LYRICS="+plainWords(t))
		}
		for _, tag := range tags {
			args = append(args, "-metadata", tag)
		}
	}
	if a.Words == samples.TimedWords {
		if err := os.WriteFile(strings.TrimSuffix(path, filepath.Ext(path))+".lrc", []byte(words(t)), 0o644); err != nil { // #nosec G306 -- as above.
			return err
		}
	}
	cmd := exec.Command("ffmpeg", append(args, path)...) // #nosec G204 -- fixed program, arguments from the catalogue.
	cmd.Stdin = bytes.NewReader(t.render())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w: %s", path, err, stderr.String())
	}
	return os.Chmod(path, 0o644) // #nosec G302 -- as above.
}

// serverUser is the user of the server's image. The music is its own, so a
// manager can upload, delete and give an album a cover there.
const serverUser = 65532

func give(out string) error {
	if os.Getuid() != 0 {
		return nil
	}
	return filepath.WalkDir(out, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(path, serverUser, serverUser) // #nosec G122 -- nobody else writes to the volume now.
	})
}
