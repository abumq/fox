package github

import (
	"bytes"
	"strings"
	"testing"
)

func TestDisplayWidth(t *testing.T) {
	tests := map[string]int{
		"":           0,
		"abc":        3,
		iconPassed:   2,
		iconChecking: 2,
		iconError:    2,
		"a—b":        3, // em dash is narrow
	}
	for s, want := range tests {
		if got := displayWidth(s); got != want {
			t.Errorf("displayWidth(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestWriteMarkdownTableAligns(t *testing.T) {
	var buf bytes.Buffer
	writeMarkdownTable(&buf, [][]string{
		{"PR", "status", "n"},
		{"https://x/1", iconPassed, "12"},
		{"https://x/22", iconFailing, ""},
	})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want 4:\n%s", len(lines), buf.String())
	}
	for _, l := range lines {
		if displayWidth(l) != displayWidth(lines[0]) {
			t.Errorf("line not aligned with header:\n%s", buf.String())
			break
		}
	}
	if want := "| ------------ | ------ | --- |"; lines[1] != want {
		t.Errorf("separator = %q, want %q", lines[1], want)
	}
}
