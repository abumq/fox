package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func writeConfig(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil { // WriteFile's mode is masked by umask
		t.Fatal(err)
	}
	return path
}

func TestTemplateIsValidAndOff(t *testing.T) {
	var cfg config
	dec := yaml.NewDecoder(bytes.NewReader(configTemplate))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		t.Fatalf("template does not parse: %v", err)
	}
	if cfg.Slack.Enabled {
		t.Error("the template must ship with Slack disabled")
	}
	if len(cfg.Slack.Destinations) == 0 {
		t.Fatal("the template should show a destination")
	}
	for name := range cfg.Slack.Destinations {
		if _, d, err := cfg.destination(name); err != nil || d.TokenSource == "" {
			t.Errorf("template destination %s: %+v, %v", name, d, err)
		}
	}
	if _, _, err := cfg.destination(""); err != nil {
		t.Errorf("template default: %v", err)
	}
	if _, err := resolveRepo("", &cfg); err != nil {
		t.Errorf("template github_repo: %v", err)
	}
	if cfg.Discord.Enabled {
		t.Error("the template must ship with Discord disabled")
	}
	if len(cfg.Discord.Destinations) == 0 {
		t.Fatal("the template should show a Discord destination")
	}
	for name := range cfg.Discord.Destinations {
		if _, d, err := cfg.discordDestination(name); err != nil || d.TokenSource == "" {
			t.Errorf("template Discord destination %s: %+v, %v", name, d, err)
		}
	}
	if _, _, err := cfg.discordDestination(""); err != nil {
		t.Errorf("template Discord default: %v", err)
	}
}

