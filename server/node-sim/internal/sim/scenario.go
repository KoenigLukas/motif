package sim

import (
	"bytes"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// Scenario is a YAML file that creates nodes at start. A3.9 adds faults per
// node here.
//
//	nodes:
//	  - outputs: [{id: analog, name: Analog jack}]
//	    bluetooth: true
//	    nodeApiPort: 18001
//	  - {}            # a node with all defaults
type Scenario struct {
	Nodes []ScenarioNode `yaml:"nodes"`
}

// ScenarioNode is one node of a scenario.
type ScenarioNode struct {
	Outputs            []ScenarioOutput `yaml:"outputs"`
	Bluetooth          bool             `yaml:"bluetooth"`
	NodeAPIPort        int              `yaml:"nodeApiPort"`
	MediaClientVersion string           `yaml:"mediaClientVersion"`
}

// ScenarioOutput is one output of a scenario node.
type ScenarioOutput struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
}

// LoadScenario reads and strictly parses a scenario file.
func LoadScenario(path string) (*Scenario, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the operator names the scenario file on the command line
	if err != nil {
		return nil, err
	}
	return ParseScenario(raw)
}

// ParseScenario parses scenario YAML; unknown members are errors.
func ParseScenario(raw []byte) (*Scenario, error) {
	var s Scenario
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("scenario: %w", err)
	}
	return &s, nil
}

// Apply creates the scenario's nodes.
func (s *Scenario) Apply(m *Manager) error {
	for i, sn := range s.Nodes {
		o := NodeOptions{Bluetooth: sn.Bluetooth, NodeAPIPort: sn.NodeAPIPort, MediaClientVersion: sn.MediaClientVersion}
		for _, out := range sn.Outputs {
			o.Outputs = append(o.Outputs, simclient.Output{ID: out.ID, Name: out.Name})
		}
		if _, err := m.Create(o); err != nil {
			return fmt.Errorf("scenario node %d: %w", i+1, err)
		}
	}
	return nil
}

// Seed applies the scenario at path to m unless m already holds nodes restored
// from its state dir: the scenario seeds an empty state dir only, because the
// restored nodes are the scenario's nodes of an earlier start (FEAT-019). It
// returns the number of restored nodes, 0 when the scenario was applied or
// path is empty.
func Seed(m *Manager, path string) (restored int, err error) {
	if m.HasNodes() {
		return len(m.List()), nil
	}
	if path == "" {
		return 0, nil
	}
	sc, err := LoadScenario(path)
	if err != nil {
		return 0, err
	}
	return 0, sc.Apply(m)
}
