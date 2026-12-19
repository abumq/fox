package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type discordCall struct {
	method, path, auth string
	body               map[string]any
}

// fakeDiscord answers REST calls from replies, keyed by "METHOD path", and
// records every call.
func fakeDiscord(t *testing.T, d discordDestination, replies map[string]string) (*discordNotifier, *[]discordCall) {
	t.Helper()
	var calls []discordCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := discordCall{method: r.Method, path: strings.TrimPrefix(r.URL.Path, "/api/"), auth: r.Header.Get("Authorization")}
		if r.Body != nil && r.ContentLength > 0 {
			if err := json.NewDecoder(r.Body).Decode(&c.body); err != nil {
				t.Errorf("bad request body: %v", err)
			}
		}
		calls = append(calls, c)
		reply, ok := replies[c.method+" "+c.path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			reply = `{"message":"Unknown Channel","code":10003}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	n := newDiscord("discord-secret-token", d)
	n.baseURL = srv.URL + "/api/"
	return n, &calls
}

func TestDiscordSendToUserOpensDM(t *testing.T) {
	n, calls := fakeDiscord(t, discordDestination{UserID: "111111111111111111"}, map[string]string{
		"POST users/@me/channels":                   `{"id":"222222222222222222"}`,
		"POST channels/222222222222222222/messages": `{"id":"3"}`,
	})
	if err := n.send(context.Background(), "hello @everyone"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %+v", *calls)
	}
	dm, msg := (*calls)[0], (*calls)[1]
	if dm.body["recipient_id"] != "111111111111111111" {
		t.Errorf("DM body = %v", dm.body)
	}
	if msg.auth != "Bot discord-secret-token" {
		t.Errorf("Authorization = %q", msg.auth)
	}
	if msg.body["content"] != "hello @everyone" {
		t.Errorf("content = %v", msg.body["content"])
	}
	if am, _ := msg.body["allowed_mentions"].(map[string]any); am == nil || len(am["parse"].([]any)) != 0 {
		t.Errorf("allowed_mentions = %v, want no pings", msg.body["allowed_mentions"])
	}
}

func TestDiscordSendToChannel(t *testing.T) {
	n, calls := fakeDiscord(t, discordDestination{ChannelID: "444444444444444444"}, map[string]string{
		"POST channels/444444444444444444/messages": `{"id":"5"}`,
	})
	if err := n.send(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Errorf("a channel needs no DM: calls = %+v", *calls)
	}
}

func TestDiscordErrorReply(t *testing.T) {
	n, _ := fakeDiscord(t, discordDestination{ChannelID: "444444444444444444"}, nil)
	err := n.send(context.Background(), "hi")
	if err == nil || !strings.Contains(err.Error(), "Unknown Channel") {
		t.Fatalf("err = %v, want Unknown Channel", err)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error leaks the token: %v", err)
	}
}

func TestDiscordWhoami(t *testing.T) {
	n, calls := fakeDiscord(t, discordDestination{UserID: "111111111111111111"}, map[string]string{
		"GET users/@me": `{"id":"9","username":"fox_bot"}`,
	})
	bot, err := n.whoami(context.Background())
	if err != nil || bot != "fox_bot" {
		t.Errorf("got %q, %v", bot, err)
	}
	if len(*calls) != 1 || (*calls)[0].method != http.MethodGet {
		t.Errorf("calls = %+v", *calls)
	}
}

func TestAllPassedMessageDiscord(t *testing.T) {
	got := allPassedMessage([]*watchedPR{{repo: "a/b", number: 1}}, discordLink)
	want := "✅ All 1 PRs passed their checks:\n• [a/b#1](<https://github.com/a/b/pull/1>)"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestDiscordDestination(t *testing.T) {
	const id = "111111111111111111"
	tests := []struct {
		name      string
		d         discordDestination
		wantErrIn string
	}{
		{name: "user", d: discordDestination{UserID: id}},
		{name: "channel", d: discordDestination{ChannelID: id}},
		{name: "neither", d: discordDestination{}, wantErrIn: "needs user_id (a DM) or channel_id"},
		{name: "both", d: discordDestination{UserID: id, ChannelID: id}, wantErrIn: "keep one"},
		{name: "user not an ID", d: discordDestination{UserID: "@majid"}, wantErrIn: "user_id \"@majid\" is not a Discord ID"},
		{name: "channel not an ID", d: discordDestination{ChannelID: "#general"}, wantErrIn: "channel_id \"#general\" is not a Discord ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config{Discord: discordConfig{Destinations: map[string]discordDestination{"d": tt.d}}}
			name, _, err := cfg.discordDestination("")
			switch {
			case tt.wantErrIn == "" && (err != nil || name != "d"):
				t.Errorf("got %q, %v", name, err)
			case tt.wantErrIn != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErrIn)):
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErrIn)
			}
		})
	}
	cfg := &config{Discord: discordConfig{Destinations: map[string]discordDestination{"a": {UserID: id}, "b": {UserID: id}}}}
	if _, _, err := cfg.discordDestination(""); err == nil || !strings.Contains(err.Error(), "no default Discord destination: set discord.default") {
		t.Errorf("err = %v", err)
	}
}

func TestNewDiscordNotifier(t *testing.T) {
	path := writeConfig(t, "discord:\n  enabled: true\n  destinations:\n    home:\n      channel_id: \"444444444444444444\"\n      token_source: tok\n", 0o600)
	writeToken(t, path, "tok", "discord-token")
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	n, err := cfg.newDiscordNotifier("")
	if err != nil || n == nil {
		t.Fatalf("got %v, %v", n, err)
	}
	if n.token != "discord-token" || n.where() != "home (channel 444444444444444444)" {
		t.Errorf("token %q, where %q", n.token, n.where())
	}
	cfg.Discord.Enabled = false
	if n, err := cfg.newDiscordNotifier(""); n != nil || err != nil {
		t.Errorf("off: got %v, %v", n, err)
	}
}

func TestDiscordIDRe(t *testing.T) {
	for id, want := range map[string]bool{
		"111111111111111111": true, "1234567890123456789": true,
		"#general": false, "@majid": false, "12345": false, "U0123456789": false, "": false,
	} {
		if got := discordIDRe.MatchString(id); got != want {
			t.Errorf("%q: got %v, want %v", id, got, want)
		}
	}
}

// writeToken writes a token file, mode 600, next to the config file.
func writeToken(t *testing.T, configPath, name, token string) {
	t.Helper()
	p := filepath.Join(filepath.Dir(configPath), name)
	if err := os.WriteFile(p, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
}
