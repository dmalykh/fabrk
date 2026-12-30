package app

import (
	"context"
	"log/slog"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/internal/services/channel/github"
)

// ChannelDrivers has the channels that need no commands. A new one is a package under services/channel and a line here.
func ChannelDrivers(logger *slog.Logger, environ []string) map[string]core.ChannelDriver {
	return map[string]core.ChannelDriver{"github": github.New(logger, github.Config{Environ: environ})}
}

// channels gives each question to the commands or to the driver of its channel.
type channels struct {
	command core.Channel
	drivers map[string]core.ChannelDriver
}

func (c channels) of(channel model.Channel) core.Channel {
	if channel.Driver == "" {
		return c.command
	}
	return c.drivers[channel.Driver] // the configuration names only drivers that exist
}

func (c channels) Send(ctx context.Context, channel model.Channel, question model.Question) (string, error) {
	return c.of(channel).Send(ctx, channel, question)
}

func (c channels) Remind(ctx context.Context, channel model.Channel, question model.Question, number int) error {
	return c.of(channel).Remind(ctx, channel, question, number)
}

func (c channels) Receive(ctx context.Context, channel model.Channel, open []model.Question) ([]model.Answer, error) {
	return c.of(channel).Receive(ctx, channel, open)
}

func (c channels) Close(ctx context.Context, channel model.Channel, question model.Question) error {
	return c.of(channel).Close(ctx, channel, question)
}
