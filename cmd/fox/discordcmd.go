package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"regexp"
)

// maxDiscordText is Discord's limit for the content of one message.
const maxDiscordText = 2_000

// discordIDRe matches a Discord ID (a snowflake): digits only, so a name
// such as #general cannot be mistaken for one.
var discordIDRe = regexp.MustCompile(`^[0-9]{15,21}$`)

// runDiscord sends a message with the bot token from the config file, so
// the caller (a person, a script or Claude) never needs the token.
func runDiscord(ctx context.Context, fs *flag.FlagSet, args []string) error {
	dest := fs.String("dest", "", "Discord destination from the config file (default discord.default)")
	toUser := fs.String("to-user", "", "user ID to DM instead, through the destination's bot")
	toChannel := fs.String("to-channel", "", "channel ID to post in instead, through the destination's bot")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *toUser != "" && *toChannel != "" {
		return fmt.Errorf("%w: give --to-user or --to-channel, not both", errUsage)
	}
	for _, id := range []string{*toUser, *toChannel} {
		if id != "" && !discordIDRe.MatchString(id) {
			return fmt.Errorf("%w: %q is not a Discord ID, such as 123456789012345678", errUsage, id)
		}
	}
	text, err := readMessage(fs.Args(), os.Stdin, maxDiscordText, "Discord")
	if err != nil {
		return err
	}

	cfg, err := loadUserConfig()
	if err != nil {
		return err
	}
	n, err := cfg.newDiscordNotifier(*dest)
	if err != nil {
		return err
	}
	if n == nil {
		return fmt.Errorf("discord is off: set discord.enabled: true in %s", cfg.path)
	}
	switch {
	case *toUser != "":
		n.userID, n.channelID = *toUser, ""
	case *toChannel != "":
		n.userID, n.channelID = "", *toChannel
	}

	if err := n.send(ctx, text); err != nil {
		return err
	}
	fmt.Printf("Sent to %s.\n", n.where())
	return nil
}
