package slack

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/abumq/fox/internal/cli"
)

const (
	testUser    = "U09TEST"
	testChannel = "D09TEST"
	testTS      = "1800000000.000100"
	inTimeTS    = "1800000001.000000"
)

// askSlack is a fake Slack with Socket Mode. onAsk runs after a question is
// posted and returns the payloads to send.
type askSlack struct {
	t        *testing.T
	srv      *httptest.Server
	appID    string // of the bot's messages
	noSocket bool   // refuse connections
	drop     bool   // drop the first connection once the question is posted
	onAsk    func(id string) []any

	mu       sync.Mutex
	posts    []map[string]any
	updates  []map[string]any
	notes    []map[string]any // chat.postEphemeral
	acks     []string
	auth     map[string]string // API method -> Authorization header
	conns    int
	asked    chan struct{} // closed when the question is posted
	askedID  string
	sentOnce bool
}

func newAskSlack(t *testing.T, onAsk func(id string) []any) *askSlack {
	f := &askSlack{t: t, appID: "A1", onAsk: onAsk, auth: map[string]string{}, asked: make(chan struct{})}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *askSlack) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/ws" {
		f.socket(w, r)
		return
	}
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	defer f.mu.Unlock()
	method := strings.TrimPrefix(r.URL.Path, "/api/")
	f.auth[method] = r.Header.Get("Authorization")
	switch method {
	case "apps.connections.open":
		fmt.Fprintf(w, `{"ok":true,"url":"ws%s/ws?ticket=SECRET-TICKET"}`, strings.TrimPrefix(f.srv.URL, "http"))
	case "chat.postMessage":
		f.posts = append(f.posts, body)
		if len(f.posts) == 1 {
			f.askedID = questionID(body)
			close(f.asked)
		}
		fmt.Fprintf(w, `{"ok":true,"channel":%q,"ts":%q,"message":{"app_id":%q}}`, testChannel, testTS, f.appID)
	case "chat.update":
		f.updates = append(f.updates, body)
		fmt.Fprint(w, `{"ok":true}`)
	case "chat.postEphemeral":
		f.notes = append(f.notes, body)
		fmt.Fprint(w, `{"ok":true}`)
	default:
		f.t.Errorf("unexpected method %s", method)
	}
}

// questionID finds the random ID in the action_id of the None button.
func questionID(body map[string]any) string {
	data, _ := json.Marshal(body["blocks"])
	before, _, _ := strings.Cut(string(data), `:none"`)
	return before[strings.LastIndex(before, `"`)+1:]
}

func (f *askSlack) socket(w http.ResponseWriter, r *http.Request) {
	if f.noSocket {
		http.Error(w, "no", http.StatusForbidden)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	f.mu.Lock()
	f.conns++
	n := f.conns
	f.mu.Unlock()
	ctx := r.Context()
	send := func(v any) {
		data, _ := json.Marshal(v)
		c.Write(ctx, websocket.MessageText, data)
	}
	send(map[string]any{"type": "hello", "num_connections": 1, "connection_info": map[string]any{"app_id": "A1"}})
	go func() {
		select {
		case <-f.asked:
		case <-ctx.Done():
			return
		}
		if f.drop && n == 1 {
			send(map[string]any{"type": "disconnect", "reason": "refresh_requested"})
			return
		}
		f.mu.Lock()
		id, again := f.askedID, f.sentOnce
		f.sentOnce = true
		f.mu.Unlock()
		if f.onAsk == nil || again {
			return
		}
		for i, p := range f.onAsk(id) {
			env := map[string]any{"type": "interactive", "envelope_id": fmt.Sprint("e", i), "payload": p}
			if m, ok := p.(map[string]any); ok && m["envelope_type"] != nil {
				env["type"] = m["envelope_type"]
			}
			send(env)
		}
	}()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		var ack struct {
			EnvelopeID string `json:"envelope_id"`
		}
		json.Unmarshal(data, &ack)
		f.mu.Lock()
		f.acks = append(f.acks, ack.EnvelopeID)
		f.mu.Unlock()
	}
}

