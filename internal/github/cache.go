package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// passCacheMaxAge drops entries for PRs that are long merged or abandoned.
const passCacheMaxAge = 30 * 24 * time.Hour

// passEntry records a PR whose checks had all passed.
type passEntry struct {
	PassedAt  time.Time `json:"passedAt"`
	Passed    int       `json:"passed"`
	Skipped   int       `json:"skipped"`
	Cancelled int       `json:"cancelled"`
	Approval  string    `json:"approval,omitempty"`  // bucket of the approval check
	Approvers []string  `json:"approvers,omitempty"` // who approved, when it passed
}

// passCache is a JSON file of passed PRs, keyed by "owner/repo#123". It is a
// hint, not the truth: prchecks re-checks every cached PR once per run.
type passCache struct {
	path string
}

func defaultPassCache() (*passCache, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	return &passCache{filepath.Join(dir, "fox", "prchecks-passed.json")}, nil
}

func passKey(repo string, number int) string {
	return fmt.Sprintf("%s#%d", repo, number)
}

// load returns the entries younger than passCacheMaxAge. A missing file is
// an empty cache; an unreadable one is an error.
func (c *passCache) load() (map[string]passEntry, error) {
	m := map[string]passEntry{}
	data, err := os.ReadFile(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("reading %s: %w", c.path, err)
	}
	maps.DeleteFunc(m, func(_ string, e passEntry) bool { return time.Since(e.PassedAt) > passCacheMaxAge })
	return m, nil
}

// update re-reads the file, so that runs in other terminals are not
// overwritten, applies f and writes the result if f reports a change.
func (c *passCache) update(f func(m map[string]passEntry) (changed bool)) error {
	m, err := c.load()
	if err != nil {
		return err
	}
	if !f(m) {
		return nil
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	// Write to a temp file and rename it so a reader never sees half a file.
	tmp, err := os.CreateTemp(filepath.Dir(c.path), ".prchecks-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), c.path)
}
