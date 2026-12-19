// Package cli holds what every fox command shares with main: the usage
// error and exit codes.
package cli

import "errors"

// ErrUsage makes main print the command's usage and exit 2. Wrap it to add
// a message: fmt.Errorf("%w: ...", cli.ErrUsage).
var ErrUsage = errors.New("usage error")

// ExitError ends the program with a specific exit code.
type ExitError struct {
	Code int
	Msg  string
}

func (e ExitError) Error() string { return e.Msg }
