// Package github asks a person with a comment on the issue or the PR of an item.
package github

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/graphql"
)

const (
	defaultURL     = "https://api.github.com/graphql"
	defaultTimeout = 2 * time.Minute
	thumbsUp       = "👍"
)

const talkQuery = `query($url: URI!, $label: String!, $labelled: Boolean!) {
  resource(url: $url) {
    ... on Issue {
      id
      repository @include(if: $labelled) { label(name: $label) { id } }
      comments(last: 100) { nodes { createdAt ...said } }
    }
    ... on PullRequest {
      id
      repository @include(if: $labelled) { label(name: $label) { id } }
      comments(last: 100) { nodes { createdAt ...said } }
      reviews(last: 100) { nodes { submittedAt state ...said } }
    }
  }
}
fragment said on Comment { author { login } body ... on Reactable { reactions(last: 20, content: THUMBS_UP) { nodes { user { login } } } } }`

const (
	commentMutation = `mutation($id: ID!, $body: String!) { addComment(input: {subjectId: $id, body: $body}) { commentEdge { node { createdAt } } } }`
	labelMutation   = `mutation($id: ID!, $label: ID!) { addLabelsToLabelable(input: {labelableId: $id, labelIds: [$label]}) { clientMutationId } }`
	unlabelMutation = `mutation($id: ID!, $label: ID!) { removeLabelsFromLabelable(input: {labelableId: $id, labelIds: [$label]}) { clientMutationId } }`
)

var _ core.ChannelDriver = (*Channel)(nil)

// Config has the settings of the Channel.
type Config struct {
	URL     string // of the GraphQL API, default github.com
	Timeout time.Duration
	Environ []string
}

// Channel asks the GraphQL API. The token is GH_TOKEN or GITHUB_TOKEN of the identity.
type Channel struct {
	logger *slog.Logger
	cfg    Config
	api    graphql.Client
}

func New(logger *slog.Logger, cfg Config) *Channel {
	cfg.URL = cmp.Or(cfg.URL, defaultURL)
	cfg.Timeout = cmp.Or(cfg.Timeout, defaultTimeout)
	return &Channel{logger: logger.With("service", "github channel"), cfg: cfg, api: graphql.Client{Service: "GitHub", URL: cfg.URL}}
}

// settings are the attributes of the channel block.
type settings struct {
	Owner string `json:"owner"` // whose answer counts
	Label string `json:"label"` // the item has it while a question is open; empty for none
}

func parse(raw json.RawMessage) (settings, error) {
	var set settings
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&set); err != nil {
		if wrong, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			return set, fmt.Errorf("%s cannot be a %s", wrong.Field, wrong.Value)
		}
		return set, fmt.Errorf("github: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	if set.Owner == "" {
		return set, errors.New("owner is missing: the login of who answers")
	}
	return set, nil
}

// Check finds mistakes in the settings.
func (c *Channel) Check(raw json.RawMessage) error {
	_, err := parse(raw)
	return err
}

type account struct{ Login string }

type nodes[T any] struct{ Nodes []T }

type said struct {
	Author      account
	Body        string
	CreatedAt   time.Time
	SubmittedAt time.Time // only of a review; empty while it is not sent
	State       string    // only of a review
	Reactions   nodes[struct{ User account }]
}

// at: a review has only SubmittedAt here, a comment only CreatedAt.
func (s said) at() time.Time { return lo.Ternary(s.SubmittedAt.IsZero(), s.CreatedAt, s.SubmittedAt) }

// text is what a person said. An approval without words says something too.
func (s said) text() string {
	verdict := map[string]string{"APPROVED": "Approved", "CHANGES_REQUESTED": "Changes requested"}[s.State]
	return cmp.Or(strings.TrimSpace(s.Body), verdict)
}

// talk is an issue or a PR with what people said there.
type talk struct {
	ID         string
	Repository struct{ Label *struct{ ID string } }
	Comments   nodes[said]
	Reviews    nodes[said]
}

func marker(id string) string { return "<!-- fabrk:question " + id + " -->" }

// find returns the comment with the question.
func (t talk) find(id string) (said, bool) {
	return lo.Find(t.Comments.Nodes, func(comment said) bool { return strings.HasPrefix(comment.Body, marker(id)) })
}

// answer is everything that the owner said after the question. Comments with a hidden marker are from tools.
func (t talk) answer(owner, id string, asked time.Time) string {
	is := func(user account) bool { return strings.EqualFold(user.Login, owner) }
	words := lo.Filter(slices.Concat(t.Comments.Nodes, t.Reviews.Nodes), func(one said, _ int) bool {
		return is(one.Author) && one.at().After(asked) && !strings.HasPrefix(one.Body, "<!--") && one.text() != ""
	})
	if len(words) > 0 {
		slices.SortStableFunc(words, func(a, b said) int { return a.at().Compare(b.at()) })
		return strings.Join(lo.Map(words, func(one said, _ int) string { return one.text() }), "\n\n")
	}
	question, _ := t.find(id)
	if lo.ContainsBy(question.Reactions.Nodes, func(reaction struct{ User account }) bool { return is(reaction.User) }) {
		return thumbsUp
	}
	return ""
}

// call is one use of the channel.
type call struct {
	*Channel
	settings
	token string
}

