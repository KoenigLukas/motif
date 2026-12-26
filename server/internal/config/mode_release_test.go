//go:build !dev

package config

import (
	"strings"
	"testing"
)

// A release build refuses development mode (ADR 0021, ADR 0028).
func TestReleaseBuildRefusesDevelopmentMode(t *testing.T) {
	for _, environ := range [][]string{nil, {"MOTIF_MODE=development"}} {
		content := validYAML
		if environ == nil {
			content += "mode: development\n"
		}
		_, err := Load(writeConfig(t, content), environ)
		if err == nil || !strings.Contains(err.Error(), "key mode") || !strings.Contains(err.Error(), "dev tag") {
			t.Errorf("Load(mode development, env %v) error = %v, want refusal naming key mode", environ, err)
		}
	}
}
