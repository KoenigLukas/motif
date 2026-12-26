package main

import (
	"bytes"
	"strings"
	"testing"
)

type fakeDocker struct {
	ids        []string
	inspectOut string
	log        string
}

func (f fakeDocker) containerIDs(string) ([]string, error) { return f.ids, nil }
func (f fakeDocker) inspect([]string) ([]byte, error)      { return []byte(f.inspectOut), nil }
func (f fakeDocker) logs(string, int) (string, error)      { return f.log, nil }

const healthyStack = `[
 {"Id":"a1","Name":"/motif-staging-db-1","State":{"Status":"running","Health":{"Status":"healthy"}},"Config":{"Labels":{"com.docker.compose.service":"db"}}},
 {"Id":"b2","Name":"/motif-staging-server-1","State":{"Status":"running","Health":{"Status":"healthy"}},"Config":{"Labels":{
   "com.docker.compose.service":"server","io.motif.build.branch":"claude/x","org.opencontainers.image.revision":"abc1234",
   "io.motif.build.dirty":"true","org.opencontainers.image.created":"2026-11-19T10:00:00Z"}}}
]`

// Verifies: ADR 0025 (staging:status shows the deployed branch and commit and the health of every service)
func TestStatusHealthy(t *testing.T) {
	var out bytes.Buffer
	ok, err := run(&out, "motif-staging", fakeDocker{ids: []string{"a1", "b2"}, inspectOut: healthyStack})
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v\n%s", ok, err, out.String())
	}
	for _, want := range []string{"branch claude/x", "commit abc1234", "dirty: true", "db", "server"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
}
