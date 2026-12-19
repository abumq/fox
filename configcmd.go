package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// runConfig manages the config file: `config init|path|check [flags]`.
func runConfig(ctx context.Context, flags *flag.FlagSet, args []string) error {
	sendTest := flags.Bool("send-test", false, "with check: also send a test Slack message to each destination checked")
	dest := flags.String("dest", "", "with check: check only this Slack destination (default all)")
	action := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return errUsage
	}
	path, err := configPath()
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
		return fmt.Errorf("%w: want init, path or check", errUsage)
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
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	if !cfg.found {
		fmt.Printf("Config: %s does not exist, so no repository is set and Slack is off.\nCreate it with: fox config init\n", path)
		return nil
	}
	fmt.Printf("Config: %s\n", path)
	repo, err := resolveRepo("", cfg)
	if err != nil {
		return err
	}
	fmt.Printf("Repo:   %s\n", repo)
	fmt.Printf("Approval check: %s\n", cmp.Or(cfg.ApprovalCheck, "none (approval_check is not set)"))

	s := cfg.Slack
	if !s.Enabled {
		fmt.Println("Slack:  off (slack.enabled is false)")
		return nil
	}
	names := s.destNames()
	if dest != "" {
		names = []string{dest}
	}
	if len(names) == 0 {
		_, _, err := cfg.destination("")
		return err
	}
	def, _, defErr := cfg.destination("")
	if defErr != nil {
		fmt.Printf("Slack:  on, no usable default: %v\n", defErr)
	} else {
		fmt.Printf("Slack:  on, default destination %s\n", def)
	}

	failed := 0
	for _, name := range names {
		label := name
		if name == def {
			label += " (default)"
		}
		if err := checkDestination(ctx, cfg, name, label, sendTest); err != nil {
			fmt.Printf("  %s: %v\n", label, err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d Slack destinations failed the check", failed, len(names))
	}
	return defErr
}

// checkDestination checks one destination's token with Slack, and with
// sendTest also sends it a test message.
func checkDestination(ctx context.Context, cfg *config, name, label string, sendTest bool) error {
	_, d, err := cfg.destination(name)
	if err != nil {
		return err
	}
	token, source, err := cfg.slackToken(name, d)
	if err != nil {
		return err
	}
	n := newSlack(token, d.UserID)
	team, bot, err := n.whoami(ctx)
	if err != nil {
		return fmt.Errorf("token %s from %s: check failed: %w", maskToken(token), source, err)
	}
	fmt.Printf("  %s: messages %s as bot %q in workspace %q (token %s from %s)\n", label, d.UserID, bot, team, maskToken(token), source)
	if sendTest {
		if err := n.send(ctx, "fox test message: Slack destination "+name+" is set up."); err != nil {
			return err
		}
		fmt.Printf("  %s: test message sent to %s\n", label, d.UserID)
	}
	return nil
}
