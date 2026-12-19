package main

import (
	"strings"
	"testing"
)

func TestVersionOverride(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "v9.8.7"
	if v, _ := buildVersion(); v != "v9.8.7" {
		t.Errorf("version = %q", v)
	}
	if got := versionLine(); !strings.HasPrefix(got, "fox v9.8.7 (") {
		t.Errorf("versionLine = %q", got)
	}
}

func TestVersionWithoutOverride(t *testing.T) {
	// Test binaries carry no module version, so this is "dev".
	if v, _ := buildVersion(); v == "" || v == "(devel)" {
		t.Errorf("version = %q, want a version or dev", v)
	}
}
