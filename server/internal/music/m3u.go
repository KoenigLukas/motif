package music

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"strings"
)

// WriteM3U writes songs as the text of an .m3u8 file, with their paths from
// the folder of the library.
func WriteM3U(songs []Song) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for _, s := range songs {
		name := s.Title
		if s.Artist != "" {
			name = s.Artist + " - " + s.Title
		}
		fmt.Fprintf(&b, "#EXTINF:%d,%s\n%s\n", int(s.Duration.Seconds()), oneLine.Replace(name), path.Join(s.Folder, s.FileName))
	}
	return b.String()
}

var oneLine = strings.NewReplacer("\r", " ", "\n", " ")

// m3uLine is a song as a playlist file names it.
type m3uLine struct {
	file string // folders and file name, with "/"
	name string // from #EXTINF, mostly "artist - title"
}

func (l m3uLine) String() string {
	if l.name != "" {
		return l.name
	}
	return path.Base(l.file)
}

// readM3U reads the songs of an .m3u or .m3u8 file, written on any system.
func readM3U(text string) (lines []m3uLine) {
	name := ""
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		line = strings.TrimSpace(line)
		if info, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			_, name, _ = strings.Cut(info, ",")
			name = strings.TrimSpace(name)
			continue
		}
		if line == "" || line[0] == '#' {
			continue
		}
		if strings.HasPrefix(line, "file:") {
			if u, err := url.Parse(line); err == nil {
				line = u.Path
			}
		}
		lines = append(lines, m3uLine{file: strings.ReplaceAll(line, `\`, "/"), name: name})
		name = ""
	}
	return lines
}

// indexed is a song of the index as playlist files are compared with it.
type indexed struct {
	Ref
	folders []string
	ext     string
	name    string // "artist - title"
}

// ReadM3U finds the songs a playlist file names, and says which it did not
// find. The music may lie elsewhere on the device the file comes from, and in
// another file type, so the file name and the folders next to it count.
func (r Reader) ReadM3U(ctx context.Context, text string) (found []Ref, missing []string, err error) {
	lines := readM3U(text)
	if len(lines) == 0 {
		return nil, nil, nil
	}
	rows, err := r.DB.Query(ctx, `SELECT library_id, item_id, folder, file_name, title, artist FROM music_tracks WHERE playable AND library_id = ANY($1) ORDER BY library_id, item_id`, r.Libraries)
	if err != nil {
		return nil, nil, wrap("read songs", err)
	}
	defer rows.Close()
	byFile, byName := map[string][]indexed{}, map[string]Ref{}
	for rows.Next() {
		var s indexed
		var folder, file, title, artist string
		if err := rows.Scan(&s.LibraryID, &s.ItemID, &folder, &file, &title, &artist); err != nil {
			return nil, nil, wrap("read songs", err)
		}
		var stem string
		s.folders, stem, s.ext = parts(path.Join(folder, file))
		s.name = Fold(artist + " - " + title)
		byFile[stem] = append(byFile[stem], s)
		if _, ok := byName[s.name]; !ok && artist != "" {
			byName[s.name] = s.Ref
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, wrap("read songs", err)
	}
	for _, l := range lines {
		song, ok := l.in(byFile)
		if !ok {
			song, ok = byName[Fold(l.name)]
		}
		if ok {
			found = append(found, song)
		} else {
			missing = append(missing, l.String())
		}
	}
	return found, missing, nil
}

// in finds the song whose path ends most like that of the line. A file name
// alone ("01.mp3") is enough only when no other song has it.
func (l m3uLine) in(byFile map[string][]indexed) (best Ref, ok bool) {
	folders, stem, ext := parts(l.file)
	name, most := Fold(l.name), -1
	for _, s := range byFile[stem] {
		like := 0
		for i, j := len(folders)-1, len(s.folders)-1; i >= 0 && j >= 0 && folders[i] == s.folders[j]; i, j = i-1, j-1 {
			like += 4
		}
		if name != "" && name == s.name {
			like += 6
		}
		if ok = ok || like > 0 || len(byFile[stem]) == 1; ext == s.ext {
			like++
		}
		if like > most {
			best, most = s.Ref, like
		}
	}
	return best, ok
}

// parts splits a path for comparing.
func parts(file string) (folders []string, stem, ext string) {
	all := strings.Split(Fold(file), "/")
	last := all[len(all)-1]
	ext = path.Ext(last)
	return all[:len(all)-1], strings.TrimSuffix(last, ext), ext
}
