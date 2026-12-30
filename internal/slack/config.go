package slack

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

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
	// AppTokenSource is a file holding only the app-level token that fox ask
	// receives clicks with. Without it, fox ask is off.
	AppTokenSource string `yaml:"app_token_source"`
	// AnswerFrom lists the users whose clicks fox ask counts, needed when
	// UserID is a channel. For a DM it is UserID itself.
	AnswerFrom []string `yaml:"answer_from"`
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

// userRe matches the ID of a user, not of a channel or DM.
var userRe = regexp.MustCompile(`^[UW][A-Z0-9]{6,}$`)

// Answerers returns the users who may answer fox ask at a destination. In a
// channel anyone can click, so there answer_from must name them.
func (c Config) Answerers(name string, d Destination) ([]string, error) {
	key := "slack.destinations." + name
	isUser := userRe.MatchString(d.UserID)
	if len(d.AnswerFrom) == 0 {
		if !isUser {
			return nil, fmt.Errorf("%s.user_id %q is not a user ID (U... or W...), so fox ask needs %s.answer_from: a list of the users who can answer", key, d.UserID, key)
		}
		return []string{d.UserID}, nil
	}
	for _, id := range d.AnswerFrom {
		if !userRe.MatchString(id) {
			return nil, fmt.Errorf("%s.answer_from %q is not a user ID (U... or W...)", key, id)
		}
		if isUser && id != d.UserID {
			return nil, fmt.Errorf("%s asks %s in a DM, so %s in answer_from could never answer; remove it", key, d.UserID, id)
		}
	}
	return d.AnswerFrom, nil
}

// AppToken reads a destination's app-level token, which fox ask needs.
// Errors never include the token.
func (c Config) AppToken(name string, d Destination) (string, error) {
	key := "slack.destinations." + name
	if d.AppTokenSource == "" {
		return "", fmt.Errorf("%s.app_token_source is not set; it turns on fox ask (see the README)", key)
	}
	token, err := notify.ReadTokenFile(d.AppTokenSource)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(token, "xapp-") {
		return "", fmt.Errorf("%s does not hold an app-level token (xapp-...)", d.AppTokenSource)
	}
	return token, nil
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
