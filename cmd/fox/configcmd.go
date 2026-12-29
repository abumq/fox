package main

import (
	"cmp"
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/abumq/fox/internal/cli"
	"github.com/abumq/fox/internal/config"
	"github.com/abumq/fox/internal/discord"
	"github.com/abumq/fox/internal/github"
	"github.com/abumq/fox/internal/slack"
)

//go:embed config.example.yaml
var configTemplate []byte

// runConfig manages the config file: `config init|path|check [flags]`.
func runConfig(ctx context.Context, flags *flag.FlagSet, args []string) error {
	sendTest := flags.Bool("send-test", false, "with check: also send a test message to each destination checked")
	dest := flags.String("dest", "", "with check: check only the Slack or Discord destinations with this name (default all)")
	action := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return cli.ErrUsage
	}
	path, err := config.Path()
	if err != nil {
		return err
	}

	switch action {
	case "path":
		fmt.Println(path)
		return nil
	case "init":
		return configInit(path)
	case "check":
		return configCheck(ctx, path, *dest, *sendTest)
	default:
		return fmt.Errorf("%w: want init, path or check", cli.ErrUsage)
	}
}

// configInit writes the template, readable only by the user. It never
// overwrites an existing file.
func configInit(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s already exists; edit it, or remove it first", path)
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(configTemplate); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Printf("Wrote %s (mode 600).\nEdit it, then run: fox config check\n", path)
	return nil
}

func configCheck(ctx context.Context, path, dest string, sendTest bool) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if !cfg.Found {
		fmt.Printf("Config: %s does not exist, so no repository is set and Slack and Discord are off.\nCreate it with: fox config init\n", path)
		return nil
	}
	fmt.Printf("Config: %s\n", path)
	repo, err := github.ResolveRepo("", cfg.GitHub())
	if err != nil {
		return err
	}
	fmt.Printf("Repo:   %s\n", repo)
	fmt.Printf("Approval check: %s\n", cmp.Or(cfg.ApprovalCheck, "none (approval_check is not set)"))
	if cfg.Ping.Default == "" {
		fmt.Println("Ping:   no default service (ping.default is not set), so fox ping needs --slack or --discord")
	} else {
		service, err := cfg.PingService()
		if err != nil {
			return err
		}
		fmt.Printf("Ping:   %s\n", service)
	}

	services := []serviceCheck{
		{
			service: "Slack", key: "slack", enabled: cfg.Slack.Enabled, names: cfg.Slack.DestNames(),
			def:   func() (string, error) { name, _, err := cfg.Slack.Pick(""); return name, err },
			check: func(name, label string) error { return slack.Check(ctx, cfg.Slack, name, label, sendTest) },
		},
		{
			service: "Discord", key: "discord", enabled: cfg.Discord.Enabled, names: cfg.Discord.DestNames(),
			def:   func() (string, error) { name, _, err := cfg.Discord.Pick(""); return name, err },
			check: func(name, label string) error { return discord.Check(ctx, cfg.Discord, name, label, sendTest) },
		},
	}
	var errs []error
	found := false
	for _, sc := range services {
		if dest != "" && !slices.Contains(sc.names, dest) {
			continue
		}
		found = true
		errs = append(errs, sc.run(dest))
	}
	if dest != "" && !found {
		return fmt.Errorf("no Slack or Discord destination %q in %s", dest, path)
	}
	return errors.Join(errs...)
}

// serviceCheck checks the destinations of one messaging service.
type serviceCheck struct {
	service, key string // "Slack", "slack"
	enabled      bool
	names        []string                       // its destinations
	def          func() (string, error)         // its default destination
	check        func(name, label string) error // checks one destination
}

// run checks every destination, or only dest when it is given.
func (sc serviceCheck) run(dest string) error {
	head := fmt.Sprintf("%-8s", sc.service+":")
	if !sc.enabled {
		fmt.Printf("%s off (%s.enabled is false)\n", head, sc.key)
		return nil
	}
	names := sc.names
	if dest != "" {
		names = []string{dest}
	}
	def, defErr := sc.def()
	if len(names) == 0 {
		return defErr
	}
	if defErr != nil {
		fmt.Printf("%s on, no usable default: %v\n", head, defErr)
	} else {
		fmt.Printf("%s on, default destination %s\n", head, def)
	}

	failed := 0
	for _, name := range names {
		label := name
		if name == def {
			label += " (default)"
		}
		if err := sc.check(name, label); err != nil {
			fmt.Printf("  %s: %v\n", label, err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d %s destinations failed the check", failed, len(names), sc.service)
	}
	return defErr
}
