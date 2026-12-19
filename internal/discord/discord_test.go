package discord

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
func fakeDiscord(t *testing.T, d Destination, replies map[string]string) (*Client, *[]discordCall) {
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
	n := New("discord-secret-token", d)
	n.baseURL = srv.URL + "/api/"
	return n, &calls
}

func TestDiscordSendToUserOpensDM(t *testing.T) {
	n, calls := fakeDiscord(t, Destination{UserID: "111111111111111111"}, map[string]string{
		"POST users/@me/channels":                   `{"id":"222222222222222222"}`,
		"POST channels/222222222222222222/messages": `{"id":"3"}`,
	})
	if err := n.Send(context.Background(), "hello @everyone"); err != nil {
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
	n, calls := fakeDiscord(t, Destination{ChannelID: "444444444444444444"}, map[string]string{
		"POST channels/444444444444444444/messages": `{"id":"5"}`,
	})
	if err := n.Send(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Errorf("a channel needs no DM: calls = %+v", *calls)
	}
}

func TestDiscordErrorReply(t *testing.T) {
	n, _ := fakeDiscord(t, Destination{ChannelID: "444444444444444444"}, nil)
	err := n.Send(context.Background(), "hi")
	if err == nil || !strings.Contains(err.Error(), "Unknown Channel") {
		t.Fatalf("err = %v, want Unknown Channel", err)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error leaks the token: %v", err)
	}
}

func TestDiscordWhoami(t *testing.T) {
	n, calls := fakeDiscord(t, Destination{UserID: "111111111111111111"}, map[string]string{
		"GET users/@me": `{"id":"9","username":"fox_bot"}`,
	})
	bot, err := n.WhoAmI(context.Background())
	if err != nil || bot != "fox_bot" {
		t.Errorf("got %q, %v", bot, err)
	}
	if len(*calls) != 1 || (*calls)[0].method != http.MethodGet {
		t.Errorf("calls = %+v", *calls)
	}
}

func TestDiscordLink(t *testing.T) {
	got := New("t", Destination{UserID: "111111111111111111"}).Link("https://github.com/a/b/pull/1", "a/b#1")
	if want := "[a/b#1](<https://github.com/a/b/pull/1>)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPick(t *testing.T) {
	const id = "111111111111111111"
	tests := []struct {
		name      string
		d         Destination
		wantErrIn string
	}{
		{name: "user", d: Destination{UserID: id}},
		{name: "channel", d: Destination{ChannelID: id}},
		{name: "neither", d: Destination{}, wantErrIn: "needs user_id (a DM) or channel_id"},
		{name: "both", d: Destination{UserID: id, ChannelID: id}, wantErrIn: "keep one"},
		{name: "user not an ID", d: Destination{UserID: "@majid"}, wantErrIn: "user_id \"@majid\" is not a Discord ID"},
		{name: "channel not an ID", d: Destination{ChannelID: "#general"}, wantErrIn: "channel_id \"#general\" is not a Discord ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{Destinations: map[string]Destination{"d": tt.d}}
			name, _, err := cfg.Pick("")
			switch {
			case tt.wantErrIn == "" && (err != nil || name != "d"):
				t.Errorf("got %q, %v", name, err)
			case tt.wantErrIn != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErrIn)):
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErrIn)
			}
		})
	}
	cfg := Config{Destinations: map[string]Destination{"a": {UserID: id}, "b": {UserID: id}}}
	if _, _, err := cfg.Pick(""); err == nil || !strings.Contains(err.Error(), "no default Discord destination: set discord.default") {
		t.Errorf("err = %v", err)
	}
}

func TestNotifier(t *testing.T) {
	token := filepath.Join(t.TempDir(), "tok")
	if err := os.WriteFile(token, []byte("discord-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Enabled: true, Destinations: map[string]Destination{
		"home": {ChannelID: "444444444444444444", TokenSource: token},
	}}
	n, err := cfg.Notifier("")
	if err != nil || n == nil {
		t.Fatalf("got %v, %v", n, err)
	}
	if n.token != "discord-token" || n.Where() != "home (channel 444444444444444444)" {
		t.Errorf("token %q, where %q", n.token, n.Where())
	}
	cfg.Enabled = false
	if n, err := cfg.Notifier(""); n != nil || err != nil {
		t.Errorf("off: got %v, %v", n, err)
	}
}

func TestDiscordIDRe(t *testing.T) {
	for id, want := range map[string]bool{
		"111111111111111111": true, "1234567890123456789": true,
		"#general": false, "@majid": false, "12345": false, "U0123456789": false, "": false,
	} {
		if got := IDRe.MatchString(id); got != want {
			t.Errorf("%q: got %v, want %v", id, got, want)
		}
	}
}
