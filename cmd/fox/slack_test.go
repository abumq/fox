package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeSlack answers Web API calls and records the last request.
func fakeSlack(t *testing.T, reply string) (*slackNotifier, *map[string]any, *http.Request) {
	t.Helper()
	var body map[string]any
	var last http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last = *r
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("bad request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	n := newSlack("xoxb-secret-token", "U09TEST")
	n.baseURL = srv.URL + "/api/"
	return n, &body, &last
}

func TestSlackSend(t *testing.T) {
	n, body, req := fakeSlack(t, `{"ok":true}`)
	if err := n.send(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	if req.URL.Path != "/api/chat.postMessage" {
		t.Errorf("path = %s", req.URL.Path)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer xoxb-secret-token" {
		t.Errorf("Authorization = %q", got)
	}
	if (*body)["channel"] != "U09TEST" || (*body)["text"] != "hello" {
		t.Errorf("body = %v", *body)
	}
}

func TestSlackErrorReply(t *testing.T) {
	n, _, _ := fakeSlack(t, `{"ok":false,"error":"channel_not_found"}`)
	err := n.send(context.Background(), "hello")
	if err == nil || !strings.Contains(err.Error(), "channel_not_found") {
		t.Fatalf("err = %v, want channel_not_found", err)
	}
	if strings.Contains(err.Error(), "xoxb-") {
		t.Errorf("error leaks the token: %v", err)
	}
}

func TestSlackWhoami(t *testing.T) {
	n, _, req := fakeSlack(t, `{"ok":true,"team":"Acme","user":"fox_bot"}`)
	team, bot, err := n.whoami(context.Background())
	if err != nil || team != "Acme" || bot != "fox_bot" {
		t.Errorf("got %q, %q, %v", team, bot, err)
	}
	if req.URL.Path != "/api/auth.test" {
		t.Errorf("path = %s", req.URL.Path)
	}
}

func TestAllPassedMessage(t *testing.T) {
	got := allPassedMessage([]*watchedPR{{repo: "a/b", number: 1}, {repo: "a/b", number: 22}}, slackLink)
	want := "✅ All 2 PRs passed their checks:\n• <https://github.com/a/b/pull/1|a/b#1>\n• <https://github.com/a/b/pull/22|a/b#22>"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
