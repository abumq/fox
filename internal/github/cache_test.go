package github

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPassCacheRoundTrip(t *testing.T) {
	c := &passCache{filepath.Join(t.TempDir(), "sub", "cache.json")}

	m, err := c.load()
	if err != nil || len(m) != 0 {
		t.Fatalf("missing file: got %v, %v; want empty, nil", m, err)
	}

	err = c.update(func(m map[string]passEntry) bool {
		m["a/b#1"] = passEntry{PassedAt: time.Now(), Passed: 12}
		m["a/b#2"] = passEntry{PassedAt: time.Now().Add(-passCacheMaxAge - time.Hour)} // expired
		return true
	})
	if err != nil {
		t.Fatal(err)
	}

	m, err = c.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 1 || m["a/b#1"].Passed != 12 {
		t.Errorf("got %+v, want only a/b#1 with 12 passed", m)
	}
}

func TestPassCacheUpdateWithoutChangeDoesNotWrite(t *testing.T) {
	c := &passCache{filepath.Join(t.TempDir(), "cache.json")}
	if err := c.update(func(map[string]passEntry) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.path); !os.IsNotExist(err) {
		t.Errorf("file was written: %v", err)
	}
}

func TestPassCacheCorruptFile(t *testing.T) {
	c := &passCache{filepath.Join(t.TempDir(), "cache.json")}
	if err := os.WriteFile(c.path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.load(); err == nil {
		t.Error("want an error for a corrupt file")
	}
}

func TestCheckedAt(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.Local)
	if got := checkedAt(now.Add(-time.Hour), now); got != "14:00:00" {
		t.Errorf("today = %q, want time only", got)
	}
	if got := checkedAt(now.AddDate(0, 0, -2), now); got != "Dec 7 15:00" {
		t.Errorf("older = %q, want date and time", got)
	}
}

func TestCheckOrderPutsUncachedFirst(t *testing.T) {
	prs := []*watchedPR{
		{number: 1, cached: true}, {number: 2}, {number: 3, cached: true}, {number: 4},
	}
	var got []int
	for _, pr := range checkOrder(prs) {
		got = append(got, pr.number)
	}
	want := []int{2, 4, 1, 3}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestApplyCacheIgnoresCancelledEntries(t *testing.T) {
	c := &passCache{filepath.Join(t.TempDir(), "cache.json")}
	if err := c.update(func(m map[string]passEntry) bool {
		m[passKey("a/b", 1)] = passEntry{PassedAt: time.Now(), Passed: 5, Cancelled: 1}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	pr := &watchedPR{repo: "a/b", number: 1}
	(&poller{prs: []*watchedPR{pr}, cache: c}).applyCache()
	if pr.passed || pr.cached {
		t.Error("a cached PR with a cancelled check must not be shown as passed")
	}
}

func TestApplyCacheMarksCachedPRs(t *testing.T) {
	c := &passCache{filepath.Join(t.TempDir(), "cache.json")}
	if err := c.update(func(m map[string]passEntry) bool {
		m[passKey("a/b", 1)] = passEntry{PassedAt: time.Now(), Passed: 5, Skipped: 2}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	cached, fresh := &watchedPR{repo: "a/b", number: 1}, &watchedPR{repo: "a/b", number: 2}
	p := &poller{prs: []*watchedPR{cached, fresh}, cache: c}
	p.applyCache()

	if !cached.cached || !cached.passed || !cached.needsCheck() || cached.counts.passed != 5 {
		t.Errorf("cached PR = %+v, want passed, cached, still needing a check", cached)
	}
	if cached.note != "from cache" || cached.checked == "" || cached.checked == "-" {
		t.Errorf("cached PR note/checked = %q/%q, want \"from cache\" and the cached time", cached.note, cached.checked)
	}
	if fresh.cached || fresh.passed {
		t.Errorf("fresh PR = %+v, want untouched", fresh)
	}
}
