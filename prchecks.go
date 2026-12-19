package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Status icons. Each is one wide emoji codepoint so displayWidth stays exact.
const (
	iconQueued   = "⏳"
	iconChecking = "🔄"
	iconFailing  = "❌"
	iconPending  = "🟠"
	iconPassed   = "✅"
	iconError    = "🚫"
)

type check struct {
	Name   string `json:"name"`
	Bucket string `json:"bucket"` // pass, fail, pending, skipping or cancel
}

type checkCounts struct {
	cancelled, failing, passed, skipped, pending int
	failingNames                                 []string // failed and cancelled checks
	approval                                     string   // bucket of the approval check; "" when the PR has none
}

// failed reports whether a check failed or was cancelled: a cancelled check
// did not pass, so it blocks the PR like a failure.
func (c checkCounts) failed() bool { return c.failing+c.cancelled > 0 }

// countChecks counts checks per bucket. An unknown bucket counts as pending,
// so a PR is never reported as passed by mistake.
func countChecks(checks []check) checkCounts {
	var c checkCounts
	for _, ch := range checks {
		switch ch.Bucket {
		case "pass":
			c.passed++
		case "fail":
			c.failing++
			c.failingNames = append(c.failingNames, ch.Name)
		case "skipping":
			c.skipped++
		case "cancel":
			c.cancelled++
			c.failingNames = append(c.failingNames, ch.Name+" (cancelled)")
		default:
			c.pending++
		}
	}
	return c
}

// approvalBucket sums up the checks whose name contains name: a failure or
// cancel wins, then pending, then pass. "" means no check matches.
func approvalBucket(checks []check, name string) string {
	if name == "" {
		return ""
	}
	var buckets []string
	for _, ch := range checks {
		if strings.Contains(ch.Name, name) {
			buckets = append(buckets, ch.Bucket)
		}
	}
	switch {
	case len(buckets) == 0:
		return ""
	case slices.Contains(buckets, "fail"), slices.Contains(buckets, "cancel"):
		return "fail"
	case slices.ContainsFunc(buckets, func(b string) bool { return b != "pass" && b != "skipping" }):
		return "pending"
	case slices.Contains(buckets, "pass"):
		return "pass"
	default:
		return "skipping"
	}
}

var errNoChecks = errors.New("no checks reported yet")

func fetchChecks(ctx context.Context, repo string, pr int, approvalCheck string) (checkCounts, error) {
	var checks []check
	err := gh(ctx, repo, &checks, []int{1, 8}, "pr", "checks", strconv.Itoa(pr), "--json", "name,bucket")
	if ge, ok := errors.AsType[*ghError](err); ok && strings.Contains(ge.stderr, "no checks reported") {
		return checkCounts{}, errNoChecks
	}
	if err != nil {
		return checkCounts{}, err
	}
	if len(checks) == 0 {
		return checkCounts{}, errNoChecks
	}
	c := countChecks(checks)
	c.approval = approvalBucket(checks, approvalCheck)
	return c, nil
}

type review struct {
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
	AuthorAssociation string `json:"authorAssociation"`
	State             string `json:"state"`
}

// approversOf returns who approved, from each reviewer's latest review. Only
// owners, members and collaborators count, as for GitHub's own approval
// rules, which leaves out review bots that are plain user accounts.
func approversOf(reviews []review) []string {
	approvers := []string{} // not nil: nil means "not looked up yet"
	for _, r := range reviews {
		if r.State == "APPROVED" && slices.Contains([]string{"OWNER", "MEMBER", "COLLABORATOR"}, r.AuthorAssociation) {
			approvers = append(approvers, r.Author.Login)
		}
	}
	return approvers
}

// fetchApprovers costs one gh call, so refresh makes it only when the
// approval check turns to passed.
func fetchApprovers(ctx context.Context, repo string, pr int) ([]string, error) {
	var v struct {
		LatestReviews []review `json:"latestReviews"`
	}
	if err := gh(ctx, repo, &v, nil, "pr", "view", strconv.Itoa(pr), "--json", "latestReviews"); err != nil {
		return nil, err
	}
	return approversOf(v.LatestReviews), nil
}

type watchedPR struct {
	repo    string
	number  int
	icon    string
	counts  *checkCounts // nil until a check succeeds
	checked string       // time of the last check
	note    string
	passed  bool
	cached  bool // passed according to the cache, not yet re-checked this run

	// approvers are who approved, looked up when the approval check passes.
	// nil means not looked up: before it passes, or after the lookup failed.
	approvers []string
}

