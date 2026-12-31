package samples

import "testing"

// Verifies: ADR 0190 (the seed names songs by title, so each is there once, and every file has a name of its own)
func TestCatalogueNamesAreUnique(t *testing.T) {
	titles, paths := map[string]bool{}, map[string]bool{}
	songs := Songs()
	for _, s := range songs {
		if paths[s.Path] {
			t.Errorf("two files are named %s", s.Path)
		}
		paths[s.Path] = true
		if !s.CopyOf && !s.Junk && titles[s.Title] {
			t.Errorf("two songs are called %s", s.Title)
		}
		titles[s.Title] = true
	}
	for _, title := range append([]string{Hidden}, Gone...) {
		Find(songs, title)
	}
	for _, a := range Albums {
		if a.SingerOf != nil && len(a.SingerOf) != len(a.Titles) || a.Discs > 1 && len(a.Titles)%a.Discs != 0 {
			t.Errorf("%s: singers or discs do not fit the songs", a.Name)
		}
	}
}
