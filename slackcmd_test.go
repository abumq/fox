package main

import (
	"errors"
	"strings"
	"testing"
)

func TestSlackMessage(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		stdin     string
		want      string
		wantUsage bool
		wantErr   bool
	}{
		{name: "args joined", args: []string{"build", "is", "green"}, want: "build is green"},
		{name: "stdin when no args", stdin: "line 1\nline 2\n", want: "line 1\nline 2"},
		{name: "stdin with dash", args: []string{"-"}, stdin: "from stdin", want: "from stdin"},
		{name: "args ignore stdin", args: []string{"hi"}, stdin: "ignored", want: "hi"},
		{name: "empty", stdin: "  \n", wantUsage: true},
		{name: "too long", stdin: strings.Repeat("x", maxSlackText+1), wantErr: true},
		{name: "at the limit", stdin: strings.Repeat("x", maxSlackText), want: strings.Repeat("x", maxSlackText)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := slackMessage(tt.args, strings.NewReader(tt.stdin))
			switch {
			case tt.wantUsage:
				if !errors.Is(err, errUsage) {
					t.Errorf("err = %v, want a usage error", err)
				}
			case tt.wantErr:
				if err == nil {
					t.Error("want an error")
				}
			case err != nil || got != tt.want:
				t.Errorf("got %.40q, %v; want %.40q", got, err, tt.want)
			}
		})
	}
}

func TestSlackIDRe(t *testing.T) {
	for id, want := range map[string]bool{
		"U0123456789": true, "C01ABCDEF": true, "D024BE91L": true, "W012A3CDE": true,
		"#general": false, "general": false, "u0123456789": false, "U12": false, "": false,
	} {
		if got := slackIDRe.MatchString(id); got != want {
			t.Errorf("%q: got %v, want %v", id, got, want)
		}
	}
}

func TestReadMessageDiscordLimit(t *testing.T) {
	_, err := readMessage(nil, strings.NewReader(strings.Repeat("x", maxDiscordText+1)), maxDiscordText, "Discord")
	if err == nil || !strings.Contains(err.Error(), "Discord's limit of 2000") {
		t.Errorf("err = %v", err)
	}
}