func (f *askSlack) asker(lockPath string) *asker {
	bot, app := New("xoxb-bot", testUser), New("xapp-app", "")
	bot.baseURL, app.baseURL = f.srv.URL+"/api/", f.srv.URL+"/api/"
	return &asker{
		bot:      bot,
		userIDs:  []string{testUser},
		socket:   &socket{api: app, checkURL: func(string) error { return nil }},
		lockPath: lockPath,
		host:     "testhost",
		warn:     f.t.Logf,
	}
}

func (f *askSlack) ask(q *question, timeout time.Duration) ([]string, error) {
	return f.asker(filepath.Join(f.t.TempDir(), "ask.lock")).ask(context.Background(), q, timeout)
}

// clickOn is a valid click by the right user; edit changes it.
func clickOn(actionID string, edit func(m map[string]any)) map[string]any {
	m := map[string]any{
		"type":      "block_actions",
		"user":      map[string]any{"id": testUser},
		"container": map[string]any{"type": "message", "message_ts": testTS, "channel_id": testChannel},
		"actions":   []any{map[string]any{"type": "button", "action_id": actionID, "action_ts": inTimeTS, "value": "INJECTED"}},
	}
	if edit != nil {
		edit(m)
	}
	return m
}

func ticked(id string, values ...string) func(map[string]any) {
	return func(m map[string]any) {
		opts := []any{}
		for _, v := range values {
			opts = append(opts, map[string]any{"value": v, "text": map[string]any{"text": "INJECTED"}})
		}
		m["state"] = map[string]any{"values": map[string]any{id + ":boxes": map[string]any{
			id + ":boxes": map[string]any{"type": "checkboxes", "selected_options": opts}}}}
	}
}

