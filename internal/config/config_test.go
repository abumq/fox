package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeToken(t *testing.T, configPath, name, token string) {
	t.Helper()
	p := filepath.Join(filepath.Dir(configPath), name)
	if err := os.WriteFile(p, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o600); err != nil { // WriteFile's mode is masked by umask
		t.Fatal(err)
	}
}

func TestMissingConfigSendsNothing(t *testing.T) {
	f, err := Load(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Found {
		t.Error("Found = true for a missing file")
	}
	if got := f.Notifiers("", ""); len(got) != 0 {
		t.Errorf("Notifiers = %+v, want none", got)
	}
}

func TestDisabledConfigSendsNothing(t *testing.T) {
	f, err := Load(writeConfig(t, "slack:\n  enabled: false\n  destinations:\n    d:\n      user_id: U0123456789\n      token_source: token\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Notifiers("d", ""); len(got) != 0 {
		t.Errorf("Notifiers = %+v, want none", got)
	}
}

func TestEmptyConfigFile(t *testing.T) {
	f, err := Load(writeConfig(t, ""))
	if err != nil || !f.Found || f.Slack.Enabled {
		t.Errorf("got %+v, %v; want a found, disabled config", f, err)
	}
}

func TestUnknownKeyIsAnError(t *testing.T) {
	_, err := Load(writeConfig(t, "slack:\n  enabeld: true\n"))
	if err == nil || !strings.Contains(err.Error(), "enabeld") {
		t.Errorf("err = %v, want it to name the misspelt key", err)
	}
}

func TestRemovedTokenKeysAreErrors(t *testing.T) {
	// user_id and token_source moved under slack.destinations.<name>.
	for _, key := range []string{"bot_token", "bot_token_env", "bot_token_source", "slack_token_source", "user_id", "token_source"} {
		if _, err := Load(writeConfig(t, "slack:\n  "+key+": x\n")); err == nil {
			t.Errorf("%s: want an unknown-key error", key)
		}
	}
}

func TestResolvePath(t *testing.T) {
	home, _ := os.UserHomeDir()
	f := &File{Path: "/etc/fox/config.yaml"}
	tests := map[string]string{
		"~/x/token":  filepath.Join(home, "x/token"),
		"/abs/token": "/abs/token",
		"token":      "/etc/fox/token",
		"sub/token":  "/etc/fox/sub/token",
		"":           "",
	}
	for in, want := range tests {
		if got := f.resolvePath(in); got != want {
			t.Errorf("resolvePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoadResolvesTokenPathsAndSetsPath(t *testing.T) {
	path := writeConfig(t, "github_repo: a/b\napproval_check: review\n"+
		"slack:\n  enabled: true\n  destinations:\n    s:\n      user_id: U0123456789\n      token_source: slack-token\n      app_token_source: app-token\n"+
		"discord:\n  enabled: true\n  destinations:\n    d:\n      channel_id: \"444444444444444444\"\n      token_source: discord-token\n")
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	if got := f.Slack.Destinations["s"].TokenSource; got != filepath.Join(dir, "slack-token") {
		t.Errorf("slack token_source = %q", got)
	}
	if got := f.Slack.Destinations["s"].AppTokenSource; got != filepath.Join(dir, "app-token") {
		t.Errorf("slack app_token_source = %q", got)
	}
	if got := f.Discord.Destinations["d"].TokenSource; got != filepath.Join(dir, "discord-token") {
		t.Errorf("discord token_source = %q", got)
	}
	if f.Slack.Path != path || f.Discord.Path != path {
		t.Errorf("section paths = %q, %q; want %q", f.Slack.Path, f.Discord.Path, path)
	}
	if g := f.GitHub(); g.Repo != "a/b" || g.ApprovalCheck != "review" || g.Path != path {
		t.Errorf("GitHub() = %+v", g)
	}
}

func TestNotifiers(t *testing.T) {
	path := writeConfig(t, "slack:\n  enabled: true\n  destinations:\n    s:\n      user_id: U0123456789\n      token_source: slack-token\n"+
		"discord:\n  enabled: true\n  destinations:\n    d:\n      channel_id: \"444444444444444444\"\n      token_source: missing-token\n")
	writeToken(t, path, "slack-token", "xoxb-test-token")
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := f.Notifiers("", "")
	if len(got) != 2 {
		t.Fatalf("Notifiers = %+v, want Slack and Discord", got)
	}
	if got[0].Service != "Slack" || got[0].Err != nil || got[0].Notifier == nil || got[0].Notifier.Where() != "s (U0123456789)" {
		t.Errorf("Slack = %+v", got[0])
	}
	if got[1].Service != "Discord" || got[1].Notifier != nil || got[1].Err == nil || !strings.Contains(got[1].Err.Error(), "missing-token") {
		t.Errorf("Discord = %+v, want an error naming the missing token file", got[1])
	}
}
