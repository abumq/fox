package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const (
	socketDialTimeout = 15 * time.Second
	socketPingEvery   = 30 * time.Second
	socketPingTimeout = 10 * time.Second
	socketMaxMessage  = 1 << 20 // a click carries a copy of the whole message
)

// errLinkDisabled means Socket Mode was turned off in the app's settings.
var errLinkDisabled = errors.New("socket mode is turned off for this Slack app")

// hello is what Slack says once a connection is ready.
type hello struct {
	AppID          string
	NumConnections int
}

// socket receives a Slack app's button clicks over Socket Mode: a WebSocket
// that fox opens, so nothing listens on this machine.
type socket struct {
	api *Client // holds the app-level token
	// checkURL vets the address Slack hands out; tests allow a local one.
	checkURL func(string) error
}

// run stays connected until ctx ends, reconnecting when Slack or the network
// drops the connection. It sends the first hello to ready and the payload of
// each interaction to clicks. It returns early only when the first
// connection fails or Socket Mode is off.
func (s *socket) run(ctx context.Context, ready chan<- hello, clicks chan<- json.RawMessage) error {
	const maxWait = 15 * time.Second
	first, wait := true, time.Second
	for {
		connected, err := s.connect(ctx, func(h hello) {
			if first {
				first = false
				ready <- h // buffered by the caller
			}
		}, clicks)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case first, errors.Is(err, errLinkDisabled):
			return err
		case connected:
			wait = time.Second
		default:
			wait = min(wait*2, maxWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// connect opens one connection and reads it until it ends. connected
// reports whether Slack said hello.
func (s *socket) connect(ctx context.Context, onHello func(hello), clicks chan<- json.RawMessage) (connected bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	addr, err := s.open(ctx)
	if err != nil {
		return false, err
	}
	conn, _, err := websocket.Dial(ctx, addr, &websocket.DialOptions{HTTPClient: &http.Client{
		Timeout: socketDialTimeout, // for the handshake only
		// The address carries a ticket, so it must not follow a redirect.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}})
	if err != nil {
		return false, dialError(err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(socketMaxMessage)
	helloTimer := time.AfterFunc(socketDialTimeout, cancel)
	defer helloTimer.Stop()
	go keepAlive(ctx, cancel, conn)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return connected, fmt.Errorf("slack socket: %w", err)
		}
		var env struct {
			Type           string          `json:"type"`
			EnvelopeID     string          `json:"envelope_id"`
			Payload        json.RawMessage `json:"payload"`
			Reason         string          `json:"reason"`
			NumConnections int             `json:"num_connections"`
			ConnectionInfo struct {
				AppID string `json:"app_id"`
			} `json:"connection_info"`
		}
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		switch env.Type {
		case "hello":
			helloTimer.Stop()
			connected = true
			onHello(hello{AppID: env.ConnectionInfo.AppID, NumConnections: env.NumConnections})
			continue
		case "disconnect":
			if env.Reason == "link_disabled" {
				return connected, errLinkDisabled
			}
			return connected, errors.New("slack asked to reconnect")
		}
		// Slack shows the user a warning unless every envelope is
		// acknowledged within 3 seconds, also one that fox has no use for.
		if env.EnvelopeID != "" {
			ack, err := json.Marshal(map[string]string{"envelope_id": env.EnvelopeID})
			if err != nil {
				return connected, err
			}
			if err := conn.Write(ctx, websocket.MessageText, ack); err != nil {
				return connected, fmt.Errorf("slack socket: %w", err)
			}
		}
		// Anything else, such as a typed message, stops here.
		if env.Type != "interactive" {
			continue
		}
		select {
		case clicks <- env.Payload:
		case <-ctx.Done():
			return connected, ctx.Err()
		}
	}
}

// open asks Slack for the address of a new connection. The address holds a
// secret ticket, so it never goes into an error or a log.
func (s *socket) open(ctx context.Context) (string, error) {
	var r struct {
		URL string `json:"url"`
	}
	if err := s.api.call(ctx, "apps.connections.open", map[string]any{}, &r); err != nil {
		return "", err
	}
	return r.URL, s.checkURL(r.URL)
}

// keepAlive ends a connection that stopped answering, for example after the
// machine slept, so that run opens a new one.
func keepAlive(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn) {
	t := time.NewTicker(socketPingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, stop := context.WithTimeout(ctx, socketPingTimeout)
			err := conn.Ping(pctx)
			stop()
			if err != nil {
				cancel()
				return
			}
		}
	}
}

// checkSlackURL accepts only an encrypted address at slack.com.
func checkSlackURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "wss" || u.User != nil || (u.Port() != "" && u.Port() != "443") ||
		(u.Hostname() != "slack.com" && !strings.HasSuffix(u.Hostname(), ".slack.com")) {
		return errors.New("slack apps.connections.open: the address is not wss:// at slack.com")
	}
	return nil
}

// dialError drops the address, which holds the ticket, from a dial error.
func dialError(err error) error {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return fmt.Errorf("slack socket: connecting: %w", ue.Err)
	}
	if errors.Is(err, websocket.ErrBadStatus) {
		return errors.New("slack socket: connecting: Slack refused the connection")
	}
	return errors.New("slack socket: connecting failed")
}