// needsCheck is true while the PR is in the rotation: until it passes, and
// once more if its pass came from the cache.
func (pr *watchedPR) needsCheck() bool { return !pr.passed || pr.cached }

// checkedAt formats when a PR was checked on GitHub: the time alone for
// today, with the date for an older cached result.
func checkedAt(t, now time.Time) string {
	if y, m, d := t.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return t.Format(time.TimeOnly)
	}
	return t.Format("Jan 2 15:04")
}

func (pr *watchedPR) refresh(ctx context.Context, approvalCheck string) {
	c, err := fetchChecks(ctx, pr.repo, pr.number, approvalCheck)
	pr.checked = checkedAt(time.Now(), time.Now())
	pr.counts, pr.note, pr.passed, pr.cached = nil, "", false, false
	switch {
	case errors.Is(err, errNoChecks):
		pr.icon, pr.note = iconPending, err.Error()
	case err != nil:
		pr.icon, pr.note = iconError, truncate(err.Error(), 70)
	default:
		pr.counts = &c
		switch {
		case c.approval != "pass":
			pr.approvers = nil
		case pr.approvers == nil: // it just passed, or the last lookup failed
			pr.approvers, _ = fetchApprovers(ctx, pr.repo, pr.number)
		}
		switch {
		case c.failed():
			pr.icon, pr.note = iconFailing, truncate("failing: "+strings.Join(c.failingNames, ", "), 70)
		case c.pending > 0:
			pr.icon = iconPending
		default:
			pr.icon, pr.passed = iconPassed, true
		}
	}
}

// minStepFloor keeps a single run from polling GitHub faster than one PR
// every 5s. Each poll is about 2 GraphQL requests, so the floor caps a run
// at roughly 1,440 points an hour out of the 5,000 a user gets.
const minStepFloor = 5 * time.Second

// runPRChecks polls one PR at a time, round-robin, so that a full sweep takes
// about --cycle however many PRs are watched, never faster than --min-step
// per gh call. The request rate therefore depends on the flags, not on the
// number of PRs. A PR leaves the rotation once all its checks pass; a failing
// PR stays in it so that a re-run is picked up.
//
// PRs that passed in an earlier run are read from a cache file and shown as
// passed straight away. The PRs not in the cache are checked first, then each
// cached one is re-checked once, because a new push resets its checks.
func runPRChecks(ctx context.Context, fs *flag.FlagSet, args []string) error {
	repo := repoFlag(fs)
	cycle := fs.Duration("cycle", 2*time.Minute, "target time for one sweep over all active PRs")
	minStep := fs.Duration("min-step", 10*time.Second, fmt.Sprintf("minimum delay between two gh calls (at least %s)", minStepFloor))
	once := fs.Bool("once", false, "check every PR once and exit: 0 all passed, 1 failing or cancelled, 8 pending")
	noCache := fs.Bool("no-cache", false, "ignore and do not update the cache of passed PRs")
	noNotify := fs.Bool("no-notify", false, "do not send the Slack or Discord message set up in the config file")
	dest := fs.String("dest", "", "Slack destination for the all-passed message (default slack.default)")
	discordDest := fs.String("discord-dest", "", "Discord destination for the all-passed message (default discord.default)")
	approvalCheckArg := fs.String("approval-check", "", "status check shown in the approval column (default approval_check from the config); empty leaves the column blank")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errUsage
	}
	if *minStep < minStepFloor {
		return fmt.Errorf("%w: --min-step must be at least %s", errUsage, minStepFloor)
	}

	cfg, err := loadUserConfig()
	if err != nil {
		return err
	}

	var prs []*watchedPR
	for _, a := range fs.Args() {
		r, n, err := parsePRRef(a)
		if err != nil {
			return fmt.Errorf("%w: %v", errUsage, err)
		}
		if r == "" { // a bare number: only a URL names its own repo
			if r, err = resolveRepo(*repo, cfg); err != nil {
				return err
			}
		}
		pr := &watchedPR{repo: r, number: n, icon: iconQueued, note: "queued"}
		if slices.ContainsFunc(prs, func(p *watchedPR) bool { return p.repo == pr.repo && p.number == pr.number }) {
			continue // a duplicate would only cost extra gh calls
		}
		prs = append(prs, pr)
	}
	if len(prs) > maxPRs {
		return fmt.Errorf("%w: at most %d PRs at a time, got %d", errUsage, maxPRs, len(prs))
	}

	p := &poller{prs: prs, approvalCheck: approvalCheck(fs, *approvalCheckArg, cfg)}
	if !*noCache {
		p.cache, p.cacheErr = defaultPassCache()
		p.applyCache()
	}
	p.order = checkOrder(prs)
	if !*once && !*noNotify {
		p.setupNotifiers(cfg, *dest, *discordDest)
	}

	if *once {
		return p.checkOnce(ctx)
	}
	return p.watch(ctx, *cycle, *minStep)
}

