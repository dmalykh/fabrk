// Package loop polls the sources and carries out what the engine decides.
package loop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const (
	defaultTick     = time.Second
	defaultKeepRuns = 30 * 24 * time.Hour
	pruneEvery      = time.Hour
	reportEvery     = 10 * time.Second
	stopAgainAfter  = 2 * time.Minute // longer than a stop takes
	onStuckTimeout  = time.Minute
)

var _ core.Loop = (*Loop)(nil)

// Config has the settings of the Loop.
type Config struct {
	Environ  []string      // for on_stuck
	Tick     time.Duration // default 1s
	KeepRuns time.Duration // how long folders of finished runs stay, default 30 days
}

// Loop works in one goroutine. Polls, stops and channels take time, so they have their own.
type Loop struct {
	logger  *slog.Logger
	source  core.Source
	runner  core.Runner
	state   core.StateStore
	engine  core.Engine
	channel core.Channel
	cfg     Config
}

func New(logger *slog.Logger, source core.Source, runner core.Runner, state core.StateStore, engine core.Engine, channel core.Channel, cfg Config) *Loop {
	if cfg.Tick == 0 {
		cfg.Tick = defaultTick
	}
	if cfg.KeepRuns == 0 {
		cfg.KeepRuns = defaultKeepRuns
	}
	return &Loop{logger: logger.With("service", "loop"), source: source, runner: runner, state: state, engine: engine, channel: channel, cfg: cfg}
}

func (l *Loop) Run(ctx context.Context, cfg model.Config, reloads <-chan model.Reload) error {
	s, err := l.newSession(ctx, cfg)
	if err != nil {
		return err
	}
	defer s.background.Wait()
	defer func() { s.cancelPolls() }()

	ticker := time.NewTicker(l.cfg.Tick)
	defer ticker.Stop()
	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			return nil
		case reload, ok := <-reloads:
			if !ok {
				reloads = nil
				continue
			}
			s.reload(ctx, reload)
		case <-ticker.C:
		}
	}
}

func (l *Loop) Plan(ctx context.Context, cfg model.Config) ([]model.Verdict, error) {
	state, err := l.state.Load(ctx)
	if err != nil {
		return nil, err
	}
	active, err := l.unhandledRuns(ctx, state)
	if err != nil {
		return nil, err
	}
	in := model.Snapshot{Config: cfg, Polls: map[string]model.Poll{}, Active: active, State: state, Now: now()}

	var group sync.WaitGroup
	results := make([]pollResult, len(cfg.Sources))
	for index, source := range cfg.Sources {
		group.Go(func() { results[index] = l.poll(ctx, source) })
	}
	group.Wait()
	if err := errors.Join(lo.Map(results, func(result pollResult, _ int) error { return result.err })...); err != nil {
		return nil, err
	}
	for _, result := range results {
		in.Polls[result.source] = model.Poll{Started: result.started, OK: true, Items: result.items}
	}
	return l.engine.Decide(in).Verdicts, nil
}

// unhandledRuns returns the runs whose end is not counted yet.
func (l *Loop) unhandledRuns(ctx context.Context, state model.State) ([]model.Run, error) {
	runs, err := l.runner.List(ctx)
	if err != nil {
		return nil, err
	}
	return lo.Reject(runs, func(run model.Run, _ int) bool { return state.Handled[run.ID] }), nil
}

type pollResult struct {
	source     string
	started    time.Time
	generation int // of the configuration
	items      []model.Item
	err        error
	mistake    error // in attention or its text, the items can be used
}

func (l *Loop) poll(ctx context.Context, source model.Source) pollResult {
	result := pollResult{source: source.Name, started: now()}
	result.items, result.err = l.source.Poll(ctx, source)
	result.mistake = setLabels(result.items, source)
	return result
}

// setLabels writes what is only for people, so a mistake in it never stops the work.
func setLabels(items []model.Item, source model.Source) (mistake error) {
	set := func(label *string, from model.Template, item model.Item) {
		if from == nil {
			return
		}
		if text, err := from.Render(item, ""); err == nil && text != "" {
			*label = text
		}
	}
	for index, item := range items {
		set(&items[index].Name, source.ItemName, item)
		set(&items[index].Type, source.ItemType, item)
		set(&items[index].Parent, source.Parent, item)
		if source.Attention != nil {
			wanted, err := source.Attention.Match(item)
			items[index].Attention = wanted && err == nil
			if err != nil {
				mistake = cmp.Or(mistake, fmt.Errorf("attention: %w", err))
			}
		}
		if source.Todo != nil && items[index].Attention {
			text, err := source.Todo.Render(item, "")
			if err != nil {
				mistake = cmp.Or(mistake, fmt.Errorf("attention_text: %w", err))
				continue
			}
			items[index].Todo = text
		}
	}
	return mistake
}

// now has no monotonic clock, so the time that the computer sleeps counts.
func now() time.Time { return time.Now().Round(0) }

func newSessionError(err error) error { return fmt.Errorf("start the loop: %w", err) }
