package cli

import (
	"context"
	"flag"
	"fmt"

	"github.com/KoenigLukas/motif/server/internal/dockerlogs"
	"github.com/KoenigLukas/motif/server/internal/logging"
)

// runDockerLogs implements `motif-server docker-logs`: it lets the log collector
// read the logs of one Compose project, and nothing else, through the Docker
// socket (ADR 0187), until ctx ends. With --check it asks a running one whether
// it reaches Docker. It reads no configuration file and no secret.
func runDockerLogs(ctx context.Context, args []string, env Env) int {
	fs := flag.NewFlagSet("motif-server docker-logs", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	listen := fs.String("listen", "", "the socket for the collector (required)")
	project := fs.String("project", "", "the Compose project whose logs can be read (required without --check)")
	docker := fs.String("docker", "/var/run/docker.sock", "the Docker socket")
	check := fs.Bool("check", false, "ask the running filter at --listen whether it reaches Docker")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *listen == "" || *check == (*project != "") || fs.NArg() > 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: motif-server docker-logs --listen <socket> (--project <name> [--docker <socket>] | --check)")
		return ExitUsage
	}
	if *check {
		if err := dockerlogs.Answers(ctx, *listen); err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "motif-server docker-logs: %v\n", err)
			return ExitFailure
		}
		return ExitOK
	}
	log := logging.Component(logging.New(env.Stdout, "info"), "docker-logs")
	log.Info("answering the log collector", "project", *project)
	if err := dockerlogs.New(*docker, *project, log).Serve(ctx, *listen); err != nil {
		log.Error("not answering", "error", err.Error())
		return ExitFailure
	}
	log.Info("stopped")
	return ExitOK
}
