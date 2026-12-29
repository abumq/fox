package notify

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/abumq/fox/internal/cli"
)

const limit = 40_000

func TestReadMessage(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		stdin     string
		want      string
		wantUsage bool
		wantErr   bool
	}{
		{name: "args joined", args: []string{"build", "is", "green"}, want: "build is green"},
		{name: "stdin when no args", stdin: "line 1\nline 2\n", want: "line 1\nline 2"},
		{name: "stdin with dash", args: []string{"-"}, stdin: "from stdin", want: "from stdin"},
		{name: "args ignore stdin", args: []string{"hi"}, stdin: "ignored", want: "hi"},
		{name: "empty", stdin: "  \n", wantUsage: true},
		{name: "too long", stdin: strings.Repeat("x", limit+1), wantErr: true},
		{name: "at the limit", stdin: strings.Repeat("x", limit), want: strings.Repeat("x", limit)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ReadMessage(tt.args, strings.NewReader(tt.stdin), limit, "Slack")
			switch {
			case tt.wantUsage:
				if !errors.Is(err, cli.ErrUsage) {
					t.Errorf("err = %v, want a usage error", err)
				}
			case tt.wantErr:
				if err == nil {
					t.Error("want an error")
				}
			case err != nil || got != tt.want:
				t.Errorf("got %.40q, %v; want %.40q", got, err, tt.want)
			}
		})
	}
}

func TestReadMessageNamesTheServiceLimit(t *testing.T) {
	_, err := ReadMessage(nil, strings.NewReader(strings.Repeat("x", 2001)), 2000, "Discord")
	if err == nil || !strings.Contains(err.Error(), "Discord's limit of 2000") {
		t.Errorf("err = %v", err)
	}
}

func TestMaskToken(t *testing.T) {
	if got := MaskToken("xoxb-1234567890-abcd"); got != "xoxb-…abcd" {
		t.Errorf("got %q", got)
	}
	if got := MaskToken("short"); got != "*****" {
		t.Errorf("got %q", got)
	}
}

func TestReadTokenFile(t *testing.T) {
	tests := []struct {
		name      string
		content   string // "" leaves the file out
		mode      os.FileMode
		want      string
		wantErrIn string
	}{
		{name: "token", content: "xoxb-from-file\n", mode: 0o600, want: "xoxb-from-file"},
		{name: "readable by others", content: "xoxb-from-file", mode: 0o644, wantErrIn: "chmod 600"},
		{name: "missing", wantErrIn: "no such file"},
		{name: "empty", content: "\n", mode: 0o600, wantErrIn: "is empty"},
		{name: "KEY=value", content: "export SLACK_BOT_TOKEN=xoxb-from-file\n", mode: 0o600, wantErrIn: "only the token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && tt.mode&0o077 != 0 {
				t.Skip("Windows has no Unix file modes")
			}
			path := filepath.Join(t.TempDir(), "token")
			if tt.content != "" {
				if err := os.WriteFile(path, []byte(tt.content), tt.mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, tt.mode); err != nil {
					t.Fatal(err)
				}
			}
			got, err := ReadTokenFile(path)
			if tt.wantErrIn != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrIn) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErrIn)
				}
				if strings.Contains(err.Error(), "xoxb-") {
					t.Errorf("error leaks the token: %v", err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestReadMessageDoesNotWaitOnATerminal(t *testing.T) {
	// Like a terminal, /dev/zero is a character device. Reading it would
	// give a "longer than" error in place of the usage error.
	f, err := os.Open("/dev/zero")
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	if _, err := ReadMessage(nil, f, limit, "Slack"); !errors.Is(err, cli.ErrUsage) {
		t.Errorf("no args: err = %v, want a usage error", err)
	}
	// "-" asks for stdin, whatever it is.
	if _, err := ReadMessage([]string{"-"}, f, limit, "Slack"); err == nil || errors.Is(err, cli.ErrUsage) {
		t.Errorf("-: err = %v, want stdin to be read", err)
	}
}
