package main

import (
	"context"
	"flag"
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/abumq/fox/internal/cli"
)

// version overrides the version read from the build info, for builds made
// outside git: go build -ldflags "-X main.version=v1.2.3".
var version string

// buildVersion returns the version and commit this binary was built from.
// Go stamps them from git: a tag such as v1.2.3 for a tagged commit,
// otherwise a pseudo-version such as v0.0.0-20261219083813-8a802c5cb98b,
// with +dirty when the checkout had uncommitted changes.
func buildVersion() (v, commit string) {
	v = version
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return orDev(v), ""
	}
	if v == "" && bi.Main.Version != "(devel)" {
		v = bi.Main.Version
	}
	for _, s := range bi.Settings {
		if s.Key == "vcs.revision" {
			commit = s.Value[:min(len(s.Value), 12)]
		}
	}
	return orDev(v), commit
}

func orDev(v string) string {
	if v == "" {
		return "dev"
	}
	return v
}

// versionLine is the one line `fox version` prints.
func versionLine() string {
	v, commit := buildVersion()
	var extra []string
	if commit != "" && !strings.Contains(v, commit) {
		extra = append(extra, "commit "+commit)
	}
	extra = append(extra, runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH)
	return fmt.Sprintf("fox %s (%s)", v, strings.Join(extra, ", "))
}

func runVersion(_ context.Context, fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return cli.ErrUsage
	}
	fmt.Println(versionLine())
	return nil
}
