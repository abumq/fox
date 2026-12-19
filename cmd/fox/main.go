// Command fox is a small command-line toolbox for everyday tasks, such as
// keeping an eye on pull requests or sending a quick message.
//
// Each service keeps its commands in its own package under internal/; this
// package only lists them and wires in the config file.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/abumq/fox/internal/cli"
	"github.com/abumq/fox/internal/config"
	"github.com/abumq/fox/internal/discord"
	"github.com/abumq/fox/internal/github"
	"github.com/abumq/fox/internal/slack"
)

type command struct {
	name, summary, usage string
	// run defines its flags on fs, parses args and does the work.
	run func(ctx context.Context, fs *flag.FlagSet, args []string) error
}

var commands = []command{
	{"prchecks", "Watch the CI checks of PRs until they all pass", "[flags] <pr|url>...",
		func(ctx context.Context, fs *flag.FlagSet, args []string) error {
			return github.RunPRChecks(ctx, fs, args, loadGitHub)
		}},
	{"stackstatus", "Show review/merge/approval state of the PRs whose title has a key", "[flags] <ticket-key>",
		func(ctx context.Context, fs *flag.FlagSet, args []string) error {
			return github.RunStackStatus(ctx, fs, args, loadGitHub)
		}},
	{"slack", "Send a Slack message with the bot token from the config file", "[--dest NAME] [--to ID] <message...> | ... < file",
		func(ctx context.Context, fs *flag.FlagSet, args []string) error {
			return slack.Run(ctx, fs, args, func() (slack.Config, error) {
				f, err := config.LoadUser()
				if err != nil {
					return slack.Config{}, err
				}
				return f.Slack, nil
			})
		}},
	{"discord", "Send a Discord message with the bot token from the config file", "[--dest NAME] [--to-user ID | --to-channel ID] <message...> | ... < file",
		func(ctx context.Context, fs *flag.FlagSet, args []string) error {
			return discord.Run(ctx, fs, args, func() (discord.Config, error) {
				f, err := config.LoadUser()
				if err != nil {
					return discord.Config{}, err
				}
				return f.Discord, nil
			})
		}},
	{"version", "Print the version of fox", "", runVersion},
	{"config", "Create or check the config file (repository, Slack, Discord)", "init|path|check [--dest NAME] [--send-test]", runConfig},
}

// loadGitHub reads the config file for the GitHub commands.
func loadGitHub() (*github.Env, error) {
	f, err := config.LoadUser()
	if err != nil {
		return nil, err
	}
	return &github.Env{Config: f.GitHub(), Notifiers: f.Notifiers}, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string) int {
	if len(args) == 0 || slices.Contains([]string{"-h", "--help", "help"}, args[0]) {
		printHelp(os.Stdout)
		return 0
	}
	if slices.Contains([]string{"-v", "--version"}, args[0]) {
		fmt.Println(versionLine())
		return 0
	}
	i := slices.IndexFunc(commands, func(c command) bool { return c.name == args[0] })
	if i < 0 {
		fmt.Fprintf(os.Stderr, "fox: unknown command %q\n\n", args[0])
		printHelp(os.Stderr)
		return 2
	}
	c := commands[i]

	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "%s\n\nUsage: fox %s %s\n\nFlags:\n", c.summary, c.name, c.usage)
		fs.PrintDefaults()
	}

	err := c.run(ctx, fs, args[1:])
	if ee, ok := errors.AsType[cli.ExitError](err); ok {
		fmt.Fprintf(os.Stderr, "fox %s: %s\n", c.name, ee.Msg)
		return ee.Code
	}
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, context.Canceled):
		return 130
	case errors.Is(err, cli.ErrUsage):
		if err != cli.ErrUsage {
			fmt.Fprintf(os.Stderr, "fox %s: %v\n", c.name, err)
		}
		fmt.Fprintf(os.Stderr, "Usage: fox %s %s\n", c.name, c.usage)
		return 2
	default:
		fmt.Fprintf(os.Stderr, "fox %s: %v\n", c.name, err)
		return 1
	}
}

func printHelp(w io.Writer) {
	v, _ := buildVersion()
	fmt.Fprintf(w, "fox %s: a small command-line toolbox for everyday tasks.\n\nUsage: fox <command> [flags] [args]\n\nCommands:\n", v)
	for _, c := range commands {
		fmt.Fprintf(w, "  %-14s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w, "\nRun 'fox <command> -h' for a command's flags.")
}
