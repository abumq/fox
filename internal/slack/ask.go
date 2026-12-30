package slack

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/abumq/fox/internal/cli"
	"github.com/abumq/fox/internal/notify"
)

// Exit codes of fox ask, next to 0 (answered), 1 (error) and 2 (usage).
const (
	exitNone    = 3
	exitTimeout = 4
	exitBusy    = 5
)

const (
	defaultAskTimeout = 5 * time.Minute
	minAskTimeout     = 10 * time.Second
	maxAskTimeout     = 24 * time.Hour
)

const askHelp = `
The question is one argument, or comes from stdin. fox adds a "None of these"
button, unless --no-none is given. With --multi, --no-none makes the user tick
at least one choice. Only the destination's user can answer, and only by
clicking. In a channel that is a user in its answer_from.

Prints the choice, exactly as given, or with --multi one choice per line.

Exit codes:
  0  answered: read the choice from stdout, since "No" also exits 0
  1  error
  2  usage error
  3  none of these
  4  no answer in time
  5  another question is still open
`

// choiceList collects the --choice flags.
type choiceList []string

func (c *choiceList) String() string     { return strings.Join(*c, ", ") }
func (c *choiceList) Set(s string) error { *c = append(*c, strings.TrimSpace(s)); return nil }

// RunAsk is fox ask: it asks the user a question with buttons in Slack and
// prints the choice they click. load reads the slack section of the config
// file.
func RunAsk(ctx context.Context, fs *flag.FlagSet, args []string, load func() (Config, error)) error {
	var choices choiceList
	fs.Var(&choices, "choice", "a `TEXT` to choose from; repeat it for each choice (1 to 10)")
	multi := fs.Bool("multi", false, "let the user pick several choices")
	noNone := fs.Bool("no-none", false, "leave out the \"None of these\" button")
	timeout := fs.Duration("timeout", defaultAskTimeout, "how long to wait in all, from 10s to 24h")
	dest := fs.String("dest", "", "Slack destination from the config file (default slack.default)")
	usage := fs.Usage
	fs.Usage = func() {
		if usage != nil {
			usage()
		}
		fmt.Fprint(fs.Output(), askHelp)
	}
	words, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(words) > 1 {
		return fmt.Errorf("%w: want one question; put quotes around it and around each choice", cli.ErrUsage)
	}
	if *timeout < minAskTimeout || *timeout > maxAskTimeout {
		return fmt.Errorf("%w: --timeout must be from %v to %v", cli.ErrUsage, minAskTimeout, maxAskTimeout)
	}
	text, err := notify.ReadMessage(words, os.Stdin, MaxText, "Slack")
	if err != nil {
		return err
	}
	text = strings.ReplaceAll(text, "\r\n", "\n") // Windows line ends
	q, err := newQuestion(text, choices, *multi, *noNone)
	if err != nil {
		return err
	}

	cfg, err := load()
	if err != nil {
		return err
	}
	a, err := cfg.asker(*dest)
	if err != nil {
		return err
	}
	picks, err := a.ask(ctx, q, *timeout)
	if err != nil {
		return err
	}
	for _, p := range picks {
		fmt.Println(p)
	}
	return nil
}

// parseMixed parses flags that may also follow the question, where the flag
// package would stop, and returns the other arguments.
func parseMixed(fs *flag.FlagSet, args []string) ([]string, error) {
	var words []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return words, nil
		}
		// After "--" everything is an argument.
		if n := len(args) - len(rest); n > 0 && args[n-1] == "--" {
			return append(words, rest...), nil
		}
		words, args = append(words, rest[0]), rest[1:]
	}
}

// asker asks questions through one destination.
type asker struct {
	bot      *Client  // posts the question
	userIDs  []string // the only ones who can answer
	socket   *socket  // receives the clicks
	lockPath string   // held while a question is open
	host     string   // this machine, named in the question
	warn     func(format string, args ...any)
}

