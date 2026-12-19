package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

//go:embed config.example.yaml
var configTemplate []byte

type config struct {
	GitHubRepo string `yaml:"github_repo"` // OWNER/NAME
	// ApprovalCheck names the status check shown in the approval column of
	// prchecks and stackstatus. Empty leaves the column blank.
	ApprovalCheck string      `yaml:"approval_check"`
	Slack         slackConfig `yaml:"slack"`

	path  string
	found bool // false when the file does not exist
}

type slackConfig struct {
	Enabled bool `yaml:"enabled"`
	// Default names the destination used when --dest is not given. With a
	// single destination it can be left out.
	Default      string                      `yaml:"default"`
	Destinations map[string]slackDestination `yaml:"destinations"`
}

// slackDestination is one place messages go: a bot, by its token, and the
// user or channel it messages.
type slackDestination struct {
	UserID string `yaml:"user_id"`
	// TokenSource is a file holding only the bot token, so the config
	// itself never holds a secret.
	TokenSource string `yaml:"token_source"`
}

func (s slackConfig) destNames() []string { return slices.Sorted(maps.Keys(s.Destinations)) }

// destination returns the named destination, or the default one for "".
func (c *config) destination(name string) (string, slackDestination, error) {
	s := c.Slack
	names := s.destNames()
	if len(names) == 0 {
		return "", slackDestination{}, fmt.Errorf("no Slack destinations: add one under slack.destinations in %s", c.path)
	}
	if name == "" {
		name = s.Default
		if name == "" && len(names) == 1 {
			name = names[0]
		}
		if name == "" {
			return "", slackDestination{}, fmt.Errorf("no default Slack destination: set slack.default in %s, or pass --dest (%s)", c.path, strings.Join(names, ", "))
		}
	}
	d, ok := s.Destinations[name]
	switch {
	case !ok:
		return "", slackDestination{}, fmt.Errorf("no Slack destination %q in %s; there is %s", name, c.path, strings.Join(names, ", "))
	case d.UserID == "":
		return "", slackDestination{}, fmt.Errorf("slack.destinations.%s.user_id is not set", name)
	case !slackIDRe.MatchString(d.UserID):
		return "", slackDestination{}, fmt.Errorf("slack.destinations.%s.user_id %q is not a Slack user or channel ID, such as U0123456789", name, d.UserID)
	}
	return name, d, nil
}

// configPath follows the XDG layout that gh and most CLIs use, also on macOS.
func configPath() (string, error) {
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

// loadUserConfig reads the config file at configPath.
func loadUserConfig() (*config, error) {
	path, err := configPath()
	if err != nil {
		return nil, err
	}
	return loadConfig(path)
}

// loadConfig reads the config file. A missing file is an empty config, so
// every feature that needs it stays off.
func loadConfig(path string) (*config, error) {
	cfg := &config{path: path}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	cfg.found = true

	dec := yaml.NewDecoder(f)
	dec.KnownFields(true) // a misspelt key is an error, not silently ignored
	if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// slackToken reads a destination's bot token from its token_source file
// and returns it with that file's path. Errors never include the token.
func (c *config) slackToken(name string, d slackDestination) (token, path string, err error) {
	if d.TokenSource == "" {
		return "", "", fmt.Errorf("slack.destinations.%s.token_source is not set", name)
	}
	path = c.resolvePath(d.TokenSource)
	token, err = readTokenFile(path)
	return token, path, err
}

// newSlackNotifier returns a notifier for the named destination, or the
// default one for "". It returns nil, nil when Slack is off, and the reason
// when it is on but cannot be used.
func (c *config) newSlackNotifier(dest string) (*slackNotifier, error) {
	if !c.Slack.Enabled {
		return nil, nil
	}
	name, d, err := c.destination(dest)
	if err != nil {
		return nil, err
	}
	token, _, err := c.slackToken(name, d)
	if err != nil {
		return nil, err
	}
	n := newSlack(token, d.UserID)
	n.dest = name
	return n, nil
}

// resolvePath expands a leading ~/ and reads a relative path as relative
// to the config file's folder.
func (c *config) resolvePath(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	if !filepath.IsAbs(p) {
		return filepath.Join(filepath.Dir(c.path), p)
	}
	return p
}

// readTokenFile reads a file whose whole content is the token. Like an ssh
// key, the file must be readable only by its owner.
func readTokenFile(path string) (string, error) {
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

// approvalCheck returns the --approval-check flag when it was given, and
// otherwise approval_check from the config.
func approvalCheck(fs *flag.FlagSet, flagValue string, cfg *config) string {
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "approval-check" })
	if given {
		return flagValue
	}
	return cfg.ApprovalCheck
}

// maskToken shows enough of a token to tell which one it is.
func maskToken(t string) string {
	if len(t) <= 12 {
		return strings.Repeat("*", len(t))
	}
	return t[:5] + "…" + t[len(t)-4:]
}
