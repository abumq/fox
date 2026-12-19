package slack

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/abumq/fox/internal/notify"
)

// Config is the slack section of the config file.
type Config struct {
	Enabled bool `yaml:"enabled"`
	// Default names the destination used when --dest is not given. With a
	// single destination it can be left out.
	Default      string                 `yaml:"default"`
	Destinations map[string]Destination `yaml:"destinations"`

	// Path is the config file, for error messages. The config package
	// sets it.
	Path string `yaml:"-"`
}

// Destination is one place messages go: a bot, by its token, and the user
// or channel it messages.
type Destination struct {
	UserID string `yaml:"user_id"`
	// TokenSource is a file holding only the bot token, so the config
	// itself never holds a secret. The config package makes it absolute.
	TokenSource string `yaml:"token_source"`
}

// IDRe matches a user (U, W), channel (C, G) or DM (D) ID. Names such as
// #general are refused, so a typo cannot reach a channel of the same name.
var IDRe = regexp.MustCompile(`^[UWCGD][A-Z0-9]{6,}$`)

// DestNames returns the destination names, sorted.
func (c Config) DestNames() []string { return slices.Sorted(maps.Keys(c.Destinations)) }

// Pick returns the named destination, or the default one for "".
func (c Config) Pick(name string) (string, Destination, error) {
	name, d, err := notify.Pick("Slack", "slack", c.Path, c.Default, name, c.Destinations)
	switch {
	case err != nil:
		return "", Destination{}, err
	case d.UserID == "":
		return "", Destination{}, fmt.Errorf("slack.destinations.%s.user_id is not set", name)
	case !IDRe.MatchString(d.UserID):
		return "", Destination{}, fmt.Errorf("slack.destinations.%s.user_id %q is not a Slack user or channel ID, such as U0123456789", name, d.UserID)
	}
	return name, d, nil
}

// Token reads a destination's bot token from its token_source file and
// returns it with that file's path. Errors never include the token.
func (c Config) Token(name string, d Destination) (token, path string, err error) {
	if d.TokenSource == "" {
		return "", "", fmt.Errorf("slack.destinations.%s.token_source is not set", name)
	}
	token, err = notify.ReadTokenFile(d.TokenSource)
	return token, d.TokenSource, err
}

// Notifier returns a client for the named destination, or the default one
// for "". It returns nil, nil when Slack is off, and the reason when it is
// on but cannot be used.
func (c Config) Notifier(dest string) (*Client, error) {
	if !c.Enabled {
		return nil, nil
	}
	name, d, err := c.Pick(dest)
	if err != nil {
		return nil, err
	}
	token, _, err := c.Token(name, d)
	if err != nil {
		return nil, err
	}
	n := New(token, d.UserID)
	n.dest = name
	return n, nil
}
