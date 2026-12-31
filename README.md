<p align="center">
  <img src="assets/fox-logo-sm.png" alt="Fox Logo" width="200">
</p>

<h1 align="center">Fox</h1>

<p align="center">
A small command-line toolbox I use personally for everyday tasks, such as keeping an eye on pull requests, sending a quick message or asking myself a question in Slack. I've made it open source in the hope that someone else finds it useful.
</p>

[![Release](https://img.shields.io/github/v/release/abumq/fox?sort=semver)](https://github.com/abumq/fox/releases/latest)
[![Release build](https://github.com/abumq/fox/actions/workflows/release.yml/badge.svg)](https://github.com/abumq/fox/actions/workflows/release.yml)
[![Go version](https://img.shields.io/github/go-mod/go-version/abumq/fox)](go.mod)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue)](LICENSE)

```bash
go install github.com/abumq/fox/cmd/fox@latest   # or, in a checkout: make install
fox           # list commands
fox <cmd> -h  # flags for one command
fox config init  # write a config to fill in
```

Or download a binary for macOS, Linux or Windows from the [releases page](https://github.com/abumq/fox/releases). The binaries are not signed, so on macOS clear the download block with `xattr -d com.apple.quarantine fox`.

## Details

fox runs on top of the `gh` CLI and reuses its login (`gh auth login`). It works with any GitHub repository, Slack workspace and Discord server: everything specific to one lives in the config file. Building it needs Go 1.27+.

The repository comes from `github_repo` in the config file, as `owner/name` (for example `octocat/hello-world`). `$FOX_REPO` overrides it, and `-R owner/name` overrides both for one command. A PR given as a URL always uses the repository in its URL. With none of these set, a command that needs a repository stops and says how to set one.

### Other machines

`make cross` builds all of these into `bin/`, or build one target at a time:

| target | for | binary |
| --- | --- | --- |
| `make pi` | Raspberry Pi on 64-bit Ubuntu | `fox-linux-arm64` |
| `make pi32` | Raspberry Pi on 32-bit Ubuntu (armhf) | `fox-linux-armv7` |
| `make chromebook` | Chromebook, in its Linux development environment | `fox-linux-amd64` (Intel/AMD) and `fox-linux-arm64` (ARM) |
| `make windows` | Windows 10/11 | `fox-windows-amd64.exe` and `fox-windows-arm64.exe` |

On Linux, `uname -m` says which you need: `x86_64` is amd64, `aarch64` is arm64 and `armv7l` is armv7. Copy the binary into a folder on `PATH` as `fox` (`fox.exe` on Windows). Each machine needs only `gh`, logged in with `gh auth login`, and its own config:

- **Linux, Raspberry Pi, Chromebook:** the config is `~/.config/fox/config.yaml` and the cache is `~/.cache/fox`.
- **Windows:** the config is `%USERPROFILE%\.config\fox\config.yaml` and the cache is `%LOCALAPPDATA%\fox`. Windows has no `chmod 600`, so fox skips the token file's mode check there. Your user folder is already private to you. Use Windows Terminal, which understands the screen clearing in `fox github prchecks`.

The token-file command in the config template uses macOS's `pbpaste`. Elsewhere, run `(umask 077 && cat > ~/.config/fox/slack-bot-token)`, paste the token, press Enter, then Ctrl-D. On Windows, save the token alone in that file with any editor.

## Commands

### `github prchecks`

```bash
fox github prchecks 23078 23046 https://github.com/octocat/hello-world/pull/23076
fox github prchecks --once 23078      # one pass; exit 0 passed, 1 failing, 8 pending
```

Watches the CI checks of up to 30 PRs until they all pass, then sends you a Slack or Discord message if the config turns one on. It polls gently, so it stays well inside GitHub's rate limits. Run `fox github prchecks -h` for the flags.

### `github stackstatus`

```bash
fox github stackstatus PROJ-123
```

Shows the base, review decision, merge state and approval check (`approval_check`, as in `github prchecks`) of every open PR that has the key in its title, up to the 30 most recent (it warns when it leaves some out). Flags: `--state`, `--approval-check`.

### `ping`

```bash
fox ping "Deploy finished"                    # the default service (ping.default)
fox ping --slack "Deploy finished"            # Slack, whatever the default is
fox ping --discord "Deploy finished"          # Discord, whatever the default is
fox ping --dest personal "Deploy finished"    # another destination of the service, by name
git log -5 --oneline | fox ping               # the message from stdin (or pass -)
```

Sends a message through Slack or Discord. `ping.default` in the config file, `slack` or `discord`, picks the service, and `--slack` or `--discord` overrides it. With neither a default nor a flag, fox stops with an error and sends nothing. Flags go before the message. With no message and nothing piped in, it exits 2 with the usage, and so does `fox ask`; pass `-` to type the message, ended with Ctrl-D.

It sends with the destination's bot token, so whoever runs it, a script or Claude included, never sees the token. It prints the ID it sent to.

#### Slack

```bash
fox ping --slack --to C0123456789 "hello"     # another user or channel, through the same bot
```

Slack messages go to a destination: a named entry under `slack.destinations`, each with its own bot token (`token_source`) and recipient (`user_id`). `--dest` picks one, and without it fox uses `slack.default`, or the only destination when there is one. `fox github prchecks --dest NAME` picks where the all-passed message goes. It needs `slack.enabled: true`. `--to` takes only Slack IDs (U, W, C, G or D...), not names such as `#general`, so a typo can't reach a channel of the same name. The text is Slack mrkdwn, up to 40,000 characters.

#### Discord

```bash
fox ping --discord --to-user 123456789012345678 "hello"     # DM another user, through the same bot
fox ping --discord --to-channel 876543210987654321 "hello"  # post in another channel
```

It works like Slack, with destinations under `discord.destinations`. Each has a bot token (`token_source`) and either `user_id`, for a DM from the bot, or `channel_id`. It needs `discord.enabled: true`. IDs are Discord's numeric IDs: turn on Developer Mode in Discord's settings, then right-click a user or channel and pick Copy ID. The text is Discord markdown, up to 2,000 characters. Mentions in it never ping anyone, and links show no preview.

To set up a bot: create an application in the Discord Developer Portal, add a bot, copy its token into the token file, and invite it to a server with the `bot` scope and the Send Messages permission. A bot can DM you only while you share a server with it.

### `ask`

```bash
fox ask "Where should I deploy v1.4?" --choice Staging --choice "Prod, 10% rollout" --choice "Prod, everyone"
fox ask --multi "Which PRs should I merge?" --choice "#231" --choice "#234" --choice "#240"
fox ask --timeout 30m "Go ahead?" --choice Yes --choice No
fox ask --no-none "Deploy?" --choice Yes --choice No            # without the "None of these" button
git log -5 --oneline | fox ask --choice Release --choice Wait   # the question from stdin (or pass -)
```

Asks you a question in Slack, waits for you to click, and prints your choice exactly as it was given. A script, or Claude, can use it to get a decision from you while you're away from the computer. With `--multi` you tick several choices and press Submit, and it prints one per line. fox adds a **None of these** button; `--no-none` leaves it out, so exit code 3 can't happen. With `--multi`, Submit needs at least one tick, so `--no-none` then leaves no way to pick nothing.

| exit code | meaning |
| --- | --- |
| 0 | answered; the choice is on stdout |
| 1 | error |
| 2 | usage error |
| 3 | none of these |
| 4 | no answer in time |
| 5 | another question is still open |

**Read the choice, not only the exit code.** Clicking `No` also exits 0, so `fox ask "Deploy?" --choice Yes --choice No && deploy` would deploy either way. Compare the output instead:

```bash
[ "$(fox ask "Deploy?" --choice Yes --choice No)" = Yes ] && deploy
```

- **Limits:** 1 to 10 choices of up to 30 characters each, so Slack shows them whole, and a question of up to 1,500 characters. Hidden and control characters are refused.
- **Timeout:** `--timeout` is the whole wait, from 10s to 24h (default 5m). Claude Code stops a foreground command after 2 minutes unless it's given a longer limit, up to 10 minutes; for a longer wait, have it run `fox ask` in the background.
- **One question at a time:** a second `fox ask` on the same machine waits for up to half its timeout, then exits 5. Slack hands each click to any one connection of an app, so give each machine its own Slack app.
- **Afterwards** the buttons are replaced with the outcome. If fox was killed they stay, but do nothing.

#### Setting it up

Create a separate Slack app for this. Turning on Socket Mode stops an app from using a request URL, and this app should do nothing else.

1. At [api.slack.com/apps](https://api.slack.com/apps), create an app from scratch in your workspace.
2. Under **Socket Mode**, turn it on and generate an app-level token with only the `connections:write` scope. Save that token (`xapp-...`) in the file you name in `app_token_source`.
3. Under **Interactivity & Shortcuts**, check that interactivity is on. Add no shortcuts, slash commands or event subscriptions.
4. Under **OAuth & Permissions**, add only the `chat:write` bot scope and install the app. Save the bot token (`xoxb-...`) in the file you name in `token_source`.
5. Add the destination. `user_id` is your own user ID, for a DM (for a channel, see below):

```yaml
slack:
  enabled: true
  destinations:
    ask:
      user_id: U0123456789
      token_source: ~/.config/fox/slack-bot-token-ask
      app_token_source: ~/.config/fox/slack-app-token-ask
```

Both files need `chmod 600`. Then run `fox config check --dest ask`, and try `fox ask --dest ask "Does this work?" --choice Yes`.

#### Asking in a channel

```yaml
    team:
      user_id: C0123456789        # the channel
      answer_from: [U0123456789]  # you: the only one who can answer
      token_source: ~/.config/fox/slack-bot-token-ask
      app_token_source: ~/.config/fox/slack-app-token-ask
```

`fox ask --dest team ...` then posts the question in the channel, where everyone can read it, and mentions you as the only one who can answer. Without `answer_from`, fox refuses to ask in a channel. When someone else clicks, only they see a note that it didn't count, and fox keeps waiting for you. Invite the bot to the channel first. `answer_from` can list several users, such as `[U0123456789, U0987654321]`: the first to answer decides, and the question then shows who did.

#### Security

- **Slack can only pick a choice.** There is no text field, and fox prints its own copy of the choice, never text from Slack. Messages typed to the bot are dropped.
- **Only you can answer.** A click counts only if it comes from you (`user_id`, or `answer_from` in a channel), on this question's message, before the deadline by Slack's clock.
- **Nothing listens on your machine.** fox opens an encrypted connection to slack.com for as long as the question is open.
- **The question is shown as plain text,** so it can't hide a link or a mention. In a channel, fox adds one line of its own that mentions who can answer.

What it does not do:

- **It doesn't enforce anything.** The program that asked can ignore the answer, or ask about one thing and do another. A program running as you can also read the token files. Don't treat a click as a security approval.
- **It trusts your Slack account.** Whoever can use your Slack session can click for you.
- **The question is stored in Slack,** so keep secrets out of it.

### `version`

```bash
fox version    # or fox --version, fox -v
# fox v0.1.0 (commit 7cf0d25891f8, go1.27.3, darwin/arm64)
```

Go stamps the version from git at build time, for `make install` and `go install ...@latest` alike: a tag such as `v0.1.0` when the commit is tagged, otherwise a pseudo-version such as `v0.1.1-0.20261219083935-890f2eaa271d`, with `+dirty` for a build with uncommitted changes. To release, tag a commit with `git tag v0.2.0` and push the tag. A build made outside git can set it with `go build -ldflags "-X main.version=v0.2.0" ./cmd/fox`; without either it reports `dev`.

### `config`

```bash
fox config init               # write the template to ~/.config/fox/config.yaml (mode 600)
fox config path               # print where the config lives
fox config check              # validate it: repo, approval check, every Slack and Discord destination's token (sends nothing)
fox config check --dest work  # only destinations with this name (also checks its fox ask token)
fox config check --send-test  # also send a test message to each destination checked
```

The template is [config.example.yaml](cmd/fox/config.example.yaml). The real file lives outside the repo, under `$XDG_CONFIG_HOME` or `~/.config` (or `$FOX_CONFIG`), and `config.yaml` is git-ignored here in case a copy lands in the repo.

Keeping the bot tokens safe (Slack and Discord alike):
- **The config never holds a token.** Each destination's `token_source` (and `app_token_source`, for `fox ask`) points at a file that holds only the token, and that's the only way to give it. fox reads the file itself and runs no shell or other program to get the token.
- **The token file must be `chmod 600`** and contain the bare token. A `KEY=value` line is refused, so pointing it at a shell file by mistake fails clearly.
- **The token is never printed.** `config check` shows only its first and last characters, and errors never include it.
- **Typos are caught:** an unknown key in the file is an error, so `enabeld: true` can't silently leave Slack off.

## Releasing

Commit and push to main, then:

```bash
make release-patch   # v0.2.0 -> v0.2.1
make release-minor   # v0.2.0 -> v0.3.0
make release-major   # v0.2.0 -> v1.0.0
make release TAG=v0.2.0  # a version of your choice
```

Each checks that main is clean and pushed and that the tag is new, runs the tests, then tags HEAD and pushes the tag. The first three count up from the highest `vX.Y.Z` tag.

[release.yml](.github/workflows/release.yml) then runs the tests, builds fox for macOS, Linux and Windows, and publishes a GitHub release with the archives and a `checksums.txt`. It fails the release if a binary does not report the tag as its version.

## Adding a command

Put it in the package of the service it belongs to, for example `internal/github/foo.go`:

```go
// RunFoo is fox github foo. load reads the config file.
func RunFoo(ctx context.Context, fs *flag.FlagSet, args []string, load func() (*Env, error)) error {
	repo := repoFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return cli.ErrUsage
	}
	env, err := load()
	if err != nil {
		return err
	}
	r, err := ResolveRepo(*repo, env.Config)
	if err != nil {
		return err
	}
	var prs []struct{ Number int `json:"number"` }
	return gh(ctx, r, &prs, nil, "pr", "list", "--json", "number")
}
```

Then add it to the `github` group in `commands` in `cmd/fox/main.go`, next to `prchecks`, and it runs as `fox github foo`. Return `cli.ExitError{Code: 3, Msg: "..."}` for a specific exit code. A new service, such as Telegram, gets its own `internal/telegram/` package, a section type in `config.File` and its commands in `main.go`.

## License

Copyright 2026 Majid Q. Licensed under the [Apache License 2.0](LICENSE).
