// Package envvar reads the environment settings of the stack tools (loadrun
// and stackcontrol).
package envvar

import "os"

// Or returns the environment variable name, or def when it is unset or empty.
func Or(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
