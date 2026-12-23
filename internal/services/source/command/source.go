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
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const (
	defaultTimeout = 2 * time.Minute
	maxErrorOutput = 500
	minSecret      = 8 // shorter values of an identity are settings, not tokens
	pipeDelay      = time.Second
)

var _ core.Source = (*Source)(nil)

// Config has the settings of the Source.
type Config struct {
	Environ []string
	Timeout time.Duration // of one poll, default 2 minutes
}

// Source runs the command of a source and reads the items it prints.
type Source struct {
	logger *slog.Logger
	cfg    Config
}

func New(logger *slog.Logger, cfg Config) *Source {
	if cfg.Timeout == 0 {
		cfg.Timeout = defaultTimeout
	}
	return &Source{logger: logger.With("service", "source"), cfg: cfg}
}

// Poll returns an error when any part of the command fails, so a lost connection never looks like "no items".
func (s *Source) Poll(ctx context.Context, src model.Source) ([]model.Item, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, s.cfg.Timeout, fmt.Errorf("the command took longer than %s", s.cfg.Timeout))
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "bash", "-o", "pipefail", "-c", src.Command)
	cmd.Dir = src.Dir
	cmd.Env = src.Identity.Environ(s.cfg.Environ)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = pipeDelay

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return nil, fmt.Errorf("source %s: %w%s", src.Name, err, errorOutput(stderr.String(), src.Identity))
	}
	items, err := decode(&stdout, src.ID)
	if err != nil {
		return nil, fmt.Errorf("source %s: %w", src.Name, err)
	}
	s.logger.DebugContext(ctx, "polled", "source", src.Name, "items", len(items))
	return items, nil
}

func errorOutput(text string, identity model.Identity) string {
	for _, value := range identity.Env {
		if len(value) >= minSecret {
			text = strings.ReplaceAll(text, value, "***")
		}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	return ": " + strings.ToValidUTF8(text[max(0, len(text)-maxErrorOutput):], "")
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
