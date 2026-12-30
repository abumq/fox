package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunDispatch(t *testing.T) {
	t.Setenv("FOX_CONFIG", filepath.Join(t.TempDir(), "none.yaml")) // not the real config
	tests := []struct {
		args []string
		want int
	}{
		{[]string{"github"}, 0},                              // group help
		{[]string{"github", "-h"}, 0},                        // group help
		{[]string{"github", "prchecks", "-h"}, 0},            // command help
		{[]string{"github", "nope"}, 2},                      // unknown command in the group
		{[]string{"github", "stackstatus"}, 2},               // usage error, before any gh call
		{[]string{"prchecks", "1"}, 2},                       // moved into github
		{[]string{"nope"}, 2},                                // unknown command
		{[]string{"ping", "--slack", "--to", "#general"}, 2}, // usage error from a top-level command
		{[]string{"slack", "hi"}, 2},                         // removed: now fox ping --slack
		{[]string{"discord", "hi"}, 2},                       // removed: now fox ping --discord
		{[]string{"ask", "-h"}, 0},                           // command help
		{[]string{"ask", "Where?"}, 2},                       // no choices
		{[]string{"version", "extra"}, 2},                    // usage error
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			if got := run(context.Background(), tt.args); got != tt.want {
				t.Errorf("exit = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestMovedTo(t *testing.T) {
	for name, want := range map[string]string{
		"prchecks":    "; it is now fox github prchecks",
		"stackstatus": "; it is now fox github stackstatus",
		"nope":        "",
		"ping":        "",
	} {
		if got := movedTo(name); got != want {
			t.Errorf("movedTo(%q) = %q, want %q", name, got, want)
		}
	}
}
