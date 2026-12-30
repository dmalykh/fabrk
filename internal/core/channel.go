package core

import (
	"context"
	"encoding/json"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// Channel brings questions to a person, and the answers back.
type Channel interface {
	// Send delivers a question. What it returns is in Sent of the question from then on. After a crash the same question can come again.
	Send(ctx context.Context, channel model.Channel, question model.Question) (sent string, err error)
	// Remind tells the person again about a delivered question. The number begins with 1. After a crash the same one can come again.
	Remind(ctx context.Context, channel model.Channel, question model.Question, number int) error
	// Receive returns the answers that are there. With an error it still returns those that it could read.
	Receive(ctx context.Context, channel model.Channel, open []model.Question) ([]model.Answer, error)
	// Close says that a delivered question needs no answer any more, whoever gave it.
	Close(ctx context.Context, channel model.Channel, question model.Question) error
}

// ChannelDriver is a channel that needs no commands.
type ChannelDriver interface {
	Channel
	// Check finds mistakes in the settings, before anything starts.
	Check(settings json.RawMessage) error
}