func TestResolveRepo(t *testing.T) {
	cfg := &config{GitHubRepo: "cfg/repo", path: "/x/config.yaml"}
	tests := []struct {
		name, flag, env string
		cfg             *config
		want, wantErrIn string
	}{
		{name: "config", cfg: cfg, want: "cfg/repo"},
		{name: "env beats config", env: "env/repo", cfg: cfg, want: "env/repo"},
		{name: "flag beats env", flag: "flag/repo", env: "env/repo", cfg: cfg, want: "flag/repo"},
		{name: "none set", cfg: &config{path: "/x/config.yaml"}, wantErrIn: "set github_repo in /x/config.yaml"},
		{name: "URL is refused", cfg: &config{GitHubRepo: "https://github.com/a/b"}, wantErrIn: "not OWNER/NAME"},
		{name: "no slash", flag: "hello-world", cfg: cfg, wantErrIn: "not OWNER/NAME"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FOX_REPO", tt.env)
			got, err := resolveRepo(tt.flag, tt.cfg)
			if tt.wantErrIn != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrIn) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErrIn)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestMissingConfigSendsNothing(t *testing.T) {
	cfg, err := loadConfig(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	n, err := cfg.newSlackNotifier("")
	if n != nil || err != nil {
		t.Errorf("got %v, %v; want nil, nil", n, err)
	}
}

func TestDisabledConfigSendsNothing(t *testing.T) {
	path := writeConfig(t, "slack:\n  enabled: false\n  destinations:\n    d:\n      user_id: U0123456789\n      token_source: token\n", 0o644)
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := cfg.newSlackNotifier("d"); n != nil || err != nil {
		t.Errorf("got %v, %v; want nil, nil", n, err)
	}
}

func TestEmptyConfigFile(t *testing.T) {
	cfg, err := loadConfig(writeConfig(t, "", 0o600))
	if err != nil || !cfg.found || cfg.Slack.Enabled {
		t.Errorf("got %+v, %v; want a found, disabled config", cfg, err)
	}
}

func TestUnknownKeyIsAnError(t *testing.T) {
	_, err := loadConfig(writeConfig(t, "slack:\n  enabeld: true\n", 0o600))
	if err == nil || !strings.Contains(err.Error(), "enabeld") {
		t.Errorf("err = %v, want it to name the misspelt key", err)
	}
}

func TestSlackToken(t *testing.T) {
	tests := []struct {
		name      string
		yaml      string
		tokenFile string      // content of a token file next to the config, if set
		tokenMode os.FileMode // its mode
		want      string
		wantErrIn string
	}{
		{name: "source file", yaml: "token_source: token", tokenFile: "xoxb-from-file\n", tokenMode: 0o600, want: "xoxb-from-file"},
		{name: "source file readable by others", yaml: "token_source: token", tokenFile: "xoxb-from-file", tokenMode: 0o644, wantErrIn: "chmod 600"},
		{name: "source file missing", yaml: "token_source: nope", wantErrIn: "no such file"},
		{name: "source file empty", yaml: "token_source: token", tokenFile: "\n", tokenMode: 0o600, wantErrIn: "is empty"},
		{name: "source file is KEY=value", yaml: "token_source: token", tokenFile: "export SLACK_BOT_TOKEN=xoxb-from-file\n", tokenMode: 0o600, wantErrIn: "only the token"},
		{name: "no source", yaml: "", wantErrIn: "slack.destinations.d.token_source is not set"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && tt.tokenMode&0o077 != 0 {
				t.Skip("Windows has no Unix file modes")
			}
			path := writeConfig(t, "slack:\n  enabled: true\n  destinations:\n    d:\n      user_id: U0123456789\n      "+tt.yaml+"\n", 0o644)
			if tt.tokenFile != "" {
				tokenPath := filepath.Join(filepath.Dir(path), "token")
				if err := os.WriteFile(tokenPath, []byte(tt.tokenFile), tt.tokenMode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(tokenPath, tt.tokenMode); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := loadConfig(path)
			if err != nil {
				t.Fatal(err)
			}
			_, d, err := cfg.destination("d")
			if err != nil {
				t.Fatal(err)
			}
			got, _, err := cfg.slackToken("d", d)
			if tt.wantErrIn != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrIn) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErrIn)
				}
				if strings.Contains(err.Error(), "xoxb-") {
					t.Errorf("error leaks the token: %v", err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestResolvePath(t *testing.T) {
	home, _ := os.UserHomeDir()
	cfg := &config{path: "/etc/fox/config.yaml"}
	tests := map[string]string{
		"~/x/token":  filepath.Join(home, "x/token"),
		"/abs/token": "/abs/token",
		"token":      "/etc/fox/token",
		"sub/token":  "/etc/fox/sub/token",
	}
	for in, want := range tests {
		if got := cfg.resolvePath(in); got != want {
			t.Errorf("resolvePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDestination(t *testing.T) {
	two := map[string]slackDestination{
		"work":     {UserID: "U0000000001", TokenSource: "a"},
		"personal": {UserID: "U0000000002", TokenSource: "b"},
	}
	tests := []struct {
		name      string
		slack     slackConfig
		dest      string
		want      string
		wantErrIn string
	}{
		{name: "default", slack: slackConfig{Default: "work", Destinations: two}, want: "work"},
		{name: "--dest beats default", slack: slackConfig{Default: "work", Destinations: two}, dest: "personal", want: "personal"},
		{name: "only one needs no default", slack: slackConfig{Destinations: map[string]slackDestination{"solo": two["work"]}}, want: "solo"},
		{name: "two need a default", slack: slackConfig{Destinations: two}, wantErrIn: "no default Slack destination"},
		{name: "two, --dest given", slack: slackConfig{Destinations: two}, dest: "work", want: "work"},
		{name: "unknown --dest", slack: slackConfig{Default: "work", Destinations: two}, dest: "home", wantErrIn: "there is personal, work"},
		{name: "unknown default", slack: slackConfig{Default: "home", Destinations: two}, wantErrIn: `no Slack destination "home"`},
		{name: "none", slack: slackConfig{Default: "work"}, wantErrIn: "no Slack destinations"},
		{name: "user_id missing", slack: slackConfig{Destinations: map[string]slackDestination{"d": {TokenSource: "a"}}}, wantErrIn: "slack.destinations.d.user_id is not set"},
		{name: "user_id not an ID", slack: slackConfig{Destinations: map[string]slackDestination{"d": {UserID: "#general"}}}, wantErrIn: "not a Slack user or channel ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config{Slack: tt.slack}
			got, _, err := cfg.destination(tt.dest)
			if tt.wantErrIn != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrIn) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErrIn)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestNewSlackNotifierUsesDestination(t *testing.T) {
	path := writeConfig(t, "slack:\n  enabled: true\n  default: work\n  destinations:\n"+
		"    work:\n      user_id: U0000000001\n      token_source: work-token\n"+
		"    personal:\n      user_id: U0000000002\n      token_source: personal-token\n", 0o644)
	for name, token := range map[string]string{"work-token": "xoxb-work", "personal-token": "xoxb-personal"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), name), []byte(token), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	for dest, want := range map[string][3]string{
		"":         {"work", "U0000000001", "xoxb-work"},
		"personal": {"personal", "U0000000002", "xoxb-personal"},
	} {
		n, err := cfg.newSlackNotifier(dest)
		if err != nil {
			t.Fatalf("dest %q: %v", dest, err)
		}
		if got := [3]string{n.dest, n.channel, n.token}; got != want {
			t.Errorf("dest %q: got %v, want %v", dest, got, want)
		}
	}
}

func TestMaskToken(t *testing.T) {
	if got := maskToken("xoxb-1234567890-abcd"); got != "xoxb-…abcd" {
		t.Errorf("got %q", got)
	}
	if got := maskToken("short"); got != "*****" {
		t.Errorf("got %q", got)
	}
}

func TestRemovedTokenKeysAreErrors(t *testing.T) {
	// user_id and token_source moved under slack.destinations.<name>.
	for _, key := range []string{"bot_token", "bot_token_env", "bot_token_source", "slack_token_source", "user_id", "token_source"} {
		if _, err := loadConfig(writeConfig(t, "slack:\n  "+key+": x\n", 0o600)); err == nil {
			t.Errorf("%s: want an unknown-key error", key)
		}
	}
}

func TestApprovalCheck(t *testing.T) {
	cfg := &config{ApprovalCheck: "from-config"}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"config when flag not given", nil, "from-config"},
		{"flag wins", []string{"--approval-check", "from-flag"}, "from-flag"},
		{"empty flag blanks the column", []string{"--approval-check="}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := flag.NewFlagSet("t", flag.ContinueOnError)
			v := fs.String("approval-check", "", "")
			if err := fs.Parse(tc.args); err != nil {
				t.Fatal(err)
			}
			if got := approvalCheck(fs, *v, cfg); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
