package github

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/abumq/fox/internal/cli"
)

type pullRequest struct {
	Number            int          `json:"number"`
	BaseRefName       string       `json:"baseRefName"`
	ReviewDecision    string       `json:"reviewDecision"`
	MergeStateStatus  string       `json:"mergeStateStatus"`
	StatusCheckRollup []rollupItem `json:"statusCheckRollup"`
}

// rollupItem is either a check run (name, status, conclusion) or a commit
// status context (context, state).
type rollupItem struct {
	Name       string `json:"name"`
	Context    string `json:"context"`
	State      string `json:"state"`
	Conclusion string `json:"conclusion"`
	Status     string `json:"status"`
}

// rollupResult returns the outcome of the first item whose name contains
// substr, or "" when there is none.
func rollupResult(items []rollupItem, substr string) string {
	for _, it := range items {
		if strings.Contains(cmp.Or(it.Context, it.Name), substr) {
			return cmp.Or(it.State, it.Conclusion, it.Status)
		}
	}
	return ""
}

// stackApproval is the APPROVAL column: blank with no check configured, "?"
// when the PR has no such check.
func stackApproval(items []rollupItem, check string) string {
	if check == "" {
		return ""
	}
	return cmp.Or(rollupResult(items, check), "?")
}

// RunStackStatus is fox github stackstatus. load reads the config file.
func RunStackStatus(ctx context.Context, fs *flag.FlagSet, args []string, load func() (*Env, error)) error {
	repoArg := repoFlag(fs)
	state := fs.String("state", "open", "PR state: open, closed, merged or all")
	approvalCheckArg := fs.String("approval-check", "", "status check shown in the APPROVAL column (default approval_check from the config)")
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
	cfg := env.Config
	repo, err := ResolveRepo(*repoArg, cfg)
	if err != nil {
		return err
	}

	// Ask for one more than the cap, to tell whether any were left out.
	// Sorting newest first makes trimming keep the most recent maxPRs.
	var prs []pullRequest
	err = gh(ctx, repo, &prs, nil, "pr", "list",
		"--search", fs.Arg(0)+" in:title sort:created-desc", "--state", *state, "--limit", strconv.Itoa(maxPRs+1),
		"--json", "number,baseRefName,reviewDecision,mergeStateStatus,statusCheckRollup")
	if err != nil {
		return err
	}
	if len(prs) > maxPRs {
		prs = prs[:maxPRs]
		fmt.Fprintf(os.Stderr, "More than %d PRs match; showing the %d most recent.\n", maxPRs, maxPRs)
	}
	slices.SortFunc(prs, func(a, b pullRequest) int { return cmp.Compare(a.Number, b.Number) })

	check := approvalCheck(fs, *approvalCheckArg, cfg)

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PR\tBASE\tREVIEW\tMERGE\tAPPROVAL")
	for _, p := range prs {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", prURL(repo, p.Number), p.BaseRefName,
			cmp.Or(p.ReviewDecision, "-"), p.MergeStateStatus,
			stackApproval(p.StatusCheckRollup, check))
	}
	return tw.Flush()
}
