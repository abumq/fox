package main

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The services are off in these configs, so nothing is ever sent, and the
// "is off" error tells which service was picked.
func TestPingPicksService(t *testing.T) {
	const slackOff, discordOff = "slack is off", "discord is off"
	tests := []struct {
		name, config string
		args         []string
		want         string // in the error
	}{
		{"default slack", "ping:\n  default: slack\n", []string{"hi"}, slackOff},
		{"default discord", "ping:\n  default: discord\n", []string{"hi"}, discordOff},
		{"--slack without a default", "", []string{"--slack", "hi"}, slackOff},
		{"--discord without a default", "", []string{"--discord", "hi"}, discordOff},
		{"--slack over the default", "ping:\n  default: discord\n", []string{"--slack", "hi"}, slackOff},
		{"--discord over the default", "ping:\n  default: slack\n", []string{"--discord", "hi"}, discordOff},
		{"no default", "", []string{"hi"}, "no default service"},
		{"no default, one service on", "slack:\n  enabled: true\n", []string{"hi"}, "no default service"},
		{"unknown default", "ping:\n  default: telegram\n", []string{"hi"}, `"telegram"`},
		{"both flags", "", []string{"--slack", "--discord", "hi"}, "not both"},
		{"Slack flag on Discord", "", []string{"--discord", "--to", "U0123456789", "hi"}, "--to is for Slack"},
		{"Discord flag on Slack", "", []string{"--slack", "--to-user", "123456789012345678", "hi"}, "are for Discord"},
		{"bad Discord ID", "", []string{"--discord", "--to-channel", "#general", "hi"}, "not a Discord ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(tt.config), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FOX_CONFIG", path)
			err := runPing(context.Background(), flag.NewFlagSet("ping", flag.ContinueOnError), tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}
