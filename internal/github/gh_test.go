package github

import (
	"flag"
	"reflect"
	"strings"
	"testing"
)

func TestParsePRRef(t *testing.T) {
	tests := []struct {
		in       string
		wantRepo string
		wantNum  int
		wantErr  bool
	}{
		{in: "123", wantNum: 123},
		{in: "#45", wantNum: 45},
		{in: " 7 ", wantNum: 7},
		{in: "https://github.com/acme/widgets/pull/99", wantRepo: "acme/widgets", wantNum: 99},
		{in: "https://github.com/acme/widgets/pull/99/files", wantRepo: "acme/widgets", wantNum: 99},
		{in: "0", wantErr: true},
		{in: "-3", wantErr: true},
		{in: "abc", wantErr: true},
		{in: "https://github.com/acme/widgets/issues/99", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			repo, num, err := parsePRRef(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if repo != tt.wantRepo || num != tt.wantNum {
				t.Errorf("got (%q, %d), want (%q, %d)", repo, num, tt.wantRepo, tt.wantNum)
			}
		})
	}
}

func TestCountChecks(t *testing.T) {
	got := countChecks([]check{
		{"build", "pass"}, {"lint", "fail"}, {"e2e", "pending"}, {"docs", "skipping"},
		{"deploy", "cancel"}, {"unit", "fail"}, {"new-kind", "something-new"},
	})
	want := checkCounts{cancelled: 1, failing: 2, passed: 1, skipped: 1, pending: 2, failingNames: []string{"lint", "deploy (cancelled)", "unit"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestCancelledCountsAsFailed(t *testing.T) {
	if !countChecks([]check{{"build", "pass"}, {"deploy", "cancel"}}).failed() {
		t.Error("a cancelled check must count as failed")
	}
	if countChecks([]check{{"build", "pass"}, {"docs", "skipping"}}).failed() {
		t.Error("passed and skipped checks must not count as failed")
	}
}

func TestRollupResult(t *testing.T) {
	items := []rollupItem{
		{Name: "build", Conclusion: "SUCCESS"},
		{Context: "ci/engineer-approval", State: "PENDING"},
		{Name: "engineer-approval-run", Status: "IN_PROGRESS"},
	}
	tests := map[string]string{
		"engineer-approval": "PENDING", // first match wins, status context uses State
		"build":             "SUCCESS",
		"approval-run":      "IN_PROGRESS",
		"missing":           "",
	}
	for substr, want := range tests {
		if got := rollupResult(items, substr); got != want {
			t.Errorf("rollupResult(%q) = %q, want %q", substr, got, want)
		}
	}
}

func TestResolveRepo(t *testing.T) {
	cfg := Config{Repo: "cfg/repo", Path: "/x/config.yaml"}
	tests := []struct {
		name, flag, env string
		cfg             Config
		want, wantErrIn string
	}{
		{name: "config", cfg: cfg, want: "cfg/repo"},
		{name: "env beats config", env: "env/repo", cfg: cfg, want: "env/repo"},
		{name: "flag beats env", flag: "flag/repo", env: "env/repo", cfg: cfg, want: "flag/repo"},
		{name: "none set", cfg: Config{Path: "/x/config.yaml"}, wantErrIn: "set github_repo in /x/config.yaml"},
		{name: "URL is refused", cfg: Config{Repo: "https://github.com/a/b"}, wantErrIn: "not OWNER/NAME"},
		{name: "no slash", flag: "hello-world", cfg: cfg, wantErrIn: "not OWNER/NAME"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FOX_REPO", tt.env)
			got, err := ResolveRepo(tt.flag, tt.cfg)
			if tt.wantErrIn != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrIn) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErrIn)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestApprovalCheck(t *testing.T) {
	cfg := Config{ApprovalCheck: "from-config"}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"config when flag not given", nil, "from-config"},
		{"flag wins", []string{"--approval-check", "from-flag"}, "from-flag"},
		{"empty flag blanks the column", []string{"--approval-check="}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := flag.NewFlagSet("t", flag.ContinueOnError)
			v := fs.String("approval-check", "", "")
			if err := fs.Parse(tc.args); err != nil {
				t.Fatal(err)
			}
			if got := approvalCheck(fs, *v, cfg); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
