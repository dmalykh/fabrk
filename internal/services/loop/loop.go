// Package loop polls the triggers and carries out what the engine decides.
package loop

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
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
)

var _ core.Loop = (*Loop)(nil)

// Config has the settings of the Loop.
type Config struct {
	Tick     time.Duration // default 1s
	KeepRuns time.Duration // how long folders of finished runs stay, default 30 days
}

// Loop works in one goroutine. Polls, stops and channels take time, so they have their own.
type Loop struct {
	logger  *slog.Logger
	trigger core.Trigger
	runner  core.Runner
	state   core.StateStore
	engine  core.Engine
	channel core.Channel
	cfg     Config
	trouble atomic.Pointer[string]
}

func New(logger *slog.Logger, trigger core.Trigger, runner core.Runner, state core.StateStore, engine core.Engine, channel core.Channel, cfg Config) *Loop {
	if cfg.Tick == 0 {
		cfg.Tick = defaultTick
	}
	if cfg.KeepRuns == 0 {
		cfg.KeepRuns = defaultKeepRuns
	}
	return &Loop{logger: logger.With("service", "loop"), trigger: trigger, runner: runner, state: state, engine: engine, channel: channel, cfg: cfg}
}

func (l *Loop) Run(ctx context.Context, cfg model.Config, reloads <-chan model.Reload) error {
	s, err := l.newSession(ctx, cfg)
	if err != nil {
		return err
	}
	defer s.background.Wait()
	l.trouble.Store(nil)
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

// Trouble says why the loop cannot use its own files now, or nothing.
func (l *Loop) Trouble() string { return lo.FromPtr(l.trouble.Load()) }

func (l *Loop) Plan(ctx context.Context, cfg model.Config) ([]model.Verdict, error) {
	in, err := l.look(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return l.engine.Decide(in).Verdicts, nil
}

// look polls every trigger once.
func (l *Loop) look(ctx context.Context, cfg model.Config) (model.Snapshot, error) {
	state, err := l.state.Load(ctx)
	if err != nil {
		return model.Snapshot{}, err
	}
	active, err := l.unhandledRuns(ctx, state)
	if err != nil {
		return model.Snapshot{}, err
	}
	in := model.Snapshot{Config: cfg, Polls: map[string]model.Poll{}, Active: active, State: state, Now: now()}

	var group sync.WaitGroup
	results := make([]pollResult, len(cfg.Triggers))
	for index, trigger := range cfg.Triggers {
		group.Go(func() { results[index] = l.poll(ctx, trigger) })
	}
	group.Wait()
	if err := errors.Join(lo.Map(results, func(result pollResult, _ int) error { return result.err })...); err != nil {
		return model.Snapshot{}, err
	}
	for _, result := range results {
		in.Polls[result.trigger] = model.Poll{Started: result.started, OK: true, Items: result.items}
	}
	return in, nil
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
	trigger    string
	started    time.Time
	generation int // of the configuration
	items      []model.Item
	err        error
}

func (l *Loop) poll(ctx context.Context, trigger model.Trigger) pollResult {
	result := pollResult{trigger: trigger.Name, started: now()}
	result.items, result.err = l.trigger.Poll(ctx, trigger)
	if result.err == nil {
		result.items, result.err = matching(result.items, trigger.Filter)
	}
	setLabels(result.items, trigger)
	return result
}

// matching drops the items that the filter does not want. A mistake in the filter fails the poll:
// without the item its rules would forget it, and with it they could start work that nobody wants.
func matching(items []model.Item, filter model.Condition) ([]model.Item, error) {
	if filter == nil {
		return items, nil
	}
	wanted := make([]model.Item, 0, len(items))
	for _, item := range items {
		matches, err := filter.Match(item)
		if err != nil {
			return nil, fmt.Errorf("filter: %s: %w", item.Label(), err)
		}
		if matches {
			wanted = append(wanted, item)
		}
	}
	return wanted, nil
}

// setLabels writes what is only for people, so a mistake in it never stops the work.
func setLabels(items []model.Item, trigger model.Trigger) {
	set := func(label *string, from model.Template, item model.Item) {
		if from == nil {
			return
		}
		if text, err := from.Render(item, ""); err == nil && text != "" {
			*label = text
		}
	}
	for index, item := range items {
		set(&items[index].Name, trigger.ItemName, item)
		set(&items[index].Type, trigger.ItemType, item)
		set(&items[index].Parent, trigger.Parent, item)
	}
}

// now has no monotonic clock, so the time that the computer sleeps counts.
func now() time.Time { return time.Now().Round(0) }

func newSessionError(err error) error { return fmt.Errorf("start the loop: %w", err) }
