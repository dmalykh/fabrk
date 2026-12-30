// Package command brings questions to a person with two commands of the configuration.
package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/shell"
)

const defaultTimeout = 2 * time.Minute

var _ core.Channel = (*Channel)(nil)

// Config has the settings of the Channel.
type Config struct {
	Environ []string
	Timeout time.Duration // of one command, default 2 minutes
}

// Channel gives the questions to the commands as JSON on stdin.
type Channel struct {
	logger *slog.Logger
	cfg    Config
}

func New(logger *slog.Logger, cfg Config) *Channel {
	if cfg.Timeout == 0 {
		cfg.Timeout = defaultTimeout
	}
	return &Channel{logger: logger.With("service", "channel"), cfg: cfg}
}

// asked is a question as the commands read it. docs/channels.md explains the fields.
type asked struct {
	ID       string          `json:"id"`
	Question string          `json:"question"`
	Asked    time.Time       `json:"asked"`
	Rule     string          `json:"rule"`
	Name     string          `json:"name"`
	URL      string          `json:"url"`
	Item     json.RawMessage `json:"item"`
	Sent     string          `json:"sent"`
	Reminder int             `json:"reminder,omitempty"`
}

func newAsked(question model.Question) asked {
	return asked{
		ID: question.ID, Question: question.Text, Asked: question.Asked, Rule: question.Rule,
		Name: model.Item{ID: question.ItemID, Name: question.Name}.Label(), URL: question.Link, Item: question.Item, Sent: question.Sent,
	}
}

func (c *Channel) Send(ctx context.Context, channel model.Channel, question model.Question) (string, error) {
	output, err := c.run(ctx, channel, channel.Send, newAsked(question))
	if err != nil {
		return "", fmt.Errorf("send: %w", err)
	}
	c.logger.DebugContext(ctx, "question sent", "channel", channel.Name, "question", question.ID)
	return strings.TrimSpace(string(output)), nil
}

// Remind runs the same command as Send. The number and what it printed the first time tell it that this is a reminder.
func (c *Channel) Remind(ctx context.Context, channel model.Channel, question model.Question, number int) error {
	input := newAsked(question)
	input.Reminder = number
	if _, err := c.run(ctx, channel, channel.Send, input); err != nil {
		return fmt.Errorf("send a reminder: %w", err)
	}
	return nil
}

func (c *Channel) Receive(ctx context.Context, channel model.Channel, open []model.Question) ([]model.Answer, error) {
	if channel.Receive == "" {
		return nil, nil
	}
	output, err := c.run(ctx, channel, channel.Receive, lo.Map(open, func(question model.Question, _ int) asked { return newAsked(question) }))
	if err != nil {
		return nil, fmt.Errorf("receive: %w", err)
	}
	answers, err := decode(output)
	if err != nil {
		return answers, fmt.Errorf("receive: %w", err)
	}
	return answers, nil
}

// Close does nothing: an old message disturbs nobody, and an answer to it is ignored.
func (c *Channel) Close(context.Context, model.Channel, model.Question) error { return nil }

func (c *Channel) run(ctx context.Context, channel model.Channel, text string, input any) ([]byte, error) {
	encoded, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	return shell.Command{
		Text: text, Dir: channel.Dir, Environ: channel.Identity.Environ(c.cfg.Environ), Input: bytes.NewReader(encoded),
		Private: channel.Identity.Env, Timeout: c.cfg.Timeout,
	}.Run(ctx)
}

// decode reads arrays of answers, or answers one after another. With an error it returns those before it.
func decode(output []byte) ([]model.Answer, error) {
	type said struct {
		ID     string `json:"id"`
		Answer string `json:"answer"`
	}
	var answers []model.Answer
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var value json.RawMessage
		err := decoder.Decode(&value)
		if errors.Is(err, io.EOF) {
			return answers, nil
		}
		var some []said
		if err == nil && value[0] == '[' {
			err = json.Unmarshal(value, &some)
		} else if err == nil {
			some = make([]said, 1)
			err = json.Unmarshal(value, &some[0])
		}
		if err != nil {
			return answers, fmt.Errorf("the output has to be JSON with id and answer: %w", err)
		}
		for _, one := range some {
			if one.ID == "" {
				return answers, errors.New("an answer has no id")
			}
			answers = append(answers, model.Answer{ID: one.ID, Text: one.Answer})
		}
	}
}
