package main

import (
	"bytes"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/abumq/fox/internal/config"
	"github.com/abumq/fox/internal/github"
)

func TestTemplateIsValidAndOff(t *testing.T) {
	var f config.File
	dec := yaml.NewDecoder(bytes.NewReader(configTemplate))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		t.Fatalf("template does not parse: %v", err)
	}
	if f.Slack.Enabled || f.Discord.Enabled {
		t.Error("the template must ship with Slack and Discord disabled")
	}
	if len(f.Slack.Destinations) == 0 || len(f.Discord.Destinations) == 0 {
		t.Fatal("the template should show Slack and Discord destinations")
	}
	for name := range f.Slack.Destinations {
		if _, d, err := f.Slack.Pick(name); err != nil || d.TokenSource == "" {
			t.Errorf("template Slack destination %s: %+v, %v", name, d, err)
		}
	}
	if _, _, err := f.Slack.Pick(""); err != nil {
		t.Errorf("template Slack default: %v", err)
	}
	for name := range f.Discord.Destinations {
		if _, d, err := f.Discord.Pick(name); err != nil || d.TokenSource == "" {
			t.Errorf("template Discord destination %s: %+v, %v", name, d, err)
		}
	}
	if _, _, err := f.Discord.Pick(""); err != nil {
		t.Errorf("template Discord default: %v", err)
	}
	if _, err := github.ResolveRepo("", f.GitHub()); err != nil {
		t.Errorf("template github_repo: %v", err)
	}
}
