package slack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSlackIDRe(t *testing.T) {
	for id, want := range map[string]bool{
		"U0123456789": true, "C01ABCDEF": true, "D024BE91L": true, "W012A3CDE": true,
		"#general": false, "general": false, "u0123456789": false, "U12": false, "": false,
	} {
		if got := IDRe.MatchString(id); got != want {
			t.Errorf("%q: got %v, want %v", id, got, want)
		}
	}
}

func TestPick(t *testing.T) {
	two := map[string]Destination{
		"work":     {UserID: "U0000000001", TokenSource: "a"},
		"personal": {UserID: "U0000000002", TokenSource: "b"},
	}
	tests := []struct {
		name      string
		cfg       Config
		dest      string
		want      string
		wantErrIn string
	}{
		{name: "default", cfg: Config{Default: "work", Destinations: two}, want: "work"},
		{name: "--dest beats default", cfg: Config{Default: "work", Destinations: two}, dest: "personal", want: "personal"},
		{name: "only one needs no default", cfg: Config{Destinations: map[string]Destination{"solo": two["work"]}}, want: "solo"},
		{name: "two need a default", cfg: Config{Destinations: two}, wantErrIn: "no default Slack destination"},
		{name: "two, --dest given", cfg: Config{Destinations: two}, dest: "work", want: "work"},
		{name: "unknown --dest", cfg: Config{Default: "work", Destinations: two}, dest: "home", wantErrIn: "there is personal, work"},
		{name: "unknown default", cfg: Config{Default: "home", Destinations: two}, wantErrIn: `no Slack destination "home"`},
		{name: "none", cfg: Config{Default: "work"}, wantErrIn: "no Slack destinations"},
		{name: "user_id missing", cfg: Config{Destinations: map[string]Destination{"d": {TokenSource: "a"}}}, wantErrIn: "slack.destinations.d.user_id is not set"},
		{name: "user_id not an ID", cfg: Config{Destinations: map[string]Destination{"d": {UserID: "#general"}}}, wantErrIn: "not a Slack user or channel ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := tt.cfg.Pick(tt.dest)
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

func TestNotifierUsesDestination(t *testing.T) {
	dir := t.TempDir()
	for name, token := range map[string]string{"work-token": "xoxb-work", "personal-token": "xoxb-personal"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(token), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := Config{Enabled: true, Default: "work", Destinations: map[string]Destination{
		"work":     {UserID: "U0000000001", TokenSource: filepath.Join(dir, "work-token")},
		"personal": {UserID: "U0000000002", TokenSource: filepath.Join(dir, "personal-token")},
	}}
	for dest, want := range map[string][3]string{
		"":         {"work", "U0000000001", "xoxb-work"},
		"personal": {"personal", "U0000000002", "xoxb-personal"},
	} {
		n, err := cfg.Notifier(dest)
		if err != nil {
			t.Fatalf("dest %q: %v", dest, err)
		}
		if got := [3]string{n.dest, n.channel, n.token}; got != want {
			t.Errorf("dest %q: got %v, want %v", dest, got, want)
		}
	}
}

func TestDisabledSendsNothing(t *testing.T) {
	cfg := Config{Destinations: map[string]Destination{"d": {UserID: "U0123456789", TokenSource: "/nope"}}}
	if n, err := cfg.Notifier("d"); n != nil || err != nil {
		t.Errorf("got %v, %v; want nil, nil", n, err)
	}
}