func (c *Channel) open(channel model.Channel) (call, error) {
	set, err := parse(channel.Settings)
	if err != nil {
		return call{}, err
	}
	token := tokenOf(channel.Identity.Environ(c.cfg.Environ))
	if token == "" {
		return call{}, fmt.Errorf("the identity %s has no GH_TOKEN", channel.Identity.Name)
	}
	return call{Channel: c, settings: set, token: token}, nil
}

func tokenOf(environ []string) string {
	for _, name := range []string{"GH_TOKEN=", "GITHUB_TOKEN="} {
		// The last one counts, as for a command.
		entry, _, _ := lo.FindLastIndexOf(environ, func(entry string) bool { return strings.HasPrefix(entry, name) })
		if token := strings.TrimPrefix(entry, name); token != "" {
			return token
		}
	}
	return ""
}

func (c call) ask(ctx context.Context, query string, variables map[string]any, into any) error {
	return c.api.Ask(ctx, "Bearer "+c.token, query, variables, into)
}

// talk returns nothing when GitHub does not have the page, or does not show it to this account.
func (c call) talk(ctx context.Context, link string) (*talk, error) {
	if link == "" {
		return nil, errors.New("the item has no url, so there is no issue or PR to ask on")
	}
	var got struct{ Resource *talk }
	err := c.ask(ctx, talkQuery, map[string]any{"url": link, "label": c.Label, "labelled": c.Label != ""}, &got)
	if err != nil || got.Resource == nil || got.Resource.ID == "" {
		return nil, err
	}
	return got.Resource, nil
}

// Send writes the comment and sets the label. A comment that is there already is not written again.
func (c *Channel) Send(ctx context.Context, channel model.Channel, question model.Question) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	use, err := c.open(channel)
	if err != nil {
		return "", err
	}
	talk, err := use.talk(ctx, question.Link)
	switch {
	case err != nil:
		return "", err
	case talk == nil:
		return "", fmt.Errorf("GitHub shows no issue or PR at %s to the identity %s", question.Link, channel.Identity.Name)
	case use.Label != "" && talk.Repository.Label == nil:
		return "", fmt.Errorf("the repo of %s has no label %q, create it", question.Link, use.Label) // before the comment, or nobody would look for the answer
	}
	comment, there := talk.find(question.ID)
	if !there {
		body := marker(question.ID) + "\n" + question.Text + "\n\n---\n@" + use.Owner + ", answer with a comment here. A " + thumbsUp + " on this one counts too."
		var got struct {
			AddComment struct{ CommentEdge struct{ Node said } }
		}
		if err := use.ask(ctx, commentMutation, map[string]any{"id": talk.ID, "body": body}, &got); err != nil {
			return "", err
		}
		comment = got.AddComment.CommentEdge.Node
	}
	if use.Label != "" {
		if err := use.ask(ctx, labelMutation, map[string]any{"id": talk.ID, "label": talk.Repository.Label.ID}, &struct{}{}); err != nil {
			return "", err
		}
	}
	c.logger.DebugContext(ctx, "question sent", "channel", channel.Name, "question", question.ID)
	return comment.CreatedAt.Format(time.RFC3339), nil
}

// Remind writes a new comment, because GitHub notifies nobody about a changed one.
func (c *Channel) Remind(ctx context.Context, channel model.Channel, question model.Question, number int) error {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	use, err := c.open(channel)
	if err != nil {
		return err
	}
	talk, err := use.talk(ctx, question.Link)
	if err != nil {
		return err
	}
	if talk == nil {
		return fmt.Errorf("GitHub does not show %s any more", question.Link)
	}
	mark := fmt.Sprintf("<!-- fabrk:reminder %s %d -->", question.ID, number)
	if lo.ContainsBy(talk.Comments.Nodes, func(comment said) bool { return strings.HasPrefix(comment.Body, mark) }) {
		return nil
	}
	first, _, _ := strings.Cut(question.Text, "\n")
	body := mark + "\n@" + use.Owner + ", this question still waits for an answer:\n\n> " + first
	return use.ask(ctx, commentMutation, map[string]any{"id": talk.ID, "body": body}, &struct{}{})
}

// Receive looks at the page of each question.
func (c *Channel) Receive(ctx context.Context, channel model.Channel, open []model.Question) ([]model.Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	use, err := c.open(channel)
	if err != nil {
		return nil, err
	}
	var answers []model.Answer
	var problems []error
	for _, question := range open {
		asked, err := time.Parse(time.RFC3339, question.Sent)
		if err != nil {
			asked = question.Asked
		}
		talk, err := use.talk(ctx, question.Link)
		switch {
		case err != nil:
			problems = append(problems, err)
		case talk == nil:
			problems = append(problems, fmt.Errorf("GitHub does not show %s any more", question.Link))
		default:
			if text := talk.answer(use.Owner, question.ID, asked); text != "" {
				answers = append(answers, model.Answer{ID: question.ID, Text: text})
			}
		}
	}
	return answers, errors.Join(problems...)
}

// Close takes the label away.
func (c *Channel) Close(ctx context.Context, channel model.Channel, question model.Question) error {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	use, err := c.open(channel)
	if err != nil || use.Label == "" {
		return err
	}
	talk, err := use.talk(ctx, question.Link)
	if err != nil || talk == nil || talk.Repository.Label == nil {
		return err
	}
	return use.ask(ctx, unlabelMutation, map[string]any{"id": talk.ID, "label": talk.Repository.Label.ID}, &struct{}{})
}