// asker returns the asker for the named destination, or the default one for
// "".
func (c Config) asker(dest string) (*asker, error) {
	bot, err := c.Notifier(dest)
	if err != nil {
		return nil, err
	}
	if bot == nil {
		return nil, fmt.Errorf("slack is off: set slack.enabled: true in %s", c.Path)
	}
	userIDs, err := c.Answerers(bot.dest, c.Destinations[bot.dest])
	if err != nil {
		return nil, err
	}
	appToken, err := c.AppToken(bot.dest, c.Destinations[bot.dest])
	if err != nil {
		return nil, err
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	// One lock per Slack app. The hash names the app without showing its token.
	sum := sha256.Sum256([]byte(appToken))
	host, err := os.Hostname()
	if err != nil || checkText(host, "") != nil {
		host = "an unnamed machine"
	}
	return &asker{
		bot:      bot,
		userIDs:  userIDs,
		socket:   &socket{api: New(appToken, ""), checkURL: checkSlackURL},
		lockPath: filepath.Join(dir, "fox", fmt.Sprintf("ask-%x.lock", sum[:8])),
		host:     host,
		warn:     func(f string, args ...any) { fmt.Fprintf(os.Stderr, "fox ask: "+f+"\n", args...) },
	}, nil
}

// ask posts the question and waits for the answer, for at most timeout in
// all. It returns the chosen labels as the caller wrote them.
func (a *asker) ask(ctx context.Context, q *question, timeout time.Duration) ([]string, error) {
	// Round(0) drops the monotonic clock, which can stop during sleep.
	deadline := time.Now().Round(0).Add(timeout)

	// Slack sends a click to any one of an app's connections, so a second
	// question at the same time could swallow this one's answer. Waiting for
	// the lock leaves at least half the time for the question itself.
	unlock, err := a.lock(ctx, deadline.Add(-timeout/2))
	if err != nil {
		return nil, err
	}
	defer unlock()

	// Connect before posting, so that no click can come too early.
	sctx, stop := context.WithCancel(ctx)
	ready, clicks, ended := make(chan hello, 1), make(chan json.RawMessage, 64), make(chan error, 1)
	go func() { ended <- a.socket.run(sctx, ready, clicks) }()
	running := true
	var notes sync.WaitGroup
	defer func() {
		stop()
		notes.Wait()
		if running {
			<-ended // disconnected before the lock is released
		}
	}()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()

	var h hello
	for waiting := true; waiting; {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case err := <-ended:
			running = false
			return nil, err
		case h = <-ready:
			waiting = false
		case <-tick.C:
			if expired(deadline) {
				return nil, errors.New("could not connect to Slack in time")
			}
		}
	}
	if h.NumConnections > 1 {
		a.warn("something else is also connected to this Slack app, so your click may not reach this command")
	}

	at, err := a.post(ctx, q, h.AppID, deadline)
	if err != nil {
		return nil, err
	}
	told := map[string]bool{} // others who clicked
	for {
		select {
		case <-ctx.Done():
			a.close(ctx, q, at, "Cancelled. The buttons are gone.")
			return nil, ctx.Err()
		case err := <-ended:
			running = false
			if ctx.Err() != nil {
				continue // cancelled, which ctx.Done handles
			}
			a.close(ctx, q, at, "Cancelled: fox lost its connection to Slack.")
			return nil, err
		case <-tick.C:
			if expired(deadline) {
				a.close(ctx, q, at, "No answer in time.")
				return nil, cli.ExitError{Code: exitTimeout, Msg: "no answer in time"}
			}
		case raw := <-clicks:
			if expired(deadline) {
				continue // the next tick ends the wait
			}
			ans, ok, err := q.read(raw, at)
			switch {
			case err != nil:
				a.close(ctx, q, at, "Cancelled: fox could not read the answer.")
				return nil, err
			case !ok:
				if user := q.otherUser(raw, at); a.inChannel() && user != "" && !told[user] {
					told[user] = true
					notes.Go(func() { a.tellOther(sctx, at, user) })
				}
				continue
			}
			if a.inChannel() {
				q.answeredBy = clickedBy(raw)
			}
			if ans.none {
				a.close(ctx, q, at, a.chose()+noneLabel+answeredAt())
				return nil, cli.ExitError{Code: exitNone, Msg: "none of these"}
			}
			var picks []string
			for _, i := range ans.picks {
				picks = append(picks, q.choices[i])
			}
			a.close(ctx, q, at, a.chose()+strings.Join(picks, " · ")+answeredAt())
			return picks, nil
		}
	}
}

