// Package discord sends messages with a Discord bot token: the client,
// the discord section of the config file, and the fox discord command.
package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client posts messages with a Discord bot token through the REST
// API. It sends to a channel, or to a user by first opening a DM with them.
type Client struct {
	dest      string // destination name in the config file
	token     string
	userID    string // a DM to this user, when channelID is empty
	channelID string
	baseURL   string // https://discord.com/api/v10/; tests point it at a fake server
	client    *http.Client
}

// New returns a client that sends to d's user or channel.
func New(token string, d Destination) *Client {
	return &Client{
		token:     token,
		userID:    d.UserID,
		channelID: d.ChannelID,
		baseURL:   "https://discord.com/api/v10/",
		client:    &http.Client{Timeout: 15 * time.Second},
	}
}

// call sends a request with a JSON body (nil for none) and decodes the
// reply into out. Discord reports errors with a non-2xx status and a JSON
// body holding a message.
func (d *Client) call(ctx context.Context, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.baseURL+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bot "+d.token)
	req.Header.Set("User-Agent", "DiscordBot (fox, 1)")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("discord %s: %w", path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("discord %s: %w", path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Message != "" {
			return fmt.Errorf("discord %s: HTTP %d: %s", path, resp.StatusCode, e.Message)
		}
		return fmt.Errorf("discord %s: HTTP %s", path, resp.Status)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("discord %s: decoding reply: %w", path, err)
		}
	}
	return nil
}

// Recipient is the user or channel messages go to, for status lines.
func (d *Client) Recipient() string {
	if d.channelID != "" {
		return "channel " + d.channelID
	}
	return "user " + d.userID
}

// Where names the destination and who gets the messages, for status lines.
func (d *Client) Where() string {
	if d.dest == "" {
		return d.Recipient()
	}
	return d.dest + " (" + d.Recipient() + ")"
}

// channel returns the channel to post to, opening a DM for a user. Opening
// a DM that already exists returns it, so this is safe to repeat.
func (d *Client) channel(ctx context.Context) (string, error) {
	if d.channelID != "" {
		return d.channelID, nil
	}
	var dm struct {
		ID string `json:"id"`
	}
	if err := d.call(ctx, http.MethodPost, "users/@me/channels", map[string]any{"recipient_id": d.userID}, &dm); err != nil {
		return "", err
	}
	return dm.ID, nil
}

// Link formats a link in Discord markdown. The URL is wrapped in <> so
// Discord shows no preview for it.
func (d *Client) Link(url, text string) string { return "[" + text + "](<" + url + ">)" }

// suppressEmbeds is the message flag that turns off link previews.
const suppressEmbeds = 1 << 2

// Send posts text, in Discord markdown, to the configured user or channel.
// Mentions in the text never ping anyone.
func (d *Client) Send(ctx context.Context, text string) error {
	ch, err := d.channel(ctx)
	if err != nil {
		return err
	}
	return d.call(ctx, http.MethodPost, "channels/"+ch+"/messages", map[string]any{
		"content":          text,
		"flags":            suppressEmbeds,
		"allowed_mentions": map[string]any{"parse": []string{}},
	}, nil)
}

// WhoAmI checks the token without sending anything.
func (d *Client) WhoAmI(ctx context.Context) (bot string, err error) {
	var u struct {
		Username string `json:"username"`
	}
	err = d.call(ctx, http.MethodGet, "users/@me", nil, &u)
	return u.Username, err
}
