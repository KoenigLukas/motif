// Command pkgversion prints the version of the node package, computed from git
// (ADR 0020, ADR 0121 point 6). The binary reports the same string.
//
//	a tag vX.Y.Z or vX.Y.Z-rc.N at HEAD   X.Y.Z or X.Y.Z~rc.N
//	commits after it                      <that>+dev.<UTC commit time>.g<sha>
//	a modified working tree               X.Y.Z+dev.<UTC commit time>.g<sha>.dirty
//
// Without any such tag the base is 0.0.0. PACKAGE_VERSION overrides the
// result. dpkg sorts a dev build above its tag and below the next release.
package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	tagPattern = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)(?:-rc\.(\d+))?$`)
	// overridePattern is a Debian upstream version without epoch or revision.
	overridePattern = regexp.MustCompile(`^[0-9][A-Za-z0-9.+~]*$`)
)

// commit is what git says about HEAD.
type commit struct {
	merged []string // tags reachable from HEAD
	atHead []string // tags on HEAD itself
	time   time.Time
	sha    string
	dirty  bool
}

type release struct {
	tag                 string
	major, minor, patch int
	rc                  int // 0 is the final release
}

func parse(tag string) (release, bool) {
	m := tagPattern.FindStringSubmatch(tag)
	if m == nil {
		return release{}, false
	}
	var n [4]int
	for i, s := range m[1:] {
		if s == "" {
			continue
		}
		v, err := strconv.Atoi(s)
		if err != nil {
			return release{}, false
		}
		n[i] = v
	}
	return release{tag: tag, major: n[0], minor: n[1], patch: n[2], rc: n[3]}, true
}

func compare(a, b release) int {
	// A final release is above its candidates.
	rank := func(r release) int {
		if r.rc == 0 {
			return int(^uint(0) >> 1)
		}
		return r.rc
	}
	return cmp.Or(cmp.Compare(a.major, b.major), cmp.Compare(a.minor, b.minor),
		cmp.Compare(a.patch, b.patch), cmp.Compare(rank(a), rank(b)))
}

func (r release) String() string {
	s := fmt.Sprintf("%d.%d.%d", r.major, r.minor, r.patch)
	if r.rc > 0 {
		s += "~rc." + strconv.Itoa(r.rc)
	}
	return s
}

// packageVersion is the version of a build of c, after the highest release
// tag reachable from it.
func packageVersion(c commit) string {
	var releases []release
	for _, t := range c.merged {
		if r, ok := parse(t); ok {
			releases = append(releases, r)
		}
	}
	base, tagged := "0.0.0", false
	if len(releases) > 0 {
		top := slices.MaxFunc(releases, compare)
		base, tagged = top.String(), slices.Contains(c.atHead, top.tag)
	}
	if !tagged || c.dirty { // a bare "X.Y.Z.dirty" would sort above every dev build
		base += "+dev." + c.time.UTC().Format("20060102150405") + ".g" + c.sha
	}
	if c.dirty {
		base += ".dirty"
	}
	return base
}

func git(args ...string) (string, error) {
	out, err := exec.Command("git", args...).Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(exit.Stderr)))
	}
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func head() (commit, error) {
	var c commit
	var errs []error
	read := func(args ...string) string {
		s, err := git(args...)
		errs = append(errs, err)
		return s
	}
	c.merged = strings.Fields(read("tag", "--merged", "HEAD", "--list", "v*"))
	c.atHead = strings.Fields(read("tag", "--points-at", "HEAD", "--list", "v*"))
	log := strings.Fields(read("log", "-1", "--abbrev=12", "--format=%h %ct"))
	// `task package` has looked already; on a slow file system that takes a
	// minute.
	if known := os.Getenv("BUILD_DIRTY"); known != "" {
		c.dirty = known == "true"
	} else {
		c.dirty = read("status", "--porcelain") != ""
	}
	if err := errors.Join(errs...); err != nil {
		return commit{}, err
	}
	if len(log) != 2 {
		return commit{}, fmt.Errorf("unexpected git log output %q", log)
	}
	seconds, err := strconv.ParseInt(log[1], 10, 64)
	if err != nil {
		return commit{}, fmt.Errorf("commit time: %w", err)
	}
	c.sha, c.time = log[0], time.Unix(seconds, 0)
	return c, nil
}

func run(override string, read func() (commit, error), stdout, stderr io.Writer) int {
	v := override
	if v == "" {
		c, err := read()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "pkgversion: %v\n", err)
			return 1
		}
		v = packageVersion(c)
	} else if !overridePattern.MatchString(v) {
		_, _ = fmt.Fprintf(stderr, "pkgversion: PACKAGE_VERSION %q is not a package version (digits, letters, . + ~)\n", v)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, v)
	return 0
}

func main() {
	os.Exit(run(os.Getenv("PACKAGE_VERSION"), head, os.Stdout, os.Stderr))
}