// inChannel reports whether others can see the question and click on it.
func (a *asker) inChannel() bool { return !slices.Contains(a.userIDs, a.bot.channel) }

func (a *asker) chose() string {
	if a.inChannel() {
		return "Answer: "
	}
	return "You chose: "
}

// tellOther tells someone else who clicked, and only them, that it did not
// count. Their click must not hold up the wait, so ask runs it on the side.
func (a *asker) tellOther(ctx context.Context, at posted, user string) {
	err := a.bot.call(ctx, "chat.postEphemeral", map[string]any{
		"channel": at.channel,
		"user":    user,
		"text":    "Your click didn't count: only " + mentions(a.userIDs) + " can answer this question.",
	}, nil)
	if err != nil && ctx.Err() == nil {
		a.warn("someone else clicked, and could not be told that it does not count: %v", err)
	}
}

func expired(deadline time.Time) bool { return !time.Now().Round(0).Before(deadline) }

func answeredAt() string { return time.Now().Format(" (15:04 MST)") }

// lock waits until no other question is open for this Slack app on this
// machine, but not beyond until.
func (a *asker) lock(ctx context.Context, until time.Time) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(a.lockPath), 0o700); err != nil {
		return nil, err
	}
	for told := false; ; told = true {
		f, err := tryLock(a.lockPath)
		if err != nil {
			return nil, fmt.Errorf("locking %s: %w", a.lockPath, err)
		}
		if f != nil {
			return func() { f.Close() }, nil
		}
		if expired(until) {
			return nil, cli.ExitError{Code: exitBusy, Msg: "another question is still open"}
		}
		if !told {
			a.warn("waiting for another question to be answered first")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// post sends the question. appID is the app that receives the clicks.
func (a *asker) post(ctx context.Context, q *question, appID string, deadline time.Time) (posted, error) {
	left := time.Until(deadline)
	if left <= 0 {
		return posted{}, cli.ExitError{Code: exitTimeout, Msg: "no time left to ask"}
	}
	q.footer = fmt.Sprintf("Asked by fox on %s. Answer before %s.", a.host, deadline.Format("Mon 15:04:05 MST"))
	if a.inChannel() {
		q.answerers = a.userIDs
	}
	var r struct {
		Channel string `json:"channel"`
		TS      string `json:"ts"`
		Message struct {
			AppID string `json:"app_id"`
		} `json:"message"`
	}
	err := a.bot.call(ctx, "chat.postMessage", message(a.bot.channel, q.text, q.blocks()), &r)
	if err != nil {
		return posted{}, err
	}
	if r.Channel == "" || r.TS == "" {
		return posted{}, errors.New("slack chat.postMessage: the reply does not say where the question is")
	}
	at := posted{userIDs: a.userIDs, channel: r.Channel, ts: r.TS, lifetime: left}
	if appID != "" && r.Message.AppID != "" && appID != r.Message.AppID {
		a.close(ctx, q, at, "Cancelled: fox is not set up correctly.")
		return posted{}, fmt.Errorf("token_source and app_token_source of slack.destinations.%s belong to different Slack apps", a.bot.dest)
	}
	return at, nil
}

// close replaces the buttons with the outcome, also when ctx is cancelled.
// A failure is only a warning: the buttons do nothing any more.
func (a *asker) close(ctx context.Context, q *question, at posted, outcome string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	body := message(at.channel, q.text+"\n"+outcome, q.closedBlocks(outcome))
	body["ts"] = at.ts
	if err := a.bot.call(ctx, "chat.update", body, nil); err != nil {
		a.warn("the question still shows its buttons in Slack: %v", err)
	}
}

// message is a chat.postMessage or chat.update body. text is what a
// notification shows; it is escaped, so it holds no link or mention.
func message(channel, text string, blocks []any) map[string]any {
	return map[string]any{
		"channel":      channel,
		"text":         strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text),
		"blocks":       blocks,
		"mrkdwn":       false,
		"parse":        "none",
		"link_names":   false,
		"unfurl_links": false,
		"unfurl_media": false,
	}
}