type poller struct {
	approvalCheck string // name of the status check shown in the approval column

	prs      []*watchedPR // in the order given, for display
	order    []*watchedPR // in the order to check them
	cache    *passCache   // nil when disabled
	cacheErr error        // why the cache was disabled, shown in the header

	alerts []*alert // one per messaging service in the config file
}

// notifier sends a message to one configured destination.
type notifier interface {
	send(ctx context.Context, text string) error
	where() string
}

// alert is the "all passed" message on one messaging service.
type alert struct {
	service string // "Slack" or "Discord"
	n       notifier
	link    func(url, text string) string // a link in the service's markup
	status  string                        // shown in the header
}

// setupNotifiers turns on the "all passed" message for each messaging
// service the config file enables. Without a config file nothing is shown or
// sent; a service that is enabled but unusable is reported in the header and
// the run goes on.
func (p *poller) setupNotifiers(cfg *config, slackDest, discordDest string) {
	if n, err := cfg.newSlackNotifier(slackDest); err != nil || n != nil {
		p.addAlert("Slack", slackLink, n, err)
	}
	if n, err := cfg.newDiscordNotifier(discordDest); err != nil || n != nil {
		p.addAlert("Discord", discordLink, n, err)
	}
}

// addAlert adds a service's alert, or with err the reason it is off.
func (p *poller) addAlert(service string, link func(url, text string) string, n notifier, err error) {
	a := &alert{service: service, link: link}
	if err != nil {
		a.status = service + " off: " + err.Error()
	} else {
		a.n, a.status = n, service+": will message "+n.where()+" when all PRs pass"
	}
	p.alerts = append(p.alerts, a)
}

// notifyAllPassed sends the message on each service once every PR has passed.
func (p *poller) notifyAllPassed(ctx context.Context) {
	for _, a := range p.alerts {
		if a.n == nil {
			continue
		}
		if err := a.n.send(ctx, allPassedMessage(p.prs, a.link)); err != nil {
			a.status = a.service + " message failed: " + err.Error()
			continue
		}
		a.status = a.service + ": message sent to " + a.n.where()
	}
}

func slackLink(url, text string) string { return "<" + url + "|" + text + ">" }

// discordLink wraps the URL in <> so Discord shows no preview for it.
func discordLink(url, text string) string { return "[" + text + "](<" + url + ">)" }

func allPassedMessage(prs []*watchedPR, link func(url, text string) string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "✅ All %d PRs passed their checks:", len(prs))
	for _, pr := range prs {
		fmt.Fprintf(&b, "\n• %s", link(prURL(pr.repo, pr.number), fmt.Sprintf("%s#%d", pr.repo, pr.number)))
	}
	return b.String()
}

// applyCache marks the PRs found in the cache as passed. On any cache error
// the run continues without the cache.
func (p *poller) applyCache() {
	if p.cache == nil {
		return
	}
	entries, err := p.cache.load()
	if err != nil {
		p.cache, p.cacheErr = nil, err
		return
	}
	for _, pr := range p.prs {
		e, ok := entries[passKey(pr.repo, pr.number)]
		if !ok || e.Cancelled > 0 { // older runs cached PRs with cancelled checks as passed
			continue
		}
		pr.passed, pr.cached, pr.icon = true, true, iconPassed
		pr.counts = &checkCounts{passed: e.Passed, skipped: e.Skipped, cancelled: e.Cancelled, approval: e.Approval}
		pr.approvers = e.Approvers
		pr.checked, pr.note = checkedAt(e.PassedAt, time.Now()), "from cache"
	}
}

// checkOrder puts the PRs that are not in the cache first, keeping the order
// given within each group.
func checkOrder(prs []*watchedPR) []*watchedPR {
	var fresh, cached []*watchedPR
	for _, pr := range prs {
		if pr.cached {
			cached = append(cached, pr)
		} else {
			fresh = append(fresh, pr)
		}
	}
	return append(fresh, cached...)
}

