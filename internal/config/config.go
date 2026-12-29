// Package config finds and reads the fox config file and hands each
// service its section.
package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/abumq/fox/internal/discord"
	"github.com/abumq/fox/internal/github"
	"github.com/abumq/fox/internal/notify"
	"github.com/abumq/fox/internal/slack"
)

// File is the config file. Its YAML shape is the one config.example.yaml
// shows.
type File struct {
	GitHubRepo string `yaml:"github_repo"` // OWNER/NAME
	// ApprovalCheck names the status check shown in the approval column of
	// prchecks and stackstatus. Empty leaves the column blank.
	ApprovalCheck string         `yaml:"approval_check"`
	Ping          Ping           `yaml:"ping"`
	Slack         slack.Config   `yaml:"slack"`
	Discord       discord.Config `yaml:"discord"`

	Path  string `yaml:"-"`
	Found bool   `yaml:"-"` // false when the file does not exist
}

// Ping is the ping section of the config file.
type Ping struct {
	// Default is the service fox ping uses without --slack or --discord:
	// PingSlack or PingDiscord.
	Default string `yaml:"default"`
}

// The services fox ping can send through.
const (
	PingSlack   = "slack"
	PingDiscord = "discord"
)

// PingService returns the service in ping.default. Not setting it is an
// error, even when only one service is on.
func (f *File) PingService() (string, error) {
	switch s := f.Ping.Default; s {
	case PingSlack, PingDiscord:
		return s, nil
	case "":
		return "", fmt.Errorf("no default service: set ping.default to slack or discord in %s, or pass --slack or --discord", f.Path)
	default:
		return "", fmt.Errorf("ping.default %q in %s is not slack or discord", s, f.Path)
	}
}

// Path is where the config file lives. It follows the XDG layout that gh
// and most CLIs use, also on macOS.
func Path() (string, error) {
	if p := os.Getenv("FOX_CONFIG"); p != "" {
		return p, nil
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "fox", "config.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "fox", "config.yaml"), nil
}

// LoadUser reads the config file at Path.
func LoadUser() (*File, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	return Load(path)
}

// Load reads the config file. A missing file is an empty config, so every
// feature that needs it stays off. Token paths come back absolute.
func Load(path string) (*File, error) {
	f := &File{Path: path}
	defer f.finish()
	r, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	defer r.Close()

	f.Found = true

	dec := yaml.NewDecoder(r)
	dec.KnownFields(true) // a misspelt key is an error, not silently ignored
	if err := dec.Decode(f); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// finish tells each section where the file is, for error messages, and
// resolves token paths.
func (f *File) finish() {
	f.Slack.Path, f.Discord.Path = f.Path, f.Path
	for name, d := range f.Slack.Destinations {
		d.TokenSource = f.resolvePath(d.TokenSource)
		d.AppTokenSource = f.resolvePath(d.AppTokenSource)
		f.Slack.Destinations[name] = d
	}
	for name, d := range f.Discord.Destinations {
		d.TokenSource = f.resolvePath(d.TokenSource)
		f.Discord.Destinations[name] = d
	}
}

// resolvePath expands a leading ~/ and reads a relative path as relative
// to the config file's folder. "" stays "".
func (f *File) resolvePath(p string) string {
	if p == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	if !filepath.IsAbs(p) {
		return filepath.Join(filepath.Dir(f.Path), p)
	}
	return p
}

// GitHub returns the settings the GitHub commands read.
func (f *File) GitHub() github.Config {
	return github.Config{Repo: f.GitHubRepo, ApprovalCheck: f.ApprovalCheck, Path: f.Path}
}

// Notifiers returns every messaging service that is on, with the named
// destinations ("" for each one's default): a notifier, or why it cannot
// be used.
func (f *File) Notifiers(slackDest, discordDest string) []notify.Target {
	var targets []notify.Target
	// Each is added only when it is non-nil: a nil *Client in an interface
	// is not a nil Notifier.
	if n, err := f.Slack.Notifier(slackDest); err != nil {
		targets = append(targets, notify.Target{Service: "Slack", Err: err})
	} else if n != nil {
		targets = append(targets, notify.Target{Service: "Slack", Notifier: n})
	}
	if n, err := f.Discord.Notifier(discordDest); err != nil {
		targets = append(targets, notify.Target{Service: "Discord", Err: err})
	} else if n != nil {
		targets = append(targets, notify.Target{Service: "Discord", Notifier: n})
	}
	return targets
}
