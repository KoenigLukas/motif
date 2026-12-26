// Package catalogue reads the ErrorCode list of contracts/openapi/common.yaml
// (IR-SEC-002, IR-SEC-003). The code generator tools/errcodegen and the check
// tools/errcatalog share it, so both agree on code names and statuses.
package catalogue

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Entry is one error code of the catalogue.
type Entry struct {
	Code        string // wire value, for example "invalid_request"
	Status      int    // the one HTTP status of the code (x-motif-status)
	Description string
}

// GoName returns the exported Go identifier of the code: "invalid_request"
// becomes "InvalidRequest".
func (e Entry) GoName() string { return GoName(e.Code) }

// GoName turns a snake_case code into an exported CamelCase Go identifier.
func GoName(code string) string {
	var b strings.Builder
	for _, part := range strings.Split(code, "_") {
		if part == "" {
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]))
		b.WriteString(part[1:])
	}
	return b.String()
}

type document struct {
	Components struct {
		Schemas struct {
			ErrorCode struct {
				OneOf []struct {
					Const       string `yaml:"const"`
					Status      int    `yaml:"x-motif-status"`
					Description string `yaml:"description"`
				} `yaml:"oneOf"`
			} `yaml:"ErrorCode"`
		} `yaml:"schemas"`
	} `yaml:"components"`
}

// Load reads the ErrorCode list from the OpenAPI document at path, in
// document order.
func Load(path string) ([]Entry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read catalogue: %w", err)
	}
	return Parse(data)
}

// Parse reads the ErrorCode list from the bytes of an OpenAPI document.
func Parse(data []byte) ([]Entry, error) {
	var doc document
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse catalogue: %w", err)
	}
	list := doc.Components.Schemas.ErrorCode.OneOf
	if len(list) == 0 {
		return nil, errors.New("no components.schemas.ErrorCode.oneOf list found")
	}
	seenCode := map[string]bool{}
	seenName := map[string]string{}
	out := make([]Entry, 0, len(list))
	for _, item := range list {
		if item.Const == "" {
			return nil, errors.New("ErrorCode entry without const")
		}
		if item.Status < 400 || item.Status > 599 {
			return nil, fmt.Errorf("ErrorCode %s: x-motif-status %d is not an HTTP error status", item.Const, item.Status)
		}
		if seenCode[item.Const] {
			return nil, fmt.Errorf("ErrorCode %s: duplicate", item.Const)
		}
		seenCode[item.Const] = true
		e := Entry{Code: item.Const, Status: item.Status, Description: strings.TrimSpace(item.Description)}
		if other, dup := seenName[e.GoName()]; dup {
			return nil, fmt.Errorf("ErrorCode %s and %s give the same Go name %s", other, e.Code, e.GoName())
		}
		seenName[e.GoName()] = e.Code
		out = append(out, e)
	}
	return out, nil
}
