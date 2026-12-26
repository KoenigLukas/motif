package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// imageConfig is the configuration file of the server image.
var imageConfig = filepath.Join("..", "..", "deploy", "config", "motif-server.yaml")

// yamlKeys lists the leaf key paths of a YAML mapping.
func yamlKeys(n *yaml.Node, prefix string) []string {
	var out []string
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := join(prefix, n.Content[i].Value)
		if v := n.Content[i+1]; v.Kind == yaml.MappingNode {
			out = append(out, yamlKeys(v, key)...)
			continue
		}
		out = append(out, key)
	}
	return out
}

// The image configuration lists every key, so operators see each setting,
// and its account and request settings are the defaults.
//
// Verifies: FR-OPS-007 (every setting is shown in the shipped file)
func TestImageConfigListsEveryKey(t *testing.T) {
	data, err := os.ReadFile(imageConfig)
	if err != nil {
		t.Fatal(err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	got := yamlKeys(doc.Content[0], "")
	var want []string
	for _, kv := range KeyList() {
		want = append(want, kv[0])
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("image configuration keys:\n got %v\nwant %v", got, want)
	}

	cfg, err := Load(imageConfig, nil)
	if err != nil {
		t.Fatal(err)
	}
	def := defaults()
	if cfg.Auth != def.Auth || cfg.Requests != def.Requests {
		t.Errorf("image configuration auth %+v requests %+v, want the defaults %+v %+v", cfg.Auth, cfg.Requests, def.Auth, def.Requests)
	}
	if cfg.Events != def.Events {
		t.Errorf("image configuration events %+v, want the defaults %+v", cfg.Events, def.Events)
	}
	// The default offline timeout is three heartbeat intervals; the file
	// states it.
	wantNodes := def.Nodes
	wantNodes.OfflineTimeout = Duration(OfflineTimeoutPeriods * def.Nodes.HeartbeatInterval.Std())
	if cfg.Nodes != wantNodes {
		t.Errorf("image configuration nodes %+v, want the defaults %+v", cfg.Nodes, wantNodes)
	}
	// The default renewal lead is a third of the validity; the file states it.
	wantPlayback := def.Playback
	wantPlayback.AuthorityRenewWithin = Duration(def.Playback.AuthorityValidity.Std() / authorityRenewWithinDivide)
	if cfg.Playback != wantPlayback {
		t.Errorf("image configuration playback %+v, want the defaults %+v", cfg.Playback, wantPlayback)
	}
}
