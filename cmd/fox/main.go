// Command fox watches your pull requests and messages you when they're
// ready. It runs on top of the gh CLI and sends Slack and Discord messages.
//
// To add a command, write a run function in its own file and add it to
// commands below.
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
)

type command struct {
	name, summary, usage string
	// run defines its flags on fs, parses args and does the work.
	run func(ctx context.Context, fs *flag.FlagSet, args []string) error
}

var commands = []command{
	{"prchecks", "Watch the CI checks of PRs until they all pass", "[flags] <pr|url>...", runPRChecks},
	{"stackstatus", "Show review/merge/approval state of the PRs whose title has a key", "[flags] <ticket-key>", runStackStatus},
	{"slack", "Send a Slack message with the bot token from the config file", "[--dest NAME] [--to ID] <message...> | ... < file", runSlack},
	{"discord", "Send a Discord message with the bot token from the config file", "[--dest NAME] [--to-user ID | --to-channel ID] <message...> | ... < file", runDiscord},
	{"version", "Print the version of fox", "", runVersion},
	{"config", "Create or check the config file (repository, Slack, Discord)", "init|path|check [--dest NAME] [--send-test]", runConfig},
}

// errUsage makes main print the command's usage and exit 2. Wrap it to add
// a message: fmt.Errorf("%w: ...", errUsage).
var errUsage = errors.New("usage error")

// exitError ends the program with a specific exit code.
type exitError struct {
	code int
	msg  string
}

func (e exitError) Error() string { return e.msg }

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
	if ee, ok := errors.AsType[exitError](err); ok {
		fmt.Fprintf(os.Stderr, "fox %s: %s\n", c.name, ee.msg)
		return ee.code
	}
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, context.Canceled):
		return 130
	case errors.Is(err, errUsage):
		if err != errUsage {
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
	fmt.Fprintf(w, "fox %s: watches your pull requests and messages you when they're ready.\n\nUsage: fox <command> [flags] [args]\n\nCommands:\n", v)
	for _, c := range commands {
		fmt.Fprintf(w, "  %-14s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w, "\nRun 'fox <command> -h' for a command's flags.")
}
