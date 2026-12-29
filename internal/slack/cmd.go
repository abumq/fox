package slack

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/abumq/fox/internal/cli"
	"github.com/abumq/fox/internal/notify"
)

// MaxText is Slack's limit for the text of one message.
const MaxText = 40_000

// Run is fox slack: it sends a message with the bot token from the config
// file, so the caller (a person, a script or Claude) never needs the token.
// load reads the slack section of the config file.
func Run(ctx context.Context, fs *flag.FlagSet, args []string, load func() (Config, error)) error {
	dest := fs.String("dest", "", "Slack destination from the config file (default slack.default)")
	to := fs.String("to", "", "user or channel ID to send to, through the destination's bot (default its user_id)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	text, err := notify.ReadMessage(fs.Args(), os.Stdin, MaxText, "Slack")
	if err != nil {
		return err
	}

	cfg, err := load()
	if err != nil {
		return err
	}
	n, err := cfg.Notifier(*dest)
	if err != nil {
		return err
	}
	if n == nil {
		return fmt.Errorf("slack is off: set slack.enabled: true in %s", cfg.Path)
	}
	if *to != "" {
		if !IDRe.MatchString(*to) {
			return fmt.Errorf("%w: --to %q is not a Slack user or channel ID, such as U0123456789", cli.ErrUsage, *to)
		}
		n.channel = *to
	}

	if err := n.Send(ctx, text); err != nil {
		return err
	}
	fmt.Printf("Sent to %s.\n", n.Where())
	return nil
}

// Check checks one destination's token with Slack, and with sendTest also
// sends it a test message. It prints what it found under label.
func Check(ctx context.Context, cfg Config, name, label string, sendTest bool) error {
	_, d, err := cfg.Pick(name)
	if err != nil {
		return err
	}
	token, source, err := cfg.Token(name, d)
	if err != nil {
		return err
	}
	n := New(token, d.UserID)
	team, bot, err := n.WhoAmI(ctx)
	if err != nil {
		return fmt.Errorf("token %s from %s: check failed: %w", notify.MaskToken(token), source, err)
	}
	fmt.Printf("  %s: messages %s as bot %q in workspace %q (token %s from %s)\n", label, d.UserID, bot, team, notify.MaskToken(token), source)
	if d.AppTokenSource != "" {
		appToken, err := cfg.AppToken(name, d)
		if err != nil {
			return err
		}
		// Asks for an address to connect to, but does not connect.
		if _, err := (&socket{api: New(appToken, ""), checkURL: checkSlackURL}).open(ctx); err != nil {
			return fmt.Errorf("app token from %s: check failed: %w", d.AppTokenSource, err)
		}
		fmt.Printf("  %s: fox ask is on (app token %s from %s)\n", label, notify.MaskToken(appToken), d.AppTokenSource)
	}
	if sendTest {
		if err := n.Send(ctx, "fox test message: Slack destination "+name+" is set up."); err != nil {
			return err
		}
		fmt.Printf("  %s: test message sent to %s\n", label, d.UserID)
	}
	return nil
}
