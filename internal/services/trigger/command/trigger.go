// Package command gets items from a command that prints JSON.
package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/shell"
)

const defaultTimeout = 2 * time.Minute

var _ core.Trigger = (*Trigger)(nil)

// Config has the settings of the Trigger.
type Config struct {
	Environ []string
	Timeout time.Duration // of one poll, default 2 minutes
}

// Trigger runs the command of a trigger and reads the items it prints.
type Trigger struct {
	logger *slog.Logger
	cfg    Config
}

func New(logger *slog.Logger, cfg Config) *Trigger {
	if cfg.Timeout == 0 {
		cfg.Timeout = defaultTimeout
	}
	return &Trigger{logger: logger.With("service", "trigger"), cfg: cfg}
}

// Poll returns an error when any part of the command fails, so a lost connection never looks like "no items".
func (s *Trigger) Poll(ctx context.Context, src model.Trigger) ([]model.Item, error) {
	output, err := shell.Command{
		Text: src.Command, Dir: src.Dir, Environ: src.Identity.Environ(s.cfg.Environ), Private: src.Identity.Env, Timeout: s.cfg.Timeout,
	}.Run(ctx)
	if err != nil {
		return nil, fmt.Errorf("trigger %s: %w", src.Name, err)
	}
	items, err := decode(bytes.NewReader(output), src.ID)
	if err != nil {
		return nil, fmt.Errorf("trigger %s: %w", src.Name, err)
	}
	s.logger.DebugContext(ctx, "polled", "trigger", src.Name, "items", len(items))
	return items, nil
}

// decode reads arrays of objects, or objects one after another.
func decode(output io.Reader, id model.Template) ([]model.Item, error) {
	items := []model.Item{}
	decoder := json.NewDecoder(output)
	for {
		var value json.RawMessage
		err := decoder.Decode(&value)
		if errors.Is(err, io.EOF) {
			return items, nil
		}
		if err != nil {
			return nil, fmt.Errorf("the output is not JSON: %w", err)
		}
		objects := []json.RawMessage{value}
		if value[0] == '[' {
			if err := json.Unmarshal(value, &objects); err != nil {
				return nil, fmt.Errorf("the output is not JSON: %w", err)
			}
		}
		for _, object := range objects {
			item, err := newItem(object, id)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
	}
}

func newItem(object json.RawMessage, id model.Template) (model.Item, error) {
	if object[0] != '{' {
		return model.Item{}, errors.New("the output has something that is not an object")
	}
	item := model.Item{Raw: object}
	var err error
	if item.ID, err = id.Render(item, ""); err != nil {
		return model.Item{}, fmt.Errorf("id of an item: %w", err)
	}
	if item.ID == "" {
		return model.Item{}, errors.New("an item has an empty id")
	}
	return item, nil
}
