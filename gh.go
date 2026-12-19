package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// maxPRs caps how many PRs a command works on in one run.
const maxPRs = 30

// repoFlag adds -R. Pass its value to resolveRepo.
func repoFlag(fs *flag.FlagSet) *string {
	return fs.String("R", "", "repository OWNER/NAME (default $FOX_REPO, then github_repo in the config file)")
}

var repoRe = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)

// resolveRepo picks the repository from -R, then $FOX_REPO, then
// github_repo in the config file.
func resolveRepo(flagValue string, cfg *config) (string, error) {
	repo := cmp.Or(flagValue, os.Getenv("FOX_REPO"), cfg.GitHubRepo)
	if repo == "" {
		return "", fmt.Errorf("%w: no repository: set github_repo in %s, set $FOX_REPO, or pass -R OWNER/NAME", errUsage, cfg.path)
	}
	if !repoRe.MatchString(repo) {
		return "", fmt.Errorf("%w: repository %q is not OWNER/NAME, such as octocat/hello-world", errUsage, repo)
	}
	return repo, nil
}

// ghError is a non-zero exit of the gh CLI.
type ghError struct {
	code   int
	stderr string
}

func (e *ghError) Error() string {
	return fmt.Sprintf("gh exited %d: %s", e.code, cmp.Or(firstLine(e.stderr), "no output"))
}

// gh runs `gh <args> -R <repo>` and decodes its JSON output into out. Exit
// codes in okCodes still count as success when gh printed JSON: `gh pr
// checks` exits 1 when checks fail and 8 while they are pending.
func gh(ctx context.Context, repo string, out any, okCodes []int, args ...string) error {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "gh", append(args, "-R", repo)...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "NO_COLOR=1")

	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		ee, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			return fmt.Errorf("running gh: %w", err)
		}
		gerr := &ghError{ee.ExitCode(), strings.TrimSpace(stderr.String())}
		if !slices.Contains(okCodes, gerr.code) || len(bytes.TrimSpace(stdout.Bytes())) == 0 {
			return gerr
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), out); err != nil {
		return fmt.Errorf("decoding gh output: %w", err)
	}
	return nil
}

func prURL(repo string, number int) string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", repo, number)
}

var prPathRe = regexp.MustCompile(`^/([^/]+/[^/]+)/pull/(\d+)`)

// parsePRRef accepts "123", "#123" or a GitHub PR URL. For a URL it also
// returns the repo ("owner/name"); otherwise repo is "".
func parsePRRef(s string) (repo string, number int, err error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return "", n, nil
	}
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		if m := prPathRe.FindStringSubmatch(u.Path); m != nil {
			n, _ := strconv.Atoi(m[2])
			return m[1], n, nil
		}
	}
	return "", 0, fmt.Errorf("not a PR number or URL: %q", s)
}

func firstLine(s string) string {
	for l := range strings.Lines(s) {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}
