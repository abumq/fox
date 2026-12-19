package github

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/abumq/fox/internal/notify"
)

func TestApprovalBucket(t *testing.T) {
	trigger := check{"Trigger the engineer approval check", "pass"}
	tests := []struct {
		name   string
		checks []check
		want   string
	}{
		{"passed", []check{trigger, {"engineer-approval (develop)", "pass"}}, "pass"},
		{"pending", []check{{"engineer-approval (develop)", "pending"}}, "pending"},
		{"unknown bucket is pending", []check{{"engineer-approval", "something-new"}}, "pending"},
		{"failed", []check{{"engineer-approval", "fail"}}, "fail"},
		{"cancelled is failed", []check{{"engineer-approval", "cancel"}}, "fail"},
		{"fail beats pass", []check{{"engineer-approval (develop)", "pass"}, {"engineer-approval (main)", "fail"}}, "fail"},
		{"pending beats pass", []check{{"engineer-approval (develop)", "pass"}, {"engineer-approval (main)", "pending"}}, "pending"},
		{"skipped", []check{{"engineer-approval", "skipping"}}, "skipping"},
		{"no such check", []check{trigger, {"build", "pass"}}, ""},
	}
	for _, tt := range tests {
		if got := approvalBucket(tt.checks, "engineer-approval"); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	if got := approvalBucket([]check{{"engineer-approval", "pass"}}, ""); got != "" {
		t.Errorf("an empty check name must match nothing, got %q", got)
	}
}

func TestApproversOf(t *testing.T) {
	r := func(login, assoc, state string) review {
		var v review
		v.Author.Login, v.AuthorAssociation, v.State = login, assoc, state
		return v
	}
	got := approversOf([]review{
		r("alice", "MEMBER", "APPROVED"),
		r("review-bot", "NONE", "APPROVED"), // a bot on a plain user account
		r("bob", "COLLABORATOR", "APPROVED"),
		r("carol", "MEMBER", "CHANGES_REQUESTED"),
		r("dave", "OWNER", "COMMENTED"),
	})
	if want := []string{"alice", "bob"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := approversOf(nil); got == nil || len(got) != 0 {
		t.Errorf("no approvals must be an empty, non-nil list, got %#v", got)
	}
}

func TestApprovalCell(t *testing.T) {
	tests := []struct {
		name      string
		counts    *checkCounts
		approvers []string
		want      string
	}{
		{"not checked yet", nil, nil, "-"},
		{"no approval check", &checkCounts{}, nil, ""},
		{"passed with approvers", &checkCounts{approval: "pass"}, []string{"alice", "bob"}, "✅ alice, bob"},
		{"passed, approvers unknown", &checkCounts{approval: "pass"}, nil, "✅"},
		{"pending", &checkCounts{approval: "pending"}, nil, "🟠"},
		{"failed", &checkCounts{approval: "fail"}, nil, "❌"},
		{"skipped", &checkCounts{approval: "skipping"}, nil, "skipped"},
	}
	for _, tt := range tests {
		if got := approvalCell(tt.counts, tt.approvers); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestApplyCacheRestoresApprovers(t *testing.T) {
	c := &passCache{filepath.Join(t.TempDir(), "cache.json")}
	if err := c.update(func(m map[string]passEntry) bool {
		m[passKey("a/b", 1)] = passEntry{PassedAt: time.Now(), Passed: 3, Approval: "pass", Approvers: []string{"alice"}}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	pr := &watchedPR{repo: "a/b", number: 1}
	(&poller{prs: []*watchedPR{pr}, cache: c}).applyCache()
	if got := approvalCell(pr.counts, pr.approvers); got != "✅ alice" {
		t.Errorf("approval cell = %q, want the cached approver", got)
	}
}

func TestAllPassedMessage(t *testing.T) {
	link := func(url, text string) string { return "<" + url + "|" + text + ">" }
	got := allPassedMessage([]*watchedPR{{repo: "a/b", number: 1}, {repo: "a/b", number: 22}}, link)
	want := "✅ All 2 PRs passed their checks:\n• <https://github.com/a/b/pull/1|a/b#1>\n• <https://github.com/a/b/pull/22|a/b#22>"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// fakeNotifier records what it was asked to send.
type fakeNotifier struct {
	sent []string
	err  error
}

func (f *fakeNotifier) Send(_ context.Context, text string) error {
	f.sent = append(f.sent, text)
	return f.err
}
func (f *fakeNotifier) Where() string                { return "fake (U1)" }
func (f *fakeNotifier) Link(url, text string) string { return text + " " + url }

func TestNotifyAllPassedUsesEachServicesLinks(t *testing.T) {
	ok, broken := &fakeNotifier{}, &fakeNotifier{err: errors.New("boom")}
	p := &poller{prs: []*watchedPR{{repo: "a/b", number: 1}}}
	p.setupNotifiers([]notify.Target{
		{Service: "Slack", Notifier: ok},
		{Service: "Discord", Notifier: broken},
		{Service: "Other", Err: errors.New("no token")},
	})
	p.notifyAllPassed(context.Background())
	if len(ok.sent) != 1 || !strings.Contains(ok.sent[0], "a/b#1 https://github.com/a/b/pull/1") {
		t.Errorf("sent = %q", ok.sent)
	}
	var statuses []string
	for _, a := range p.alerts {
		statuses = append(statuses, a.status)
	}
	want := []string{"Slack: message sent to fake (U1)", "Discord message failed: boom", "Other off: no token"}
	if !reflect.DeepEqual(statuses, want) {
		t.Errorf("statuses = %q, want %q", statuses, want)
	}
}
