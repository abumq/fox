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
	// sub makes this a group of commands, such as fox github prchecks, in
	// place of run.
	sub []command
}

var commands = []command{
	{name: "github", summary: "Work with GitHub pull requests: prchecks, stackstatus", sub: []command{
		{"prchecks", "Watch the CI checks of PRs until they all pass", "[flags] <pr|url>...",
			func(ctx context.Context, fs *flag.FlagSet, args []string) error {
				return github.RunPRChecks(ctx, fs, args, loadGitHub)
			}, nil},
		{"stackstatus", "Show review/merge/approval state of the PRs whose title has a key", "[flags] <ticket-key>",
			func(ctx context.Context, fs *flag.FlagSet, args []string) error {
				return github.RunStackStatus(ctx, fs, args, loadGitHub)
			}, nil},
	}},
	{"slack", "Send a Slack message with the bot token from the config file", "[--dest NAME] [--to ID] <message...> | ... < file",
		func(ctx context.Context, fs *flag.FlagSet, args []string) error {
			return slack.Run(ctx, fs, args, loadSlack)
		}, nil},
	{"ask", "Ask yourself a question in Slack and print the button you click", "[--multi] [--timeout 5m] [--dest NAME] --choice TEXT [--choice TEXT]... <question> | ... < file",
		func(ctx context.Context, fs *flag.FlagSet, args []string) error {
			return slack.RunAsk(ctx, fs, args, loadSlack)
		}, nil},
	{"discord", "Send a Discord message with the bot token from the config file", "[--dest NAME] [--to-user ID | --to-channel ID] <message...> | ... < file",
		func(ctx context.Context, fs *flag.FlagSet, args []string) error {
			return discord.Run(ctx, fs, args, func() (discord.Config, error) {
				f, err := config.LoadUser()
				if err != nil {
					return discord.Config{}, err
				}
				return f.Discord, nil
			})
		}, nil},
	{"version", "Print the version of fox", "", runVersion, nil},
	{"config", "Create or check the config file (repository, Slack, Discord)", "init|path|check [--dest NAME] [--send-test]", runConfig, nil},
}

// loadGitHub reads the config file for the GitHub commands.
func loadGitHub() (*github.Env, error) {
	f, err := config.LoadUser()
	if err != nil {
		return nil, err
	}
	return &github.Env{Config: f.GitHub(), Notifiers: f.Notifiers}, nil
}

// loadSlack reads the slack section of the config file.
func loadSlack() (slack.Config, error) {
	f, err := config.LoadUser()
	if err != nil {
		return slack.Config{}, err
	}
	return f.Slack, nil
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
	c, ok := find(commands, args[0])
	if !ok {
		fmt.Fprintf(os.Stderr, "fox: unknown command %q%s\n\n", args[0], movedTo(args[0]))
		printHelp(os.Stderr)
		return 2
	}
	if c.sub == nil {
		return runCommand(ctx, c.name, c, args[1:])
	}

	// A group: fox github <command>.
	if len(args) < 2 || slices.Contains([]string{"-h", "--help", "help"}, args[1]) {
		printGroupHelp(os.Stdout, c)
		return 0
	}
	sc, ok := find(c.sub, args[1])
	if !ok {
		fmt.Fprintf(os.Stderr, "fox %s: unknown command %q\n\n", c.name, args[1])
		printGroupHelp(os.Stderr, c)
		return 2
	}
	return runCommand(ctx, c.name+" "+sc.name, sc, args[2:])
}

func find(cmds []command, name string) (command, bool) {
	i := slices.IndexFunc(cmds, func(c command) bool { return c.name == name })
	if i < 0 {
		return command{}, false
	}
	return cmds[i], true
}

// movedTo points a command that moved into a group, such as prchecks, at
// its new name.
func movedTo(name string) string {
	for _, g := range commands {
		if _, ok := find(g.sub, name); ok {
			return fmt.Sprintf("; it is now fox %s %s", g.name, name)
		}
	}
	return ""
}

// runCommand runs c, which path names on the command line ("slack",
// "github prchecks"), and returns the exit code.
func runCommand(ctx context.Context, path string, c command, args []string) int {
	fs := flag.NewFlagSet(path, flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "%s\n\nUsage: fox %s %s\n\nFlags:\n", c.summary, path, c.usage)
		fs.PrintDefaults()
	}

	err := c.run(ctx, fs, args)
	if ee, ok := errors.AsType[cli.ExitError](err); ok {
		fmt.Fprintf(os.Stderr, "fox %s: %s\n", path, ee.Msg)
		return ee.Code
	}
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, context.Canceled):
		return 130
	case errors.Is(err, cli.ErrUsage):
		if err != cli.ErrUsage {
			fmt.Fprintf(os.Stderr, "fox %s: %v\n", path, err)
		}
		fmt.Fprintf(os.Stderr, "Usage: fox %s %s\n", path, c.usage)
		return 2
	default:
		fmt.Fprintf(os.Stderr, "fox %s: %v\n", path, err)
		return 1
	}
}

func printHelp(w io.Writer) {
	v, _ := buildVersion()
	fmt.Fprintf(w, "fox %s: a small command-line toolbox for everyday tasks.\n\nUsage: fox <command> [flags] [args]\n\nCommands:\n", v)
	for _, c := range commands {
		fmt.Fprintf(w, "  %-14s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w, "\nRun 'fox <command> -h' for a command's flags, or 'fox github' for its commands.")
}

func printGroupHelp(w io.Writer, g command) {
	fmt.Fprintf(w, "%s\n\nUsage: fox %s <command> [flags] [args]\n\nCommands:\n", g.summary, g.name)
	for _, c := range g.sub {
		fmt.Fprintf(w, "  %-14s %s\n", c.name, c.summary)
	}
	fmt.Fprintf(w, "\nRun 'fox %s <command> -h' for a command's flags.\n", g.name)
}
