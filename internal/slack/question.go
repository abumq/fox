package slack

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/abumq/fox/internal/cli"
)

const (
	maxQuestion = 1500 // characters; Slack's limit is 3000 UTF-16 units
	maxChoices  = 10   // Slack's limit for a group of checkboxes
	maxChoice   = 30   // characters; Slack may cut a longer button label

	noneLabel   = "None of these"
	submitLabel = "Submit"
)

// question is one question and the choices fox offers for it. An answer is
// a set of indexes into choices: no text that comes from Slack is ever used.
type question struct {
	text    string
	choices []string
	multi   bool
	noNone  bool   // leave out the None of these button
	footer  string // who asks and until when, written by fox
	// answerers are the users the question mentions as the only ones who can
	// answer. It is empty in a DM, where nobody else sees the question.
	answerers []string
	// answeredBy is the one of them who answered, once someone has.
	answeredBy string
	id         string // random, so old and foreign buttons never match
}

func newQuestion(text string, choices []string, multi, noNone bool) (*question, error) {
	if err := checkText(text, "\n\t"); err != nil {
		return nil, fmt.Errorf("%w: the question %v", cli.ErrUsage, err)
	}
	if n := utf8.RuneCountInString(text); n > maxQuestion {
		return nil, fmt.Errorf("%w: the question has %d characters; the limit is %d", cli.ErrUsage, n, maxQuestion)
	}
	if len(choices) == 0 || len(choices) > maxChoices {
		return nil, fmt.Errorf("%w: give 1 to %d choices, each as --choice TEXT", cli.ErrUsage, maxChoices)
	}
	seen := map[string]bool{fold(noneLabel): !noNone, fold(submitLabel): true}
	for _, c := range choices {
		if err := checkText(c, ""); err != nil {
			return nil, fmt.Errorf("%w: the choice %q %v", cli.ErrUsage, c, err)
		}
		if n := utf8.RuneCountInString(c); n > maxChoice {
			return nil, fmt.Errorf("%w: the choice %q has %d characters; the limit is %d, so that Slack shows all of it", cli.ErrUsage, c, n, maxChoice)
		}
		if seen[fold(c)] {
			return nil, fmt.Errorf("%w: the choice %q is given twice, or is a button fox adds itself", cli.ErrUsage, c)
		}
		seen[fold(c)] = true
	}
	return &question{text: text, choices: slices.Clone(choices), multi: multi, noNone: noNone, id: rand.Text()}, nil
}

