package slack

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/abumq/fox/internal/cli"
	"github.com/abumq/fox/internal/notify"
)

// MaxText is Slack's limit for the text of one message.
const MaxText = 40_000

// Ping sends a message, for fox ping, to the destination named dest ("" for
// the default one), or to the ID to through its bot. The text is args, or
// stdin.
func Ping(ctx context.Context, cfg Config, dest, to string, args []string) error {
	if to != "" && !IDRe.MatchString(to) {
		return fmt.Errorf("%w: --to %q is not a Slack user or channel ID, such as U0123456789", cli.ErrUsage, to)
	}
	text, err := notify.ReadMessage(args, os.Stdin, MaxText, "Slack")
	if err != nil {
		return err
	}
	n, err := cfg.Notifier(dest)
	if err != nil {
		return err
	}
	if n == nil {
		return fmt.Errorf("slack is off: set slack.enabled: true in %s", cfg.Path)
	}
	if to != "" {
		n.channel = to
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
		users, err := cfg.Answerers(name, d)
		if err != nil {
			return err
		}
		// Asks for an address to connect to, but does not connect.
		if _, err := (&socket{api: New(appToken, ""), checkURL: checkSlackURL}).open(ctx); err != nil {
			return fmt.Errorf("app token from %s: check failed: %w", d.AppTokenSource, err)
		}
		fmt.Printf("  %s: fox ask is on, answered by %s (app token %s from %s)\n", label, strings.Join(users, ", "), notify.MaskToken(appToken), d.AppTokenSource)
	}
	if sendTest {
		if err := n.Send(ctx, "fox test message: Slack destination "+name+" is set up."); err != nil {
			return err
		}
		fmt.Printf("  %s: test message sent to %s\n", label, d.UserID)
	}
	return nil
}
