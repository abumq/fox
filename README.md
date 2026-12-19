# fox

[![Release](https://img.shields.io/github/v/release/abumq/fox?sort=semver)](https://github.com/abumq/fox/releases/latest)
[![Release build](https://github.com/abumq/fox/actions/workflows/release.yml/badge.svg)](https://github.com/abumq/fox/actions/workflows/release.yml)
[![Go version](https://img.shields.io/github/go-mod/go-version/abumq/fox)](go.mod)
[![Go Reference](https://pkg.go.dev/badge/github.com/abumq/fox.svg)](https://pkg.go.dev/github.com/abumq/fox/cmd/fox)
[![Go Report Card](https://goreportcard.com/badge/github.com/abumq/fox)](https://goreportcard.com/report/github.com/abumq/fox)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue)](LICENSE)

A small command-line toolbox I use personally for everyday tasks, such as keeping an eye on pull requests or sending a quick message. I've made it open source in the hope that someone else finds it useful.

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
- **Windows:** the config is `%USERPROFILE%\.config\fox\config.yaml` and the cache is `%LOCALAPPDATA%\fox`. Windows has no `chmod 600`, so fox skips the token file's mode check there. Your user folder is already private to you. Use Windows Terminal, which understands the screen clearing in `prchecks`.

The token-file command in the config template uses macOS's `pbpaste`. Elsewhere, run `(umask 077 && cat > ~/.config/fox/slack-bot-token)`, paste the token, press Enter, then Ctrl-D. On Windows, save the token alone in that file with any editor.

## Commands

### `prchecks`

```bash
fox prchecks 23078 23046 https://github.com/octocat/hello-world/pull/23076
fox prchecks --once 23078      # one pass; exit 0 passed, 1 failing, 8 pending
```

Watches the CI checks of up to 30 PRs until they all pass, then sends you a Slack or Discord message if the config turns one on. It polls gently, so it stays well inside GitHub's rate limits. Run `fox prchecks -h` for the flags.

### `slack`

```bash
fox slack "Deploy finished"                  # the default destination
fox slack --dest personal "Deploy finished"  # another destination, by name
fox slack --to C0123456789 "hello"           # another user or channel, through the same bot
git log -5 --oneline | fox slack             # the message from stdin (or pass -)
```

Slack messages go to a destination: a named entry under `slack.destinations`, each with its own bot token (`token_source`) and recipient (`user_id`). `--dest` picks one, and without it fox uses `slack.default`, or the only destination when there is one. `fox prchecks --dest NAME` picks where the all-passed message goes. `fox slack` sends with the destination's bot token, so whoever runs it, a script or Claude included, never sees the token. It needs `slack.enabled: true`. `--to` takes only Slack IDs (U, W, C, G or D...), not names such as `#general`, so a typo can't reach a channel of the same name. The text is Slack mrkdwn, up to 40,000 characters. It prints the ID it sent to.

### `discord`

```bash
fox discord "Deploy finished"                        # the default destination
fox discord --dest alerts "Deploy finished"          # another destination, by name
fox discord --to-user 123456789012345678 "hello"     # DM another user, through the same bot
fox discord --to-channel 876543210987654321 "hello"  # post in another channel
git log -5 --oneline | fox discord                   # the message from stdin (or pass -)
```

It works like `fox slack`, with destinations under `discord.destinations`. Each has a bot token (`token_source`) and either `user_id`, for a DM from the bot, or `channel_id`. It needs `discord.enabled: true`. IDs are Discord's numeric IDs: turn on Developer Mode in Discord's settings, then right-click a user or channel and pick Copy ID. The text is Discord markdown, up to 2,000 characters. Mentions in it never ping anyone, and links show no preview.

To set up a bot: create an application in the Discord Developer Portal, add a bot, copy its token into the token file, and invite it to a server with the `bot` scope and the Send Messages permission. A bot can DM you only while you share a server with it.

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
fox config check --dest work  # only destinations with this name
fox config check --send-test  # also send a test message to each destination checked
```

The template is [config.example.yaml](cmd/fox/config.example.yaml). The real file lives outside the repo, under `$XDG_CONFIG_HOME` or `~/.config` (or `$FOX_CONFIG`), and `config.yaml` is git-ignored here in case a copy lands in the repo.

Keeping the bot tokens safe (Slack and Discord alike):
- **The config never holds a token.** Each destination's `token_source` points at a file that holds only the token, and that's the only way to give it. fox reads the file itself and runs no shell or other program to get the token.
- **The token file must be `chmod 600`** and contain the bare token. A `KEY=value` line is refused, so pointing it at a shell file by mistake fails clearly.
- **The token is never printed.** `config check` shows only its first and last characters, and errors never include it.
- **Typos are caught:** an unknown key in the file is an error, so `enabeld: true` can't silently leave Slack off.

### `stackstatus`

```bash
fox stackstatus PROJ-123
```

Shows the base, review decision, merge state and approval check (`approval_check`, as in `prchecks`) of every open PR that has the key in its title, up to the 30 most recent (it warns when it leaves some out). Flags: `--state`, `--approval-check`.

## Layout

The sources are in `cmd/fox/`, one `package main` with one file per concern (tests sit next to their file). `go.mod`, the `Makefile` and this README are at the top.

| file | what |
| --- | --- |
| `main.go` | command list, dispatch, exit codes |
| `gh.go` | `gh()` runs the CLI and decodes JSON; `-R` handling; PR URL parsing |
| `table.go` | markdown table that aligns emoji (plain tables use `text/tabwriter`) |
| `config.go` | config file location, loading, repo, Slack and Discord destinations and tokens |
| `cache.go` | the cache of passed PRs |
| `slack.go` | Slack Web API client |
| `discord.go` | Discord REST API client |
| `prchecks.go`, `stackstatus.go`, `slackcmd.go`, `discordcmd.go`, `configcmd.go`, `version.go` | one file per command |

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

Write `cmd/fox/foo.go`:

```go
func runFoo(ctx context.Context, fs *flag.FlagSet, args []string) error {
	repo := repoFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errUsage
	}
	cfg, err := loadUserConfig()
	if err != nil {
		return err
	}
	r, err := resolveRepo(*repo, cfg)
	if err != nil {
		return err
	}
	var prs []struct{ Number int `json:"number"` }
	return gh(ctx, r, &prs, nil, "pr", "list", "--json", "number")
}
```

Then add `{"foo", "Does foo", "[flags] <arg>", runFoo}` to `commands` in `cmd/fox/main.go`. Return `exitError{code, msg}` for a specific exit code. Once the files get crowded, move the `gh` helpers into `internal/gh` (an `internal/` folder at the top).

## License

Copyright 2026 Majid Q. Licensed under the [Apache License 2.0](LICENSE).
