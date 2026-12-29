// Package notify holds what the messaging services (Slack, Discord) share:
// the Notifier interface, picking a destination by name, reading token
// files and reading a message from the command line.
package notify

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/abumq/fox/internal/cli"
)

// Notifier sends messages to one configured destination.
type Notifier interface {
	Send(ctx context.Context, text string) error
	// Where names the destination and who gets the messages, for status lines.
	Where() string
	// Link formats a link in the service's markup.
	Link(url, text string) string
}

// Target is one messaging service a command may notify: a Notifier, or the
// reason the service is on but cannot be used.
type Target struct {
	Service  string // "Slack" or "Discord"
	Notifier Notifier
	Err      error
}

// Pick returns the named destination, or for "" the default one, or the
// only one when there is no default. service names it in errors ("Slack"),
// key is its section in the config file ("slack") and path is the file.
func Pick[D any](service, key, path, def, name string, dests map[string]D) (string, D, error) {
	var zero D
	names := slices.Sorted(maps.Keys(dests))
	if len(names) == 0 {
		return "", zero, fmt.Errorf("no %s destinations: add one under %s.destinations in %s", service, key, path)
	}
	if name == "" {
		name = def
		if name == "" && len(names) == 1 {
			name = names[0]
		}
		if name == "" {
			return "", zero, fmt.Errorf("no default %s destination: set %s.default in %s, or pass --dest (%s)", service, key, path, strings.Join(names, ", "))
		}
	}
	d, ok := dests[name]
	if !ok {
		return "", zero, fmt.Errorf("no %s destination %q in %s; there is %s", service, name, path, strings.Join(names, ", "))
	}
	return name, d, nil
}

// ReadTokenFile reads a file whose whole content is the token. Like an ssh
// key, the file must be readable only by its owner. Errors never include
// the token.
func ReadTokenFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	// Windows reports every file as 0666 and protects it with ACLs instead,
	// so the mode says nothing there.
	if mode := info.Mode().Perm(); runtime.GOOS != "windows" && mode&0o077 != 0 {
		return "", fmt.Errorf("%s is readable by others (mode %o); run: chmod 600 %s", path, mode, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	switch {
	case token == "":
		return "", fmt.Errorf("%s is empty", path)
	case strings.ContainsAny(token, " \t\r\n="):
		return "", fmt.Errorf("%s must contain only the token, not KEY=value lines", path)
	}
	return token, nil
}

// MaskToken shows enough of a token to tell which one it is.
func MaskToken(t string) string {
	if len(t) <= 12 {
		return strings.Repeat("*", len(t))
	}
	return t[:5] + "…" + t[len(t)-4:]
}

var errNoMessage = fmt.Errorf("%w: no message: pass it as arguments or on stdin", cli.ErrUsage)

// isTerminal reports whether r is a terminal. Other character devices, such
// as /dev/null, count too: none of them holds a message.
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// ReadMessage joins the arguments into the message text. With no
// arguments, or the single argument "-", it reads the text from stdin, which
// suits multi-line messages. No arguments and a terminal as stdin is a usage
// error, so a command run by mistake does not wait for typing; "-" does wait.
// The text may be at most max bytes; service names the limit in the error.
func ReadMessage(args []string, stdin io.Reader, max int, service string) (string, error) {
	if len(args) == 0 && isTerminal(stdin) {
		return "", errNoMessage
	}
	text := strings.Join(args, " ")
	if len(args) == 0 || text == "-" {
		data, err := io.ReadAll(io.LimitReader(stdin, int64(max)+1))
		if err != nil {
			return "", err
		}
		text = string(data)
	}
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return "", errNoMessage
	case len(text) > max:
		return "", fmt.Errorf("message is longer than %s's limit of %d characters", service, max)
	}
	return text, nil
}