// check refreshes one PR and records the result in the cache: a pass is
// added, a definite failure or pending state removes it. A gh error leaves
// the cache alone, since it says nothing about the checks.
func (p *poller) check(ctx context.Context, pr *watchedPR) {
	pr.refresh(ctx, p.approvalCheck)
	if p.cache == nil || ctx.Err() != nil || pr.icon == iconError {
		return
	}
	key := passKey(pr.repo, pr.number)
	err := p.cache.update(func(m map[string]passEntry) bool {
		if pr.passed {
			c := pr.counts
			m[key] = passEntry{PassedAt: time.Now(), Passed: c.passed, Skipped: c.skipped, Cancelled: c.cancelled, Approval: c.approval, Approvers: pr.approvers}
			return true
		}
		_, had := m[key]
		delete(m, key)
		return had
	})
	if err != nil {
		p.cache, p.cacheErr = nil, err
	}
}

func (p *poller) checkOnce(ctx context.Context) error {
	for _, pr := range p.order {
		p.check(ctx, pr)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	p.renderStatus(os.Stderr)
	renderPRs(p.prs)
	pending := false
	for _, pr := range p.prs {
		switch pr.icon {
		case iconFailing, iconError:
			return exitError{1, "some checks are failing"}
		case iconPending:
			pending = true
		}
	}
	if pending {
		return exitError{8, "some checks are pending"}
	}
	return nil
}

func (p *poller) watch(ctx context.Context, cycle, minStep time.Duration) error {
	step := func() (int, time.Duration) {
		active := 0
		for _, pr := range p.prs {
			if pr.needsCheck() {
				active++
			}
		}
		return active, max(cycle/time.Duration(max(active, 1)), minStep)
	}
	show := func() {
		active, d := step()
		fmt.Print("\033[H\033[2J") // clear screen
		if active > 0 {
			fmt.Printf("Monitoring %d/%d active PRs (1 every %s) — %s\n", active, len(p.prs), d, time.Now().Format(time.TimeOnly))
		} else {
			fmt.Printf("All %d PRs passed! Finished at %s\n", len(p.prs), time.Now().Format(time.TimeOnly))
		}
		p.renderStatus(os.Stdout)
		renderPRs(p.prs)
	}

	show()
	for {
		for _, pr := range p.order {
			if !pr.needsCheck() {
				continue
			}
			if pr.checked != "" || pr.cached {
				pr.icon = iconChecking
				show()
			}
			p.check(ctx, pr)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			show()

			active, d := step()
			if active == 0 {
				p.notifyAllPassed(ctx)
				show()
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
			}
		}
	}
}

func (p *poller) renderStatus(w io.Writer) {
	if p.cacheErr != nil {
		fmt.Fprintf(w, "Cache disabled: %v\n", p.cacheErr)
	}
	for _, a := range p.alerts {
		fmt.Fprintln(w, a.status)
	}
}

func renderPRs(prs []*watchedPR) {
	rows := [][]string{{"PR", "status", "cancelled", "failing", "successful", "skipped", "pending", "checked", "note", "approval"}}
	for _, pr := range prs {
		counts := []string{"-", "-", "-", "-", "-"}
		if c := pr.counts; c != nil {
			counts = []string{strconv.Itoa(c.cancelled), strconv.Itoa(c.failing), strconv.Itoa(c.passed), strconv.Itoa(c.skipped), strconv.Itoa(c.pending)}
		}
		row := append([]string{prURL(pr.repo, pr.number), pr.icon}, counts...)
		rows = append(rows, append(row, cmp.Or(pr.checked, "-"), pr.note, approvalCell(pr.counts, pr.approvers)))
	}
	writeMarkdownTable(os.Stdout, rows)
}

// approvalCell shows the approval check's state and, once it passed, who
// approved. It is empty when the PR has no such check.
func approvalCell(c *checkCounts, approvers []string) string {
	if c == nil {
		return "-"
	}
	switch c.approval {
	case "":
		return ""
	case "pass":
		return strings.TrimSpace(iconPassed + " " + strings.Join(approvers, ", "))
	case "fail":
		return iconFailing
	case "skipping":
		return "skipped"
	default:
		return iconPending
	}
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-3]) + "..."
	}
	return s
}
