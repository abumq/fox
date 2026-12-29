package main

import (
	"context"
	"flag"
	"fmt"

	"github.com/abumq/fox/internal/cli"
	"github.com/abumq/fox/internal/config"
	"github.com/abumq/fox/internal/discord"
	"github.com/abumq/fox/internal/slack"
)

// runPing is fox ping: it sends a message through Slack or Discord, with the
// bot token from the config file, so the caller (a person, a script or
// Claude) never needs the token. --slack or --discord picks the service, and
// without either it is ping.default from the config file.
func runPing(ctx context.Context, fs *flag.FlagSet, args []string) error {
	useSlack := fs.Bool("slack", false, "send through Slack (default ping.default)")
	useDiscord := fs.Bool("discord", false, "send through Discord (default ping.default)")
	dest := fs.String("dest", "", "the service's destination from the config file (default slack.default or discord.default)")
	to := fs.String("to", "", "Slack: user or channel ID to send to, through the destination's bot (default its user_id)")
	toUser := fs.String("to-user", "", "Discord: user ID to DM instead, through the destination's bot")
	toChannel := fs.String("to-channel", "", "Discord: channel ID to post in instead, through the destination's bot")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *useSlack && *useDiscord {
		return fmt.Errorf("%w: give --slack or --discord, not both", cli.ErrUsage)
	}

	cfg, err := config.LoadUser()
	if err != nil {
		return err
	}
	var service string
	switch {
	case *useSlack:
		service = config.PingSlack
	case *useDiscord:
		service = config.PingDiscord
	default:
		if service, err = cfg.PingService(); err != nil {
			return err
		}
	}

	if service == config.PingDiscord {
		if *to != "" {
			return fmt.Errorf("%w: --to is for Slack; for Discord give --to-user or --to-channel", cli.ErrUsage)
		}
		return discord.Ping(ctx, cfg.Discord, *dest, *toUser, *toChannel, fs.Args())
	}
	if *toUser != "" || *toChannel != "" {
		return fmt.Errorf("%w: --to-user and --to-channel are for Discord; for Slack give --to", cli.ErrUsage)
	}
	return slack.Ping(ctx, cfg.Slack, *dest, *to, fs.Args())
}
