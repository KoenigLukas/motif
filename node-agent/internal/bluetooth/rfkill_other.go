//go:build !unix

package bluetooth

import (
	"errors"
	"os"
)

// The node is Linux; elsewhere the package builds but switches no radio.
func drainEvents(*os.File) error { return errors.New("needs a Unix system") }