func mustQuestion(t *testing.T, multi bool, choices ...string) *question {
	t.Helper()
	q, err := newQuestion("Where <@U1>?", choices, multi, false)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func exitCode(err error) int {
	if e, ok := errors.AsType[cli.ExitError](err); ok {
		return e.Code
	}
	return -1
}

func TestAskSingleChoice(t *testing.T) {
	f := newAskSlack(t, func(id string) []any { return []any{clickOn(id+":choice:1", nil)} })
	got, err := f.ask(mustQuestion(t, false, "Staging", "Prod"), 10*time.Second)
	if err != nil || !slices.Equal(got, []string{"Prod"}) {
		t.Fatalf("got %q, %v", got, err)
	}
	if f.auth["chat.postMessage"] != "Bearer xoxb-bot" || f.auth["apps.connections.open"] != "Bearer xapp-app" {
		t.Errorf("tokens used: %v", f.auth)
	}
	post, _ := json.Marshal(f.posts[0])
	if strings.Contains(string(post), `"mrkdwn"}`) || f.posts[0]["text"] != "Where &lt;@U1&gt;?" || f.posts[0]["channel"] != testUser {
		t.Errorf("post = %s", post)
	}
	if !strings.Contains(string(post), "None of these") || !strings.Contains(string(post), "testhost") {
		t.Errorf("post lacks the None button or the machine: %s", post)
	}
	if len(f.updates) != 1 {
		t.Fatalf("updates = %v", f.updates)
	}
	update, _ := json.Marshal(f.updates[0])
	if strings.Contains(string(update), "button") || !strings.Contains(string(update), "You chose: Prod") ||
		f.updates[0]["channel"] != testChannel || f.updates[0]["ts"] != testTS {
		t.Errorf("update = %s", update)
	}
}

func TestAskMulti(t *testing.T) {
	f := newAskSlack(t, func(id string) []any {
		return []any{
			// Ticking a box and an empty Submit are not answers.
			clickOn(id+":boxes", func(m map[string]any) { m["actions"].([]any)[0].(map[string]any)["type"] = "checkboxes" }),
			clickOn(id+":submit", ticked(id)),
			clickOn(id+":submit", ticked(id, "2", "0")),
		}
	})
	got, err := f.ask(mustQuestion(t, true, "#231", "#234", "#240"), 10*time.Second)
	if err != nil || !slices.Equal(got, []string{"#231", "#240"}) {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestAskNone(t *testing.T) {
	for _, multi := range []bool{false, true} {
		f := newAskSlack(t, func(id string) []any { return []any{clickOn(id+":none", ticked(id, "0"))} })
		got, err := f.ask(mustQuestion(t, multi, "Yes"), 10*time.Second)
		if len(got) != 0 || exitCode(err) != exitNone {
			t.Errorf("multi %v: got %q, %v", multi, got, err)
		}
	}
}

func TestAskTimesOut(t *testing.T) {
	f := newAskSlack(t, nil)
	got, err := f.ask(mustQuestion(t, false, "Yes"), 600*time.Millisecond)
	if len(got) != 0 || exitCode(err) != exitTimeout {
		t.Errorf("got %q, %v", got, err)
	}
	if len(f.updates) != 1 {
		t.Errorf("the buttons were not removed")
	}
}

func TestAskCancelled(t *testing.T) {
	f := newAskSlack(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-f.asked; time.Sleep(50 * time.Millisecond); cancel() }()
	_, err := f.asker(filepath.Join(t.TempDir(), "l")).ask(ctx, mustQuestion(t, false, "Yes"), 10*time.Second)
	if !errors.Is(err, context.Canceled) || len(f.updates) != 1 {
		t.Errorf("err = %v, %d updates", err, len(f.updates))
	}
}

// Nothing but the right user's click on this question may answer it, and
// every envelope is acknowledged.
func TestAskIgnoresForeignClicks(t *testing.T) {
	action := func(m map[string]any) map[string]any { return m["actions"].([]any)[0].(map[string]any) }
	f := newAskSlack(t, func(id string) []any {
		c := id + ":choice:0"
		return []any{
			clickOn(c, func(m map[string]any) { m["user"] = map[string]any{"id": "U0EVIL000"} }),
			clickOn(c, func(m map[string]any) { delete(m, "user") }),
			clickOn(c, func(m map[string]any) { m["container"].(map[string]any)["message_ts"] = "1800000000.000099" }),
			clickOn(c, func(m map[string]any) { m["container"].(map[string]any)["channel_id"] = "C0OTHER" }),
			clickOn(c, func(m map[string]any) { m["type"] = "view_submission" }),
			clickOn(c, func(m map[string]any) { m["actions"] = []any{} }),
			clickOn(c, func(m map[string]any) { action(m)["action_ts"] = "1800009999.0" }),
			clickOn(c, func(m map[string]any) { delete(action(m), "action_ts") }),
			clickOn(c, func(m map[string]any) { action(m)["action_ts"] = "NaN" }),
			clickOn("OLDQUESTION:choice:0", nil),
			clickOn(id+":choice:7", nil),
			clickOn(id+":choice:-1", nil),
			clickOn(c, func(m map[string]any) { m["envelope_type"] = "events_api" }),
			clickOn(c, func(m map[string]any) { m["envelope_type"] = "slash_commands" }),
			"just text",
		}
	})
	got, err := f.ask(mustQuestion(t, false, "Yes"), 1500*time.Millisecond)
	if len(got) != 0 || exitCode(err) != exitTimeout {
		t.Errorf("got %q, %v; want a timeout", got, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.notes) != 0 {
		t.Errorf("notes in a DM: %v", f.notes)
	}
	if len(f.acks) != 15 {
		t.Errorf("%d of 15 envelopes acknowledged", len(f.acks))
	}
}

func TestAskInChannel(t *testing.T) {
	const channel, other = "C0TEAM1", "U0OTHER1"
	by := func(user string) func(map[string]any) {
		return func(m map[string]any) { m["user"] = map[string]any{"id": user} }
	}
	run := func(t *testing.T, timeout time.Duration, onAsk func(id string) []any) (*askSlack, []string, error) {
		f := newAskSlack(t, onAsk)
		a := f.asker(filepath.Join(t.TempDir(), "ask.lock"))
		a.bot.channel = channel
		got, err := a.ask(context.Background(), mustQuestion(t, false, "Yes", "No"), timeout)
		return f, got, err
	}

	t.Run("the answerer", func(t *testing.T) {
		f, got, err := run(t, 10*time.Second, func(id string) []any {
			return []any{clickOn(id+":choice:0", by(other)), clickOn(id+":choice:1", nil)}
		})
		if err != nil || !slices.Equal(got, []string{"No"}) {
			t.Fatalf("got %q, %v", got, err)
		}
		if f.posts[0]["channel"] != channel {
			t.Errorf("posted to %v", f.posts[0]["channel"])
		}
		if post := fmt.Sprint(f.posts[0]["blocks"]); !strings.Contains(post, "Only <@"+testUser+"> can answer.") {
			t.Errorf("post does not say who can answer: %s", post)
		}
		if update := fmt.Sprint(f.updates[0]["blocks"]); !strings.Contains(update, "Answer: No") {
			t.Errorf("update = %s", update)
		}
	})

	t.Run("several answerers", func(t *testing.T) {
		const second = "U0SECOND1"
		f := newAskSlack(t, func(id string) []any {
			return []any{
				clickOn(id+":choice:1", by(other)),
				clickOn(id+":choice:0", by(second)),
				clickOn(id+":choice:1", nil), // too late: the first answer decides
			}
		})
		a := f.asker(filepath.Join(t.TempDir(), "ask.lock"))
		a.bot.channel, a.userIDs = channel, []string{testUser, second}
		got, err := a.ask(context.Background(), mustQuestion(t, false, "Yes", "No"), 10*time.Second)
		if err != nil || !slices.Equal(got, []string{"Yes"}) {
			t.Fatalf("got %q, %v", got, err)
		}
		if post := fmt.Sprint(f.posts[0]["blocks"]); !strings.Contains(post, "Only <@"+testUser+"> or <@"+second+"> can answer.") {
			t.Errorf("post = %s", post)
		}
		if update := fmt.Sprint(f.updates[0]["blocks"]); !strings.Contains(update, "Answered by <@"+second+">.") {
			t.Errorf("update = %s", update)
		}
	})

	t.Run("only others", func(t *testing.T) {
		f, got, err := run(t, 1500*time.Millisecond, func(id string) []any {
			return []any{
				clickOn(id+":choice:0", by(other)),
				clickOn(id+":none", by(other)),                  // told only once
				clickOn("OLDQUESTION:choice:0", by("U0OTHER2")), // not this question
				clickOn(id+":choice:0", by("<!channel>")),       // not a user ID
			}
		})
		if len(got) != 0 || exitCode(err) != exitTimeout {
			t.Errorf("got %q, %v; want a timeout", got, err)
		}
		if len(f.notes) != 1 || f.notes[0]["user"] != other || f.notes[0]["channel"] != testChannel ||
			!strings.Contains(fmt.Sprint(f.notes[0]["text"]), "only <@"+testUser+"> can answer") {
			t.Errorf("notes = %v, want one to %s", f.notes, other)
		}
	})
}

func TestAskMultiRefusesBadState(t *testing.T) {
	for name, edit := range map[string]func(id string) func(map[string]any){
		"no state":     func(string) func(map[string]any) { return nil },
		"other block":  func(string) func(map[string]any) { return ticked("OTHER", "0") },
		"out of range": func(id string) func(map[string]any) { return ticked(id, "0", "2") },
		"negative":     func(id string) func(map[string]any) { return ticked(id, "-1") },
		"twice":        func(id string) func(map[string]any) { return ticked(id, "1", "1") },
		"odd spelling": func(id string) func(map[string]any) { return ticked(id, "+1") },
		"not a number": func(id string) func(map[string]any) { return ticked(id, "INJECTED") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAskSlack(t, func(id string) []any { return []any{clickOn(id+":submit", edit(id))} })
			got, err := f.ask(mustQuestion(t, true, "a", "b"), 10*time.Second)
			if err == nil || len(got) != 0 || exitCode(err) != -1 {
				t.Fatalf("got %q, %v; want a plain error", got, err)
			}
			if strings.Contains(err.Error(), "INJECTED") {
				t.Errorf("the error repeats text from Slack: %v", err)
			}
		})
	}
}

func TestAskReconnects(t *testing.T) {
	f := newAskSlack(t, func(id string) []any { return []any{clickOn(id+":choice:0", nil)} })
	f.drop = true
	got, err := f.ask(mustQuestion(t, false, "Yes"), 15*time.Second)
	if err != nil || !slices.Equal(got, []string{"Yes"}) || f.conns != 2 {
		t.Errorf("got %q, %v after %d connections", got, err, f.conns)
	}
}

func TestAskOneQuestionAtATime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ask.lock")
	held, err := tryLock(path)
	if err != nil || held == nil {
		t.Fatal(held, err)
	}
	f := newAskSlack(t, func(id string) []any { return []any{clickOn(id+":choice:0", nil)} })
	_, err = f.asker(path).ask(context.Background(), mustQuestion(t, false, "Yes"), time.Second)
	if exitCode(err) != exitBusy || len(f.posts) != 0 {
		t.Errorf("err = %v, %d posts; want busy and nothing posted", err, len(f.posts))
	}
	held.Close()
	if got, err := f.asker(path).ask(context.Background(), mustQuestion(t, false, "Yes"), 10*time.Second); err != nil || len(got) != 1 {
		t.Errorf("after the lock is free: %q, %v", got, err)
	}
}

func TestAskRefusesTwoApps(t *testing.T) {
	f := newAskSlack(t, nil)
	f.appID = "A2"
	_, err := f.ask(mustQuestion(t, false, "Yes"), 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "different Slack apps") {
		t.Errorf("err = %v", err)
	}
}

func TestAskConnectErrorsHideTheTicket(t *testing.T) {
	f := newAskSlack(t, nil)
	f.noSocket = true
	_, err := f.ask(mustQuestion(t, false, "Yes"), 10*time.Second)
	if err == nil || strings.Contains(err.Error(), "SECRET-TICKET") || len(f.posts) != 0 {
		t.Errorf("err = %v, %d posts", err, len(f.posts))
	}
	_, _, err = websocket.Dial(context.Background(), "ws://127.0.0.1:1/?ticket=SECRET-TICKET", nil)
	if !strings.Contains(err.Error(), "SECRET-TICKET") {
		t.Fatalf("this test no longer proves anything: %v", err)
	}
	if got := dialError(err); strings.Contains(got.Error(), "SECRET-TICKET") {
		t.Errorf("dialError leaks the ticket: %v", got)
	}
}

func TestCheckSlackURL(t *testing.T) {
	for u, want := range map[string]bool{
		"wss://wss-primary.slack.com/link/?ticket=1": true,
		"wss://slack.com/link":                       true,
		"ws://wss-primary.slack.com/link":            false,
		"wss://evilslack.com/link":                   false,
		"wss://slack.com.evil.com/link":              false,
		"wss://slack.com@evil.com/link":              false,
		"wss://slack.com:8443/link":                  false,
		"":                                           false,
	} {
		if err := checkSlackURL(u); (err == nil) != want {
			t.Errorf("%q: %v, want ok = %v", u, err, want)
		}
	}
}

func TestNewQuestionRefuses(t *testing.T) {
	eleven := strings.Split("a b c d e f g h i j k", " ")
	for name, tt := range map[string]struct {
		text    string
		choices []string
	}{
		"no choices":        {"Q?", nil},
		"too many":          {"Q?", eleven},
		"empty question":    {" ", []string{"a"}},
		"long question":     {strings.Repeat("x", maxQuestion+1), []string{"a"}},
		"empty choice":      {"Q?", []string{""}},
		"long choice":       {"Q?", []string{strings.Repeat("x", maxChoice+1)}},
		"twice":             {"Q?", []string{"Yes", "yes"}},
		"fox's own button":  {"Q?", []string{"none of  THESE"}},
		"newline in choice": {"Q?", []string{"a\nb"}},
		"reordered text":    {"Q \u202e?", []string{"a"}},
		"zero-width space":  {"Q?", []string{"Prod\u200b", "Prod"}},
		"blank letter":      {"Q?", []string{"\u3164"}},
		"escape":            {"Q\x1b[2J?", []string{"a"}},
		"invalid UTF-8":     {"Q\xff", []string{"a"}},
	} {
		if _, err := newQuestion(tt.text, tt.choices, false, false); !errors.Is(err, cli.ErrUsage) {
			t.Errorf("%s: err = %v, want a usage error", name, err)
		}
	}
	if _, err := newQuestion("Où?\n\tdéployer ✔️", []string{"Prod, 10% rollout", "日本", "🚀 Go"}, false, false); err != nil {
		t.Errorf("ordinary text refused: %v", err)
	}
}

func TestParseMixed(t *testing.T) {
	for in, want := range map[string]string{
		"Q? --choice a --choice b": "Q?|a, b",
		"--choice a Q? --choice b": "Q?|a, b",
		"--choice a -- --Q?":       "--Q?|a",
		"--choice a":               "|a",
		"--choice a -":             "-|a",
	} {
		fs := flag.NewFlagSet("ask", flag.ContinueOnError)
		var c choiceList
		fs.Var(&c, "choice", "")
		words, err := parseMixed(fs, strings.Fields(in))
		if got := strings.Join(words, " ") + "|" + c.String(); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestRunAskUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"Q?"},
		{"Where", "to?", "--choice", "a"},
		{"Q?", "--choice", "a", "--timeout", "1s"},
		{"Q?", "--choice", "a", "--timeout", "48h"},
	} {
		fs := flag.NewFlagSet("ask", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		err := RunAsk(context.Background(), fs, args, func() (Config, error) {
			t.Error("the config was read")
			return Config{}, nil
		})
		if !errors.Is(err, cli.ErrUsage) {
			t.Errorf("%q: err = %v, want a usage error", args, err)
		}
	}
}

func TestAskerConfig(t *testing.T) {
	dir := t.TempDir()
	for name, token := range map[string]string{"bot": "xoxb-secret", "app": "xapp-secret"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(token), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bot, app := filepath.Join(dir, "bot"), filepath.Join(dir, "app")
	for name, tt := range map[string]struct {
		d         Destination
		wantErrIn string
	}{
		"ok":                              {Destination{UserID: testUser, TokenSource: bot, AppTokenSource: app}, ""},
		"no app token":                    {Destination{UserID: testUser, TokenSource: bot}, "app_token_source is not set"},
		"a channel":                       {Destination{UserID: "C0123456789", TokenSource: bot, AppTokenSource: app}, "needs slack.destinations.d.answer_from"},
		"a channel with answer_from":      {Destination{UserID: "C0123456789", TokenSource: bot, AppTokenSource: app, AnswerFrom: []string{testUser}}, ""},
		"several in answer_from":          {Destination{UserID: "C0123456789", TokenSource: bot, AppTokenSource: app, AnswerFrom: []string{testUser, "U0OTHER1"}}, ""},
		"answer_from a channel":           {Destination{UserID: "C0123456789", TokenSource: bot, AppTokenSource: app, AnswerFrom: []string{"C0123456789"}}, "answer_from"},
		"answer_from another than the DM": {Destination{UserID: testUser, TokenSource: bot, AppTokenSource: app, AnswerFrom: []string{"U0OTHER1"}}, "could never answer"},
		"the wrong kind":                  {Destination{UserID: testUser, TokenSource: bot, AppTokenSource: bot}, "app-level token"},
	} {
		_, err := Config{Enabled: true, Destinations: map[string]Destination{"d": tt.d}}.asker("")
		if (err == nil) != (tt.wantErrIn == "") || err != nil && !strings.Contains(err.Error(), tt.wantErrIn) {
			t.Errorf("%s: err = %v, want %q", name, err, tt.wantErrIn)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: the error leaks a token: %v", name, err)
		}
	}
	if _, err := (Config{}).asker(""); err == nil || !strings.Contains(err.Error(), "slack is off") {
		t.Errorf("off: err = %v", err)
	}
}

func TestAskNoNone(t *testing.T) {
	// "None of these" is free for the caller to use as a choice of its own.
	q, err := newQuestion("Q?", []string{"Yes", noneLabel}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if blocks := fmt.Sprint(q.blocks()); strings.Contains(blocks, q.noneID()) || !strings.Contains(blocks, q.choiceID(1)) {
		t.Errorf("blocks = %s", blocks)
	}
	at := posted{userIDs: []string{testUser}, channel: testChannel, ts: testTS, lifetime: time.Minute}
	read := func(actionID string) (answer, bool, error) {
		raw, err := json.Marshal(clickOn(actionID, ticked(q.id)))
		if err != nil {
			t.Fatal(err)
		}
		return q.read(raw, at)
	}
	if a, ok, err := read(q.noneID()); ok || err != nil {
		t.Errorf("a click on the absent button = %+v, %v, %v; want it ignored", a, ok, err)
	}
	if a, ok, err := read(q.choiceID(1)); !ok || err != nil || a.none || !slices.Equal(a.picks, []int{1}) {
		t.Errorf("the choice = %+v, %v, %v", a, ok, err)
	}
	q.multi = true
	for _, id := range []string{q.noneID(), q.submitID()} { // nothing is ticked
		if a, ok, err := read(id); ok || err != nil {
			t.Errorf("multi %s = %+v, %v, %v; want it ignored", id, a, ok, err)
		}
	}
}
