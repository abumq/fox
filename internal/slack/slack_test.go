package slack

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeSlack answers Web API calls and records the last request.
func fakeSlack(t *testing.T, reply string) (*Client, *map[string]any, *http.Request) {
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
	n := New("xoxb-secret-token", "U09TEST")
	n.baseURL = srv.URL + "/api/"
	return n, &body, &last
}

func TestSlackSend(t *testing.T) {
	n, body, req := fakeSlack(t, `{"ok":true}`)
	if err := n.Send(context.Background(), "hello"); err != nil {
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
	err := n.Send(context.Background(), "hello")
	if err == nil || !strings.Contains(err.Error(), "channel_not_found") {
		t.Fatalf("err = %v, want channel_not_found", err)
	}
	if strings.Contains(err.Error(), "xoxb-") {
		t.Errorf("error leaks the token: %v", err)
	}
}

func TestSlackWhoami(t *testing.T) {
	n, _, req := fakeSlack(t, `{"ok":true,"team":"Acme","user":"fox_bot"}`)
	team, bot, err := n.WhoAmI(context.Background())
	if err != nil || team != "Acme" || bot != "fox_bot" {
		t.Errorf("got %q, %q, %v", team, bot, err)
	}
	if req.URL.Path != "/api/auth.test" {
		t.Errorf("path = %s", req.URL.Path)
	}
}

func TestSlackLink(t *testing.T) {
	if got := New("t", "U1").Link("https://x/1", "a/b#1"); got != "<https://x/1|a/b#1>" {
		t.Errorf("got %q", got)
	}
}
