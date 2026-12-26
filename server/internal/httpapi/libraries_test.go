package httpapi

import (
	"strings"
	"testing"
)

// Verifies: FR-AUDIO-012 ("A root must be a readable directory, without
// credential-bearing URLs or NAS-password fields"), DR-AUDIO-002 (no
// NAS-password field is stored)
func TestHasCredentials(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{"/srv/music", false},
		{"/mnt/@eaDir/music", false},
		{"/mnt/nas/music", false},
		{"//nas/music", false},
		{"nas:/export/music", false},
		{"smb://nas/music", false},
		{"/music/compass=north", false},
		{"//user:secret@nas/music", true},
		{"//user@nas/music", true},
		{`\\user@nas\music`, true},
		{"smb://user:secret@nas/music", true},
		{"user@nas:/export/music", true},
		{"//nas/music,password=secret", true},
		{"//nas/music,PASS=secret", true},
		{"//nas/music,credentials=/root/.smb", true},
		{"//nas/music,username=bob", true},
		{"//nas/music?user=bob", true},
		{"password=secret", true},
		{"/srv/music,pwd=x", true},
	}
	for _, tc := range tests {
		if got := hasCredentials(tc.value); got != tc.want {
			t.Errorf("hasCredentials(%q) = %v, want %v", tc.value, got, tc.want)
		}
	}
}

// Verifies: FR-AUDIO-012 (a root path and a mount source of at most 1024
// characters, counted as JSON Schema counts them, not in bytes)
func TestLibraryLocationLength(t *testing.T) {
	long := "/" + strings.Repeat("ü", 1023) // 1024 characters, 2047 bytes
	source := "//nas/" + strings.Repeat("ü", 1018)
	tests := []struct {
		name, rootPath string
		source         *string
		want           []FieldProblem
	}{
		{"non-ASCII root of 1024 characters", long, nil, nil},
		{"root of 1025 characters", long + "x", nil, []FieldProblem{{Field: "/rootPath", Problem: ProblemTooLong}}},
		{"non-ASCII source of 1024 characters", "/srv", &source, nil},
		{"source of 1025 characters", "/srv", new(source + "x"), []FieldProblem{{Field: "/expectedMountSource", Problem: ProblemTooLong}}},
	}
	for _, tc := range tests {
		got := libraryLocationProblems("server_folder", tc.rootPath, tc.source)
		if len(got) != len(tc.want) || (len(got) == 1 && got[0] != tc.want[0]) {
			t.Errorf("%s: problems %v, want %v", tc.name, got, tc.want)
		}
	}
}