// fold maps labels that look alike to the same string.
func fold(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// checkText refuses characters that are invisible or that reorder the text,
// so what the user reads in Slack is what the caller wrote.
func checkText(s, allowed string) error {
	if !utf8.ValidString(s) {
		return errors.New("is not valid UTF-8")
	}
	if strings.TrimSpace(s) == "" {
		return errors.New("is empty")
	}
	for _, r := range s {
		if strings.ContainsRune(allowed, r) {
			continue
		}
		hidden := unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || r == '\u2800'
		if unicode.In(r, unicode.C, unicode.Zl, unicode.Zp) || hidden {
			return fmt.Errorf("has a hidden or control character (%U)", r)
		}
	}
	return nil
}

func plain(s string) map[string]any {
	return map[string]any{"type": "plain_text", "text": s, "emoji": false}
}

func section(s string) map[string]any { return map[string]any{"type": "section", "text": plain(s)} }

func contextBlock(s string) map[string]any {
	return map[string]any{"type": "context", "elements": []any{plain(s)}}
}

func (q *question) choiceID(i int) string { return q.id + ":choice:" + strconv.Itoa(i) }
func (q *question) noneID() string        { return q.id + ":none" }
func (q *question) submitID() string      { return q.id + ":submit" }
func (q *question) boxesID() string       { return q.id + ":boxes" }

// blocks lays the question out. All text but fox's mention of the answerers
// is plain_text, so Slack renders no links, mentions or formatting in it.
func (q *question) blocks() []any {
	button := func(id, label string) any {
		return map[string]any{"type": "button", "action_id": id, "text": plain(label)}
	}
	out := []any{section(q.text)}
	var buttons []any
	if q.multi {
		var options []any
		for i, c := range q.choices {
			options = append(options, map[string]any{"text": plain(c), "value": strconv.Itoa(i)})
		}
		out = append(out, map[string]any{"type": "actions", "block_id": q.boxesID(), "elements": []any{
			map[string]any{"type": "checkboxes", "action_id": q.boxesID(), "options": options},
		}})
		buttons = append(buttons, button(q.submitID(), submitLabel))
	} else {
		for i, c := range q.choices {
			buttons = append(buttons, button(q.choiceID(i), c))
		}
	}
	if !q.noNone {
		buttons = append(buttons, button(q.noneID(), noneLabel))
	}
	footer := q.footer
	if q.multi {
		footer = "Tick one or more, then Submit. " + footer
	}
	out = append(out, map[string]any{"type": "actions", "elements": buttons})
	if len(q.answerers) > 0 {
		out = append(out, mentionBlock("Only "+mentions(q.answerers)+" can answer."))
	}
	return append(out, contextBlock(footer))
}

// mentionBlock is a line in mrkdwn, for text fox writes itself.
func mentionBlock(s string) map[string]any {
	return map[string]any{"type": "context", "elements": []any{map[string]any{"type": "mrkdwn", "text": s}}}
}

// mentions names users in mrkdwn: "<@U1> or <@U2>".
func mentions(ids []string) string { return "<@" + strings.Join(ids, "> or <@") + ">" }

// closedBlocks is the question without buttons, once it is over.
func (q *question) closedBlocks(outcome string) []any {
	out := []any{section(q.text), contextBlock(outcome)}
	if q.answeredBy != "" {
		out = append(out, mentionBlock("Answered by "+mentions([]string{q.answeredBy})+"."))
	}
	return out
}

// posted says where a question is in Slack and who may answer it.
type posted struct {
	userIDs     []string
	channel, ts string
	lifetime    time.Duration // from ts, by Slack's clock
}

// answer is what the user picked: indexes into the choices, or none of them.
type answer struct {
	picks []int
	none  bool
}

// click is the part of Slack's block_actions payload that fox reads.
type click struct {
	Type string `json:"type"`
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	Container struct {
		MessageTS string `json:"message_ts"`
		ChannelID string `json:"channel_id"`
	} `json:"container"`
	Actions []struct {
		Type     string `json:"type"`
		ActionID string `json:"action_id"`
		ActionTS string `json:"action_ts"`
	} `json:"actions"`
	State *struct {
		Values map[string]map[string]struct {
			SelectedOptions []struct {
				Value string `json:"value"`
			} `json:"selected_options"`
		} `json:"values"`
	} `json:"state"`
}

// read turns a click into an answer. ok is false for a click that does not
// answer this question: from someone else, on another message, too late, or
// on a checkbox. err is for the user's own click that makes no sense, which
// must not be guessed at.
func (q *question) read(raw json.RawMessage, at posted) (a answer, ok bool, err error) {
	var c click
	if json.Unmarshal(raw, &c) != nil || c.Type != "block_actions" || len(c.Actions) != 1 {
		return answer{}, false, nil
	}
	act := c.Actions[0]
	if act.Type != "button" || !slices.Contains(at.userIDs, c.User.ID) || !c.on(at) {
		return answer{}, false, nil
	}
	if act.ActionID == q.noneID() && !q.noNone {
		return answer{none: true}, true, nil
	}
	if !q.multi {
		for i := range q.choices {
			if act.ActionID == q.choiceID(i) {
				return answer{picks: []int{i}}, true, nil
			}
		}
		return answer{}, false, nil
	}
	if act.ActionID != q.submitID() {
		return answer{}, false, nil
	}
	if c.State == nil {
		return answer{}, false, errors.New("slack sent Submit without the ticked boxes")
	}
	boxes, found := c.State.Values[q.boxesID()][q.boxesID()]
	if !found {
		return answer{}, false, errors.New("slack sent Submit without the ticked boxes")
	}
	for _, o := range boxes.SelectedOptions {
		// Itoa makes "01" and "+1" unknown, not a second spelling of 1.
		i, err := strconv.Atoi(o.Value)
		if err != nil || strconv.Itoa(i) != o.Value || i < 0 || i >= len(q.choices) || slices.Contains(a.picks, i) {
			return answer{}, false, errors.New("slack sent a choice that was not offered, or the same one twice")
		}
		a.picks = append(a.picks, i)
	}
	slices.Sort(a.picks)
	// Submit with nothing ticked is no answer yet; None of these is, when offered.
	return a, len(a.picks) > 0, nil
}

// on reports whether the click is on the posted question and in time.
func (c *click) on(at posted) bool {
	return c.Container.ChannelID == at.channel && c.Container.MessageTS == at.ts &&
		len(c.Actions) == 1 && inTime(c.Actions[0].ActionTS, at)
}

// clickedBy returns who clicked, for a click that read has accepted.
func clickedBy(raw json.RawMessage) string {
	var c click
	json.Unmarshal(raw, &c)
	return c.User.ID
}

// otherUser returns who clicked on this question without being one who
// may answer it, or "" for any other click.
func (q *question) otherUser(raw json.RawMessage, at posted) string {
	var c click
	if json.Unmarshal(raw, &c) != nil || c.Type != "block_actions" || !c.on(at) ||
		!strings.HasPrefix(c.Actions[0].ActionID, q.id+":") ||
		slices.Contains(at.userIDs, c.User.ID) || !userRe.MatchString(c.User.ID) {
		return ""
	}
	return c.User.ID
}

// inTime compares the click with the question by Slack's clock. A local
// timer alone would not do: it can stand still while the machine sleeps.
func inTime(actionTS string, at posted) bool {
	clicked, err1 := strconv.ParseFloat(actionTS, 64)
	asked, err2 := strconv.ParseFloat(at.ts, 64)
	return err1 == nil && err2 == nil && clicked-asked <= at.lifetime.Seconds()
}
