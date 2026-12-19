package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// maxSlackText is Slack's limit for the text of one message.
const maxSlackText = 40_000

// slackIDRe matches a user (U, W), channel (C, G) or DM (D) ID. Names such
// as #general are refused, so a typo cannot reach a channel of the same name.
var slackIDRe = regexp.MustCompile(`^[UWCGD][A-Z0-9]{6,}$`)

// runSlack sends a message with the bot token from the config file, so the
// caller (a person, a script or Claude) never needs the token.
func runSlack(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dest := fs.String("dest", "", "Slack destination from the config file (default slack.default)")
	to := fs.String("to", "", "user or channel ID to send to, through the destination's bot (default its user_id)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	text, err := slackMessage(fs.Args(), os.Stdin)
	if err != nil {
		return err
	}

	cfg, err := loadUserConfig()
	if err != nil {
		return err
	}
	n, err := cfg.newSlackNotifier(*dest)
	if err != nil {
		return err
	}
	if n == nil {
		return fmt.Errorf("slack is off: set slack.enabled: true in %s", cfg.path)
	}
	if *to != "" {
		if !slackIDRe.MatchString(*to) {
			return fmt.Errorf("%w: --to %q is not a Slack user or channel ID, such as U0123456789", errUsage, *to)
		}
		n.channel = *to
	}

	if err := n.send(ctx, text); err != nil {
		return err
	}
	fmt.Printf("Sent to %s.\n", n.where())
	return nil
}

// slackMessage joins the arguments into the message text. With no
// arguments, or the single argument "-", it reads the text from stdin, which
// suits multi-line messages.
func slackMessage(args []string, stdin io.Reader) (string, error) {
	text := strings.Join(args, " ")
	if len(args) == 0 || text == "-" {
		data, err := io.ReadAll(io.LimitReader(stdin, maxSlackText+1))
		if err != nil {
			return "", err
		}
		text = string(data)
	}
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return "", fmt.Errorf("%w: no message: pass it as arguments or on stdin", errUsage)
	case len(text) > maxSlackText:
		return "", errors.New("message is longer than Slack's 40,000 characters")
	}
	return text, nil
}
