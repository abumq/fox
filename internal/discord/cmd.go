package discord

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/abumq/fox/internal/cli"
	"github.com/abumq/fox/internal/notify"
)

// MaxText is Discord's limit for the content of one message.
const MaxText = 2_000

// Run is fox discord: it sends a message with the bot token from the config
// file, so the caller (a person, a script or Claude) never needs the token.
// load reads the discord section of the config file.
func Run(ctx context.Context, fs *flag.FlagSet, args []string, load func() (Config, error)) error {
	dest := fs.String("dest", "", "Discord destination from the config file (default discord.default)")
	toUser := fs.String("to-user", "", "user ID to DM instead, through the destination's bot")
	toChannel := fs.String("to-channel", "", "channel ID to post in instead, through the destination's bot")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *toUser != "" && *toChannel != "" {
		return fmt.Errorf("%w: give --to-user or --to-channel, not both", cli.ErrUsage)
	}
	for _, id := range []string{*toUser, *toChannel} {
		if id != "" && !IDRe.MatchString(id) {
			return fmt.Errorf("%w: %q is not a Discord ID, such as 123456789012345678", cli.ErrUsage, id)
		}
	}
	text, err := notify.ReadMessage(fs.Args(), os.Stdin, MaxText, "Discord")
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
		return fmt.Errorf("discord is off: set discord.enabled: true in %s", cfg.Path)
	}
	switch {
	case *toUser != "":
		n.userID, n.channelID = *toUser, ""
	case *toChannel != "":
		n.userID, n.channelID = "", *toChannel
	}

	if err := n.Send(ctx, text); err != nil {
		return err
	}
	fmt.Printf("Sent to %s.\n", n.Where())
	return nil
}

// Check checks one destination's token with Discord, and with sendTest also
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
	n := New(token, d)
	bot, err := n.WhoAmI(ctx)
	if err != nil {
		return fmt.Errorf("token %s from %s: check failed: %w", notify.MaskToken(token), source, err)
	}
	fmt.Printf("  %s: messages %s as bot %q (token %s from %s)\n", label, n.Recipient(), bot, notify.MaskToken(token), source)
	if sendTest {
		if err := n.Send(ctx, "fox test message: Discord destination "+name+" is set up."); err != nil {
			return err
		}
		fmt.Printf("  %s: test message sent to %s\n", label, n.Recipient())
	}
	return nil
}
