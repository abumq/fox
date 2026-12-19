package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// slackNotifier posts messages with a Slack bot token through the Web API.
type slackNotifier struct {
	dest    string // destination name in the config file
	token   string
	channel string // user ID for a DM from the bot, or a channel ID
	baseURL string // https://slack.com/api/; tests point it at a fake server
	client  *http.Client
}

func newSlack(token, channel string) *slackNotifier {
	return &slackNotifier{
		token:   token,
		channel: channel,
		baseURL: "https://slack.com/api/",
		client:  &http.Client{Timeout: 15 * time.Second},
	}
}

// call POSTs a JSON body to a Web API method and decodes the reply into out.
// Slack answers HTTP 200 with "ok": false on most errors.
func (s *slackNotifier) call(ctx context.Context, method string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+method, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("slack %s: %w", method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("slack %s: HTTP %s", method, resp.Status)
	}

	var reply struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("slack %s: %w", method, err)
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return fmt.Errorf("slack %s: decoding reply: %w", method, err)
	}
	if !reply.OK {
		return fmt.Errorf("slack %s: %s", method, reply.Error)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// where names the destination and who gets the messages, for status lines.
func (s *slackNotifier) where() string {
	if s.dest == "" {
		return s.channel
	}
	return s.dest + " (" + s.channel + ")"
}

// send posts text, in Slack mrkdwn, to the configured user or channel.
func (s *slackNotifier) send(ctx context.Context, text string) error {
	return s.call(ctx, "chat.postMessage", map[string]any{
		"channel":      s.channel,
		"text":         text,
		"unfurl_links": false,
	}, nil)
}

// whoami checks the token without sending anything.
func (s *slackNotifier) whoami(ctx context.Context) (team, bot string, err error) {
	var r struct {
		Team string `json:"team"`
		User string `json:"user"`
	}
	err = s.call(ctx, "auth.test", map[string]any{}, &r)
	return r.Team, r.User, err
}
