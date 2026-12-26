// Command stackstatus implements `task staging:status` (ADR 0025): it shows
// which branch and commit the Compose project motif-staging runs, whether the
// tree was dirty, when the image was built and whether every service is
// healthy. When the server container keeps failing it checks its log for the
// newer-database refusal (DR-SYS-001) and names the remedy.
//
// It talks to the docker CLI directly, with no Compose files, so it works from
// any checkout and needs no shell, which keeps the task portable.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
)

func main() {
	project := "motif-staging"
	if len(os.Args) > 1 {
		project = os.Args[1]
	}
	ok, err := run(os.Stdout, project, dockerCLI{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "stackstatus: %v\n", err)
		os.Exit(1)
	}
	if !ok {
		os.Exit(1)
	}
}

// docker is the part of the docker CLI the report needs.
type docker interface {
	// containerIDs lists all containers (also stopped ones) of a Compose project.
	containerIDs(project string) ([]string, error)
	inspect(ids []string) ([]byte, error)
	logs(id string, tail int) (string, error)
}

type dockerCLI struct{}

func (dockerCLI) containerIDs(project string) ([]string, error) {
	out, err := exec.Command("docker", "ps", "-a", "-q", "--filter", "label=com.docker.compose.project="+project).Output() // #nosec G204 -- fixed docker arguments; project and ids come from docker itself.
	if err != nil {
		return nil, fmt.Errorf("docker ps: %w (is Docker running?)", err)
	}
	return strings.Fields(string(out)), nil
}

func (dockerCLI) inspect(ids []string) ([]byte, error) {
	out, err := exec.Command("docker", append([]string{"inspect"}, ids...)...).Output() // #nosec G204 -- fixed docker arguments; project and ids come from docker itself.
	if err != nil {
		return nil, fmt.Errorf("docker inspect: %w", err)
	}
	return out, nil
}

func (dockerCLI) logs(id string, tail int) (string, error) {
	out, err := exec.Command("docker", "logs", "--tail", fmt.Sprint(tail), id).CombinedOutput() // #nosec G204 -- fixed docker arguments; project and ids come from docker itself.
	return string(out), err
}

type container struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	State struct {
		Status     string `json:"Status"`
		Restarting bool   `json:"Restarting"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	RestartCount int `json:"RestartCount"`
	Config       struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

// service names the Compose service of a container.
func (c container) service() string { return c.Config.Labels["com.docker.compose.service"] }

// healthy is true for a running container that is healthy, or running without
// a health check.
func (c container) healthy() bool {
	if c.State.Status != "running" || c.State.Restarting {
		return false
	}
	return c.State.Health == nil || c.State.Health.Status == "healthy"
}

func (c container) describe() string {
	state := c.State.Status
	if c.State.Health != nil {
		state += ", " + c.State.Health.Status
	}
	if c.RestartCount > 0 {
		state += fmt.Sprintf(", restarted %d times", c.RestartCount)
	}
	return state
}

// newerDatabaseMarker is part of the message of migrate.NewerDatabaseError.
const newerDatabaseMarker = "is newer than the newest migration"

// run prints the report and returns whether every service is healthy.
func run(w io.Writer, project string, d docker) (bool, error) {
	ids, err := d.containerIDs(project)
	if err != nil {
		return false, err
	}
	if len(ids) == 0 {
		fmt.Fprintf(w, "Project %s has no containers. Run `task staging:init` and `task staging:up`.\n", project)
		return false, nil
	}
	raw, err := d.inspect(ids)
	if err != nil {
		return false, err
	}
	var cs []container
	if err := json.Unmarshal(raw, &cs); err != nil {
		return false, fmt.Errorf("docker inspect output: %w", err)
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].service() < cs[j].service() })

	all := true
	for _, c := range cs {
		if c.service() == "server" {
			l := c.Config.Labels
			fmt.Fprintf(w, "Deployed: branch %s, commit %s (working tree dirty: %s), built %s\n",
				l["io.motif.build.branch"], l["org.opencontainers.image.revision"], l["io.motif.build.dirty"], l["org.opencontainers.image.created"])
		}
	}
	for _, c := range cs {
		mark := "ok"
		if !c.healthy() {
			mark = "NOT HEALTHY"
			all = false
		}
		fmt.Fprintf(w, "  %-10s %-12s %s\n", c.service(), mark, c.describe())
	}
	for _, c := range cs {
		if c.service() != "server" || c.healthy() {
			continue
		}
		logs, _ := d.logs(c.ID, 100)
		if strings.Contains(logs, newerDatabaseMarker) {
			fmt.Fprintln(w, "\nThe server refuses to start: the staging database is newer than this branch's migrations (FR-OPS-010).")
			fmt.Fprintln(w, "Staging last ran a branch with newer migrations. Update to that branch, or run `task staging:reset` to drop the staging data.")
		} else {
			fmt.Fprintln(w, "\nThe server is not healthy. Look at its log: docker logs "+strings.TrimPrefix(c.Name, "/"))
		}
	}
	return all, nil
}
