package main

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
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
