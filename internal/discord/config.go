package discord

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/abumq/fox/internal/notify"
)

// Config is the discord section of the config file.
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

// Destination is one place Discord messages go: a bot, by its token, and
// either a user it DMs or a channel it posts in.
type Destination struct {
	UserID    string `yaml:"user_id"`
	ChannelID string `yaml:"channel_id"`
	// TokenSource is a file holding only the bot token. The config package
	// makes it absolute.
	TokenSource string `yaml:"token_source"`
}

// IDRe matches a Discord ID (a snowflake): digits only, so a name such as
// #general cannot be mistaken for one.
var IDRe = regexp.MustCompile(`^[0-9]{15,21}$`)

// DestNames returns the destination names, sorted.
func (c Config) DestNames() []string { return slices.Sorted(maps.Keys(c.Destinations)) }

// Pick returns the named destination, or the default one for "".
func (c Config) Pick(name string) (string, Destination, error) {
	name, d, err := notify.Pick("Discord", "discord", c.Path, c.Default, name, c.Destinations)
	if err != nil {
		return "", Destination{}, err
	}
	key := "discord.destinations." + name
	switch {
	case d.UserID == "" && d.ChannelID == "":
		return "", Destination{}, fmt.Errorf("%s needs user_id (a DM) or channel_id", key)
	case d.UserID != "" && d.ChannelID != "":
		return "", Destination{}, fmt.Errorf("%s has both user_id and channel_id; keep one", key)
	case d.UserID != "" && !IDRe.MatchString(d.UserID):
		return "", Destination{}, fmt.Errorf("%s.user_id %q is not a Discord ID, such as 123456789012345678", key, d.UserID)
	case d.ChannelID != "" && !IDRe.MatchString(d.ChannelID):
		return "", Destination{}, fmt.Errorf("%s.channel_id %q is not a Discord ID, such as 123456789012345678", key, d.ChannelID)
	}
	return name, d, nil
}

// Token reads a destination's bot token from its token_source file and
// returns it with that file's path. Errors never include the token.
func (c Config) Token(name string, d Destination) (token, path string, err error) {
	if d.TokenSource == "" {
		return "", "", fmt.Errorf("discord.destinations.%s.token_source is not set", name)
	}
	token, err = notify.ReadTokenFile(d.TokenSource)
	return token, d.TokenSource, err
}

// Notifier returns a client for the named destination, or the default one
// for "". It returns nil, nil when Discord is off.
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
	n := New(token, d)
	n.dest = name
	return n, nil
}
