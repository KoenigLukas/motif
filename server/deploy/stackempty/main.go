// Command stackempty empties the local staging stack (`task staging:refill`):
// it stops its containers, deletes what their data volumes hold and starts the
// same containers again, so the server migrates a new database and
// stackadmin and stackseed can fill it with the same data as every time.
//
//	stackempty -project motif-staging -dir .staging
//
// The containers are not made anew: the build on staging, its settings and its
// mounted folders stay, whichever branch it came from. The secrets in -dir stay
// too, so a browser that trusts the certificate goes on trusting it; only the
// administrator's credential files and stackseed's marker go.
//
// It can only touch staging. It takes no project but those in projects, and
// before it changes anything it checks that -dir holds the database password of
// that stack (another checkout has other secrets, TI-016) and that every volume
// belongs to it and to no other. Folders of the host that a container mounts,
// such as the owner's music, are never opened for writing: only volumes are
// mounted where something is deleted.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/KoenigLukas/motif/server/deploy/internal/dockercli"
	"github.com/KoenigLukas/motif/server/deploy/internal/stackfiles"
	"github.com/KoenigLukas/motif/server/internal/keys"
)

// projects are the Compose projects that may be emptied: staging, and the copy
// of it that a change to this program is tried on.
var projects = []string{"motif-staging", "motif-staging-test"}

func main() {
	if err := run(os.Args[1:], os.Stdout, dockercli.Run); err != nil {
		fmt.Fprintf(os.Stderr, "stackempty: %v\n", err)
		os.Exit(1)
	}
}

// runner is dockercli.Run, or what a test puts in its place.
type runner func(args ...string) (string, error)

type mountedContainer struct {
	ID     string `json:"Id"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	Mounts []struct {
		Type string `json:"Type"`
		Name string `json:"Name"`
	} `json:"Mounts"`
}

func run(args []string, stdout io.Writer, d runner) error {
	flags := flag.NewFlagSet("stackempty", flag.ContinueOnError)
	project := flags.String("project", "", "Compose project of the staging stack (required)")
	dir := flags.String("dir", "", "its secrets folder (required)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *project == "" || *dir == "" || flags.NArg() > 0 {
		return errors.New("usage: stackempty -project motif-staging -dir .staging")
	}
	if !slices.Contains(projects, *project) {
		return fmt.Errorf("refused: %q is not the staging stack", *project)
	}

	cs, err := containers(d, *project)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(cs, func(c mountedContainer) bool { return c.Config.Labels[dockercli.ServiceLabel] == "db" })
	if i < 0 {
		return fmt.Errorf("%s has no database container; run task staging:up first", *project)
	}
	db := cs[i]
	if err := checkFolder(d, db, *dir); err != nil {
		return err
	}
	volumes, err := ownVolumes(d, *project, cs)
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "emptying %s: %s\n", *project, strings.Join(volumes, ", "))
	if _, err := d("compose", "-p", *project, "--profile", "*", "stop"); err != nil {
		return err
	}
	// From here on the data is incomplete, so staging:up has to fill it again even when a step below fails.
	for _, name := range []string{stackfiles.SeededFile, stackfiles.AdminUsernameFile, stackfiles.AdminPasswordFile} {
		if err := os.Remove(filepath.Join(*dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if _, err := d(wipeArgs(db.Config.Image, volumes)...); err != nil {
		return fmt.Errorf("%w (staging is stopped; run task staging:refill again)", err)
	}
	if _, err := d("compose", "-p", *project, "--profile", "*", "start", "--wait", "--wait-timeout", "600"); err != nil {
		return fmt.Errorf("%w (staging is empty but did not start; see task staging:status)", err)
	}
	fmt.Fprintln(stdout, "staging is empty and runs again")
	return nil
}

func containers(d runner, project string) ([]mountedContainer, error) {
	out, err := d("ps", "-a", "-q", "--filter", "label="+dockercli.ProjectLabel+"="+project)
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(out)
	if len(ids) == 0 {
		return nil, fmt.Errorf("%s has no containers; run task staging:up first", project)
	}
	return inspect[mountedContainer](d, append([]string{"inspect"}, ids...)...)
}

func inspect[T any](d runner, args ...string) ([]T, error) {
	out, err := d(args...)
	if err != nil {
		return nil, err
	}
	var all []T
	if err := json.Unmarshal([]byte(out), &all); err != nil {
		return nil, fmt.Errorf("docker %s output: %w", args[0], err)
	}
	return all, nil
}

// checkFolder compares the database password of dir with the one the database
// container reads. The container may be stopped.
func checkFolder(d runner, db mountedContainer, dir string) error {
	want, err := os.ReadFile(filepath.Join(dir, keys.DatabasePasswordFile)) // #nosec G304 -- the task names the staging folder.
	if err != nil {
		return err
	}
	got, err := d("run", "--rm", "--network", "none", "--volumes-from", db.ID+":ro", "--entrypoint", "cat", db.Config.Image, "/run/secrets/db-password")
	if err != nil {
		return err
	}
	if strings.TrimSpace(got) != strings.TrimSpace(string(want)) {
		return fmt.Errorf("refused: the secrets in %s are not those of the running stack; run this in the checkout that staging was started from (TI-016)", dir)
	}
	return nil
}

// ownVolumes lists the volumes the containers mount. It fails on one that
// Compose did not make for project or that a container outside it mounts too.
func ownVolumes(d runner, project string, cs []mountedContainer) ([]string, error) {
	var names []string
	for _, c := range cs {
		for _, m := range c.Mounts {
			if m.Type == "volume" && !slices.Contains(names, m.Name) {
				names = append(names, m.Name)
			}
		}
	}
	if len(names) == 0 {
		return nil, errors.New("the stack has no volumes")
	}
	slices.Sort(names)
	type volume struct {
		Name   string            `json:"Name"`
		Labels map[string]string `json:"Labels"`
	}
	volumes, err := inspect[volume](d, append([]string{"volume", "inspect"}, names...)...)
	if err != nil {
		return nil, err
	}
	for _, v := range volumes {
		if v.Labels[dockercli.ProjectLabel] != project {
			return nil, fmt.Errorf("refused: the volume %s does not belong to %s", v.Name, project)
		}
		users, err := d("ps", "-a", "--filter", "volume="+v.Name, "--format", `{{.Label "`+dockercli.ProjectLabel+`"}}`)
		if err != nil {
			return nil, err
		}
		for _, user := range strings.Split(strings.TrimSpace(users), "\n") {
			if user != project {
				return nil, fmt.Errorf("refused: a container outside %s uses the volume %s", project, v.Name)
			}
		}
	}
	return names, nil
}

// wipeArgs deletes what the volumes hold, not the volumes: their top folders
// keep the owner that the images gave them.
func wipeArgs(image string, volumes []string) []string {
	args := []string{"run", "--rm", "--network", "none", "--user", "0:0", "--entrypoint", "find"}
	var folders []string
	for _, v := range volumes {
		folder := path.Join("/empty", v)
		args = append(args, "--mount", "type=volume,source="+v+",target="+folder+",volume-nocopy")
		folders = append(folders, folder)
	}
	args = append(append(args, image), folders...)
	return append(args, "-mindepth", "1", "-delete")
}
