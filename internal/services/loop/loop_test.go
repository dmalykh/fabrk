package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/internal/services/engine"
	"github.com/dmalykh/fabrk/testing/mock"
)

const (
	soon  = 5 * time.Second
	quiet = 150 * time.Millisecond // long enough for many ticks
)

// answers is what the trigger prints now.
type answers struct {
	mu    sync.Mutex
	items []model.Item
	err   error
	polls int
}

func (a *answers) set(err error, items ...model.Item) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.items, a.err = items, err
}

func (a *answers) poll(context.Context, model.Trigger) ([]model.Item, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.polls++
	return slices.Clone(a.items), a.err
}

func (a *answers) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.polls
}

type fixture struct {
	answers *answers
	trigger *mock.Trigger
	runner  *mock.Runner
	store   *mock.StateStore
	channel *mock.Channel
	calls   *mock.Calls
	reloads chan model.Reload
	cfg     model.Config
	log     slog.Handler
}

func newFixture(t *testing.T, items ...model.Item) *fixture {
	t.Helper()
	calls := &mock.Calls{}
	f := &fixture{
		answers: &answers{items: items}, calls: calls,
		runner: &mock.Runner{Calls: calls}, store: &mock.StateStore{Calls: calls}, channel: &mock.Channel{},
		reloads: make(chan model.Reload), log: slog.DiscardHandler,
	}
	f.trigger = &mock.Trigger{PollFunc: f.answers.poll}
	f.cfg = model.Config{
		Dir: "/project", MaxParallel: 3, RetryPauses: []time.Duration{20 * time.Millisecond},
		Triggers: []model.Trigger{{Name: "prs", Every: 10 * time.Millisecond}},
		Rules:    []model.Rule{rule(t, "review")},
	}
	return f
}

func rule(t *testing.T, name string) model.Rule {
	t.Helper()
	return model.Rule{
		Name: name, Trigger: "prs", MaxParallel: 5, Retries: 3, Timeout: time.Hour,
		Identity: model.Identity{Name: "writer", Env: map[string]string{"WHO": "me"}},
		Run:      mock.Text("work"), Workdir: mock.Text(t.TempDir()),
		Key: mock.Template(func(item model.Item, _ string) (string, error) { return field(item, "key"), nil }),
	}
}

func item(id string, pairs ...string) model.Item {
	values := map[string]string{}
	for index := 0; index < len(pairs); index += 2 {
		values[pairs[index]] = pairs[index+1]
	}
	raw, err := json.Marshal(values)
	if err != nil {
		panic(err)
	}
	return model.Item{ID: id, Raw: raw}
}

func field(item model.Item, name string) string {
	var values map[string]string
	if err := json.Unmarshal(item.Raw, &values); err != nil {
		panic(err)
	}
	return values[name]
}

func (f *fixture) loop() *Loop {
	return New(slog.New(f.log), f.trigger, f.runner, f.store, engine.New(), f.channel,
		Config{Tick: 5 * time.Millisecond})
}

// run starts the loop and returns a function that ends it.
func (f *fixture) run(t *testing.T) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- f.loop().Run(ctx, f.cfg, f.reloads) }()
	stop = sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-ended:
			assert.NoError(t, err)
		case <-time.After(soon):
			t.Error("the loop does not end")
		}
	})
	t.Cleanup(stop)
	return stop
}

func (f *fixture) events(types ...model.EventType) []string {
	return lo.FilterMap(f.store.Events(), func(event model.Event, _ int) (string, bool) {
		return string(event.Type) + " " + event.Item + " " + event.Reason, len(types) == 0 || slices.Contains(types, event.Type)
	})
}

func (f *fixture) report(t *testing.T) model.Report {
	t.Helper()
	report, err := f.store.LoadReport(t.Context())
	require.NoError(t, err)
	return report
}

func eventually(t *testing.T, condition func() bool, args ...any) {
	t.Helper()
	require.Eventually(t, condition, soon, 2*time.Millisecond, args...)
}

func (f *fixture) waitRuns(t *testing.T, count int) []model.Run {
	t.Helper()
	eventually(t, func() bool { return len(f.runner.Runs()) >= count }, "%d runs", count)
	runs := f.runner.Runs()
	require.Len(t, runs, count)
	return runs
}

func TestStartsAndFinishes(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	f.cfg.Rules[0].Stop = mock.Template(func(_ model.Item, runID string) (string, error) { return "stop " + runID, nil })
	f.run(t)

	run := f.waitRuns(t, 1)[0]
	assert.Regexp(t, `^[a-z0-9]{12}$`, run.ID)
	assert.Equal(t, "stop "+run.ID, run.Stop)
	assert.Equal(t, []string{"review", "writer", "a", "k1", "work"}, []string{run.Rule, run.Identity, run.ItemID, run.Key, run.Command})
	assert.Equal(t, time.Hour, run.Timeout)

	f.runner.End(run.ID, 0)
	eventually(t, func() bool { return slices.Equal(f.store.State().Entries["review"]["a"].Done, []string{"k1"}) })
	time.Sleep(quiet)
	assert.Len(t, f.runner.Runs(), 1)
	assert.Equal(t, []string{"seen a ", "start a run " + run.ID + " as writer", "end a exit 0"}, f.events())
}

func TestAdoptsRunningRun(t *testing.T) {
	f := newFixture(t, item("a", "key", "k2"))
	f.runner.Add(model.Run{ID: "old", Rule: "review", ItemID: "a", Key: "k1"}, model.RunStatus{State: model.RunRunning})
	f.run(t)
	time.Sleep(quiet)
	require.Len(t, f.runner.Runs(), 1)
	f.runner.End("old", 0)
	assert.Equal(t, "k2", f.waitRuns(t, 2)[1].Key)
}

func TestEndedWhileDown(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	f.runner.Add(model.Run{ID: "old", Rule: "review", ItemID: "a", Key: "k1"}, model.RunStatus{State: model.RunExited})
	require.NoError(t, f.store.Save(t.Context(), model.State{Entries: map[string]map[string]model.Entry{"review": {"a": {Key: "k1"}}}}))
	for range 2 {
		stop := f.run(t)
		eventually(t, func() bool { return f.store.State().Entries["review"]["a"].Finished == 1 })
		time.Sleep(quiet)
		stop()
		assert.Equal(t, 1, f.store.State().Entries["review"]["a"].Finished)
		assert.Len(t, f.events(model.EventEnd), 1)
	}
	assert.Len(t, f.runner.Runs(), 1)
}

func TestLockedIsNotAFailure(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	var mu sync.Mutex
	locked := true
	f.runner.StartErr = func(model.Run) error {
		mu.Lock()
		defer mu.Unlock()
		return lo.Ternary[error](locked, fmt.Errorf("%w: run x in /other", core.ErrLocked), nil)
	}
	f.run(t)
	eventually(t, func() bool {
		return slices.ContainsFunc(f.report(t).Verdicts, func(verdict model.Verdict) bool {
			return verdict.State == model.VerdictWaits && strings.Contains(verdict.Why, "/other")
		})
	})
	time.Sleep(quiet)
	assert.Zero(t, f.store.State().Entries["review"]["a"].Failures)
	assert.Len(t, f.events(model.EventReason), 1)
	mu.Lock()
	locked = false
	mu.Unlock()
	f.waitRuns(t, 1)
}

func TestPollFailureStartsNothing(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	f.run(t)
	f.runner.End(f.waitRuns(t, 1)[0].ID, 0)
	eventually(t, func() bool { return f.store.State().Entries["review"]["a"].Finished == 1 })

	f.answers.set(errors.New("no network"))
	eventually(t, func() bool { return f.report(t).Triggers[0].Error == "no network" })
	assert.Equal(t, []string{"a"}, f.report(t).Triggers[0].ItemIDs)
	f.answers.set(nil, item("a", "key", "k1"))
	eventually(t, func() bool { return f.report(t).Triggers[0].Error == "" })
	time.Sleep(quiet)
	assert.Len(t, f.runner.Runs(), 1)
	assert.Empty(t, f.events(model.EventGone))
}

func TestUnsafeItemIsStuck(t *testing.T) {
	f := newFixture(t, item("bad", "key", "k1"), item("good", "key", "k1"))
	f.cfg.Rules[0].Run = mock.Template(func(item model.Item, _ string) (string, error) {
		return "work", lo.Ternary[error](item.ID == "bad", fmt.Errorf("item.title: %w", core.ErrUnsafeValue), nil)
	})
	f.run(t)
	assert.Equal(t, "good", f.waitRuns(t, 1)[0].ItemID)
	eventually(t, func() bool { return len(f.events(model.EventStuck)) > 0 })
	time.Sleep(quiet)
	require.Len(t, f.events(model.EventStuck), 1)
	assert.Contains(t, f.events(model.EventStuck)[0], "item.title")
}

func TestStartErrorIsRetried(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	f.runner.StartErr = func(model.Run) error { return errors.New("the workdir /nope does not exist") }
	f.run(t)
	eventually(t, func() bool { return len(f.events(model.EventStuck)) == 1 })
	assert.Contains(t, f.events(model.EventStuck)[0], "failed 4 times")
	assert.Contains(t, f.events(model.EventStuck)[0], "/nope")
}

func TestStateIsSavedBeforeStart(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	f.run(t)
	f.waitRuns(t, 1)
	calls := f.calls.List()
	assert.Equal(t, "save", calls[slices.Index(calls, "start")-1])
}

func TestStopsADoneRunOnce(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	f.cfg.Rules[0].DoneWhen = mock.Condition(func(item model.Item) (bool, error) { return field(item, "done") == "yes", nil })
	f.run(t)
	run := f.waitRuns(t, 1)[0]
	f.answers.set(nil, item("a", "key", "k1", "done", "yes"))
	eventually(t, func() bool { return f.store.State().Entries["review"]["a"].Finished == 1 })
	assert.Equal(t, []string{run.ID}, f.runner.Stopped())
	assert.Equal(t, []string{"end a done_when is true"}, f.events(model.EventEnd))
}

func TestReload(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"), item("b", "key", "k1", "for", "second"))
	first := mock.Condition(func(item model.Item) (bool, error) { return field(item, "for") == "", nil })
	f.cfg.Rules[0].When = first
	f.run(t)
	f.waitRuns(t, 1)

	changed := f.cfg
	changed.Rules = []model.Rule{f.cfg.Rules[0], rule(t, "second")}
	f.reloads <- model.Reload{Config: changed}
	runs := f.waitRuns(t, 2)
	assert.Equal(t, "second", runs[1].Rule)
	assert.Empty(t, f.runner.Stopped())
	assert.Len(t, f.events(model.EventReload), 1)
}

func TestReloadError(t *testing.T) {
	f := newFixture(t)
	f.run(t)
	f.reloads <- model.Reload{Err: errors.New("rules.hcl:3: wen")}
	eventually(t, func() bool { return f.report(t).ConfigError == "rules.hcl:3: wen" })
	f.answers.set(nil, item("a", "key", "k1"))
	f.waitRuns(t, 1)
	f.reloads <- model.Reload{Config: f.cfg}
	eventually(t, func() bool { return f.report(t).ConfigError == "" })
}

func TestReloadDropsOldPoll(t *testing.T) {
	f := newFixture(t)
	started := make(chan struct{})
	f.trigger.PollFunc = func(ctx context.Context, src model.Trigger) ([]model.Item, error) {
		if src.Command != "old" {
			return []model.Item{item("new", "key", "k")}, nil
		}
		close(started)
		<-ctx.Done()
		return []model.Item{item("old", "key", "k")}, nil
	}
	f.cfg.Triggers[0].Command = "old"
	f.run(t)
	<-started
	changed := f.cfg
	changed.Triggers = []model.Trigger{{Name: "prs", Command: "new", Every: 10 * time.Millisecond}}
	f.reloads <- model.Reload{Config: changed}
	assert.Equal(t, "new", f.waitRuns(t, 1)[0].ItemID)
	time.Sleep(quiet)
	assert.Len(t, f.runner.Runs(), 1)
}

func TestTriggerIsNotPolledTwiceAtOnce(t *testing.T) {
	f := newFixture(t)
	var mu sync.Mutex
	current, most := 0, 0
	f.trigger.PollFunc = func(context.Context, model.Trigger) ([]model.Item, error) {
		mu.Lock()
		current++
		most = max(most, current)
		mu.Unlock()
		time.Sleep(40 * time.Millisecond)
		mu.Lock()
		current--
		mu.Unlock()
		return nil, nil
	}
	f.run(t)
	time.Sleep(2 * quiet)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 1, most)
}

func TestReport(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"), item("b", "key", "k1", "skip", "yes"))
	f.cfg.Rules[0].When = mock.Condition(func(item model.Item) (bool, error) { return field(item, "skip") == "", nil })
	f.cfg.Triggers[0].Every = time.Hour
	f.run(t)
	run := f.waitRuns(t, 1)[0]
	eventually(t, func() bool { return len(f.report(t).Active) == 1 })
	time.Sleep(quiet)

	report := f.report(t)
	assert.Equal(t, run.ID, report.Active[0].ID)
	assert.Equal(t, 3, report.MaxParallel)
	assert.WithinDuration(t, time.Now(), report.Started, soon)
	require.Len(t, report.Triggers, 1)
	trigger := report.Triggers[0]
	assert.Equal(t, []string{"a", "b"}, trigger.ItemIDs)
	assert.Equal(t, []string{"review"}, trigger.Rules)
	assert.WithinDuration(t, time.Now().Add(time.Hour), trigger.Next, soon)
	assert.Equal(t, []model.VerdictState{model.VerdictRunning, model.VerdictNoMatch},
		lo.Map(report.Verdicts, func(verdict model.Verdict, _ int) model.VerdictState { return verdict.State }))
}

// blocked is a rule that waits until the item has no blockers.
func blocked(t *testing.T) model.Rule {
	waiting := rule(t, "review")
	waiting.When = mock.Parts(func(item model.Item) []model.Part {
		blockers := field(item, "blockers")
		return []model.Part{{OK: true, Text: "ready"}, {OK: blockers == "", Text: "blockers = " + blockers}}
	})
	return waiting
}

func TestHistory(t *testing.T) {
	f := newFixture(t, item("a", "key", "k", "blockers", "b c"))
	f.cfg.Rules = []model.Rule{blocked(t)}
	f.run(t)
	eventually(t, func() bool { return len(f.events(model.EventReason)) == 1 })
	time.Sleep(quiet)
	f.answers.set(nil, item("a", "key", "k", "blockers", "b"))
	eventually(t, func() bool { return len(f.events(model.EventReason)) == 2 })
	f.answers.set(nil, item("a", "key", "k"))
	run := f.waitRuns(t, 1)[0]
	f.runner.End(run.ID, 0)
	eventually(t, func() bool { return len(f.events(model.EventEnd)) == 1 })
	f.answers.set(nil)
	eventually(t, func() bool { return len(f.events(model.EventGone)) == 1 })
	assert.Equal(t, []string{
		"seen a ", "reason a waits: blockers = b c", "reason a waits: blockers = b", "start a run " + run.ID + " as writer", "end a exit 0", "gone a ",
	}, f.events())
}

func TestHistoryHasNoUnwantedItems(t *testing.T) {
	f := newFixture(t, item("a", "key", "k"))
	f.cfg.Rules[0].When = mock.Condition(func(model.Item) (bool, error) { return false, nil })
	f.run(t)
	eventually(t, func() bool { return len(f.report(t).Verdicts) == 1 })
	time.Sleep(quiet)
	assert.Equal(t, []string{"seen a "}, f.events())
}

func TestHistoryAfterRestart(t *testing.T) {
	f := newFixture(t, item("a", "key", "k", "blockers", "b"))
	f.cfg.Rules = []model.Rule{blocked(t)}
	stop := f.run(t)
	eventually(t, func() bool { return len(f.report(t).Verdicts) == 1 })
	stop()
	before := f.events()
	polls := f.answers.count()
	f.run(t)
	eventually(t, func() bool { return f.answers.count() > polls+2 })
	assert.Equal(t, before, f.events())
}

func TestPlanStartsNothing(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"), item("b", "key", "k1", "skip", "yes"))
	f.cfg.Rules[0].When = mock.Condition(func(item model.Item) (bool, error) { return field(item, "skip") == "", nil })
	verdicts, err := f.loop().Plan(t.Context(), f.cfg)
	require.NoError(t, err)
	assert.Equal(t, []model.VerdictState{model.VerdictStart, model.VerdictNoMatch},
		lo.Map(verdicts, func(verdict model.Verdict, _ int) model.VerdictState { return verdict.State }))
	assert.Empty(t, f.calls.List())
	assert.Empty(t, f.events())

	f.answers.set(errors.New("no network"))
	_, err = f.loop().Plan(t.Context(), f.cfg)
	assert.ErrorContains(t, err, "no network")
}

func TestLostRunIsClosed(t *testing.T) {
	f := newFixture(t, item("a", "key", "k"))
	f.cfg.Rules[0].Stop = mock.Text("close the session")
	f.cfg.RetryPauses = []time.Duration{time.Hour}
	f.run(t)
	run := f.waitRuns(t, 1)[0]
	f.runner.Lose(run.ID)
	eventually(t, func() bool { return len(f.runner.Stopped()) == 1 }, "its session may still be open")
	assert.Equal(t, []string{run.ID}, f.runner.Stopped())
}

func TestStateFileDeleted(t *testing.T) {
	f := newFixture(t, item("a", "key", "k"), item("b", "key", "k"))
	f.cfg.Rules[0].Retries = 0
	f.runner.Add(model.Run{ID: "good", Rule: "review", ItemID: "a", Key: "k"}, model.RunStatus{State: model.RunExited})
	f.runner.Add(model.Run{ID: "bad", Rule: "review", ItemID: "b", Key: "old"}, model.RunStatus{State: model.RunExited, Code: 1})
	f.run(t)
	runs := f.waitRuns(t, 3)
	assert.Equal(t, "b", runs[2].ItemID, "a is done, b may try again")
	time.Sleep(quiet)
	assert.Len(t, f.runner.Runs(), 3)
	assert.Empty(t, f.events(model.EventStuck, model.EventEnd), "old ends are not reported again")
}

func TestHistoryShowsAChangedReason(t *testing.T) {
	f := newFixture(t, item("a", "key", "k", "blockers", "b c"))
	f.cfg.Rules[0].When = mock.Parts(func(item model.Item) []model.Part {
		return []model.Part{{OK: field(item, "blockers") == "", Text: "blockers = " + field(item, "blockers")}}
	})
	f.run(t)
	eventually(t, func() bool { return len(f.report(t).Verdicts) == 1 })
	assert.Equal(t, []string{"seen a "}, f.events())
	f.answers.set(nil, item("a", "key", "k", "blockers", "b"))
	eventually(t, func() bool { return len(f.events()) == 2 })
	assert.Contains(t, f.events()[1], "blockers = b")
}

// lines collects the log without the time, for example "start item=a rule=review reason=x".
type lines struct {
	mu   sync.Mutex
	text []string
}

func (l *lines) Enabled(context.Context, slog.Level) bool { return true }
func (l *lines) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *lines) WithGroup(string) slog.Handler            { return l }

func (l *lines) Handle(_ context.Context, record slog.Record) error {
	line := []string{record.Message}
	record.Attrs(func(attr slog.Attr) bool {
		line = append(line, attr.Value.String())
		return true
	})
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text = append(l.text, strings.Join(line, " | "))
	return nil
}

func (l *lines) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.text)
}

func named(item model.Item, name string) model.Item {
	item.Name = name
	return item
}

func TestLogShowsWhatHappens(t *testing.T) {
	log := &lines{}
	waiting := named(item("https://b", "key", "k", "blockers", "x"), "repo#2")
	f := newFixture(t, named(item("https://a", "key", "k"), "repo#1"), waiting)
	f.log = log
	f.cfg.Rules = []model.Rule{blocked(t)}
	f.run(t)
	first := f.waitRuns(t, 1)[0]
	f.runner.End(first.ID, 0)
	eventually(t, func() bool { return len(log.all()) >= 3 })

	f.answers.set(nil, waiting, named(item("https://c", "key", "k"), "repo#3"))
	second := f.waitRuns(t, 2)[1]
	f.runner.End(second.ID, 1)
	eventually(t, func() bool { return len(log.all()) >= 7 })
	third := f.waitRuns(t, 3)[2]
	eventually(t, func() bool { return len(log.all()) >= 8 })

	got := log.all()[:8]
	assert.Equal(t, []string{
		"trigger | prs | 2 items: 1 starting, 1 waiting",
		"start | repo#1 | review | as writer, run " + first.ID,
		"end | repo#1 | review | 0s",
		"new | repo#3",
		"start | repo#3 | review | as writer, run " + second.ID,
		"failed | repo#3 | review | exit 1 after 0s, run " + second.ID,
	}, got[:6])
	assert.Contains(t, got[6], "queued | repo#3 | review | retries at ")
	assert.Equal(t, "start | repo#3 | review | as writer, run "+third.ID, got[7])
}

func TestLogSaysSettlingOnce(t *testing.T) {
	log := &lines{}
	f := newFixture(t)
	f.log = log
	f.cfg.Rules[0].Settle = time.Hour
	f.run(t)
	eventually(t, func() bool { return len(log.all()) == 1 })
	f.answers.set(nil, item("a", "key", "k1"))
	time.Sleep(quiet)
	f.answers.set(nil, item("a", "key", "k2"))
	eventually(t, func() bool { return len(log.all()) == 4 })
	time.Sleep(quiet)
	got := log.all()
	require.Len(t, got, 4)
	assert.Equal(t, []string{"trigger | prs | no items", "new | a"}, got[:2])
	for _, line := range got[2:] {
		assert.Contains(t, line, "settling | a | review | settles until ")
	}
}

func TestLogCountsFirstPoll(t *testing.T) {
	log := &lines{}
	f := newFixture(t, item("a", "key", "k"), item("b", "key", "k"), item("c", "key", "k"))
	f.log = log
	f.cfg.MaxParallel = 1
	f.run(t)
	f.waitRuns(t, 1)
	time.Sleep(quiet)
	got := log.all()
	require.Len(t, got, 2)
	assert.Equal(t, "trigger | prs | 3 items: 1 starting, 2 queued", got[0])
}

func TestLogCountsSettlingItems(t *testing.T) {
	log := &lines{}
	f := newFixture(t, item("a", "key", "k"), item("b", "key", "k"))
	f.log = log
	f.cfg.Rules[0].Settle = time.Hour
	f.run(t)
	eventually(t, func() bool { return len(log.all()) == 1 })
	assert.Equal(t, "trigger | prs | 2 items: 2 settling", log.all()[0])
}

func TestLogSaysMistakeOnce(t *testing.T) {
	log := &lines{}
	f := newFixture(t, item("a"), item("b"))
	f.log = log
	f.cfg.Rules[0].When = mock.Condition(func(model.Item) (bool, error) { return false, errors.New("no field x") })
	f.run(t)
	time.Sleep(quiet)
	assert.Equal(t, []string{"trigger | prs | 2 items: 2 with a mistake", "error | a | review | when: no field x"}, log.all())
}

func TestItemName(t *testing.T) {
	f := newFixture(t, named(item("a", "key", "k", "title", "short"), "from the driver"), named(item("b", "key", "k"), "from the driver"))
	f.cfg.Triggers[0].ItemName = mock.Template(func(item model.Item, _ string) (string, error) {
		if title := field(item, "title"); title != "" {
			return title, nil
		}
		return "", errors.New("no title")
	})
	f.run(t)
	runs := f.waitRuns(t, 2)
	assert.Equal(t, []string{"short", "from the driver"}, []string{runs[0].Label(), runs[1].Label()}, "a name never stops the work")
	eventually(t, func() bool { return len(f.report(t).Verdicts) == 2 })
	assert.Equal(t, "short", f.report(t).Verdicts[0].Label())
}

func TestReportHasParents(t *testing.T) {
	byDriver := item("c", "key", "k1")
	byDriver.Parent = "a"
	f := newFixture(t, item("a", "key", "k1"), item("b", "key", "k1"), byDriver)
	f.cfg.Triggers[0].Parent = mock.Template(func(item model.Item, _ string) (string, error) {
		if item.ID != "b" {
			return "", errors.New("no field parent_id")
		}
		return "a", nil
	})
	f.run(t)
	eventually(t, func() bool { return len(f.report(t).Parents) > 0 })
	assert.Equal(t, map[string]string{"b": "a", "c": "a"}, f.report(t).Parents, "one from the configuration, one from the driver")
	f.waitRuns(t, 3)

	f.answers.set(nil, item("a", "key", "k1"))
	eventually(t, func() bool { return len(f.report(t).Parents) == 0 })
}

func TestReportHasTitlesAndRules(t *testing.T) {
	number := model.Item{ID: "c", Raw: json.RawMessage(`{"title":7,"key":"k"}`)}
	f := newFixture(t, item("a", "key", "k1", "title", "Fix it", "url", "https://x/a"), item("b", "key", "k1"), number)
	f.cfg.Rules[0].Key = nil
	f.cfg.Rules[0].Text = model.RuleText{When: []string{"item.ready"}, Run: "echo"}
	f.cfg.Triggers[0].ItemType = mock.Template(func(item model.Item, _ string) (string, error) { return "type " + item.ID, nil })
	f.run(t)
	eventually(t, func() bool { return len(f.report(t).Titles) > 0 })
	assert.Equal(t, map[string]string{"a": "https://x/a"}, f.report(t).Links)
	assert.Equal(t, map[string]string{"a": "type a", "b": "type b", "c": "type c"}, f.report(t).Types)
	assert.Regexp(t, "^type [abc]$", f.waitRuns(t, 3)[0].ItemType)
	assert.Equal(t, map[string]string{"a": "Fix it"}, f.report(t).Titles)
	assert.Equal(t, []model.RuleReport{{
		Name: "review", Trigger: "prs", Identity: "writer", Text: f.cfg.Rules[0].Text, Timeout: time.Hour, Retries: 3, MaxParallel: 5,
	}}, f.report(t).Rules)

	f.answers.set(nil, item("b", "key", "k1", "title", "Later"))
	eventually(t, func() bool { return f.report(t).Titles["b"] == "Later" && f.report(t).Titles["a"] == "" })
}

func TestRetryStartsStuckItem(t *testing.T) {
	log := &lines{}
	f := newFixture(t, item("a", "key", "k1"))
	f.log = log
	f.cfg.Rules[0].Retries = 0
	f.cfg.Triggers[0].Every = time.Hour // the retry itself asks for a new poll
	f.run(t)
	f.runner.End(f.waitRuns(t, 1)[0].ID, 1)
	eventually(t, func() bool { return len(f.events(model.EventStuck)) == 1 })
	time.Sleep(quiet)
	require.Len(t, f.runner.Runs(), 1)

	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Rule: "review", ItemID: "a"}))
	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Rule: "review", ItemID: "nope"}))
	f.waitRuns(t, 2)
	assert.Equal(t, []string{"retry a "}, f.events(model.EventRetry))
	assert.Contains(t, log.all(), "retry | a | review")
}

func TestReportHasTheSettingsOfATrigger(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	trigger := &f.cfg.Triggers[0]
	trigger.Driver, trigger.Identity.Name, trigger.Text = "shop", "me", []model.Setting{{Name: "query", Text: "q"}}
	f.run(t)
	eventually(t, func() bool { return len(f.report(t).Triggers) == 1 })
	got := f.report(t).Triggers[0]
	assert.Equal(t, "shop me", got.Driver+" "+got.Identity)
	assert.Equal(t, 10*time.Millisecond, got.Every)
	assert.Equal(t, []model.Setting{{Name: "query", Text: "q"}}, got.Text)
}

func TestAskTriggerNow(t *testing.T) {
	f := newFixture(t)
	f.cfg.Triggers[0].Every = time.Hour
	f.cfg.Rules[0].Settle = time.Hour
	f.run(t)
	eventually(t, func() bool { return f.answers.count() == 1 })
	f.answers.set(nil, item("a", "key", "k1"))
	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Trigger: "nope"}))
	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Trigger: "prs"}))
	eventually(t, func() bool { return len(f.report(t).Verdicts) == 1 })
	assert.Equal(t, 2, f.answers.count())
	assert.Equal(t, model.VerdictSettling, f.report(t).Verdicts[0].State, "it is not the same as running a rule now")
	assert.Empty(t, f.events(model.EventNow))
}

func (f *fixture) runNow(t *testing.T, rule string) {
	t.Helper()
	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Rule: rule}))
}

func TestRunNow(t *testing.T) {
	log := &lines{}
	f := newFixture(t, item("a", "key", "k1"))
	f.log = log
	f.cfg.Rules[0].Settle, f.cfg.Rules[0].MaxParallel = time.Hour, 2
	f.cfg.Triggers[0].Every = time.Hour
	f.run(t)
	eventually(t, func() bool { return len(f.report(t).Verdicts) == 1 })

	f.answers.set(nil, item("b", "key", "k1"), item("c", "key", "k1"), item("d", "key", "k1"))
	f.runNow(t, "nope")
	f.runNow(t, "review")
	f.waitRuns(t, 2)
	eventually(t, func() bool { return len(f.events(model.EventNow)) == 1 })
	assert.Equal(t, []string{"now  2 started, 1 waits for a free slot"}, f.events(model.EventNow), "from a new poll, without the pause")
	assert.Equal(t, 2, f.answers.count())
	assert.Contains(t, log.all(), "now | review | 2 started, 1 waits for a free slot")

	f.answers.set(nil)
	f.runNow(t, "review")
	eventually(t, func() bool { return len(f.events(model.EventNow)) == 2 })
	assert.Equal(t, "now  nothing started, there are no items", f.events(model.EventNow)[1])
}

func TestRunNowSaysWhatStaysBehind(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"), item("b", "key", "k1"))
	f.cfg.Rules[0].When = mock.Condition(func(item model.Item) (bool, error) { return item.ID == "b", nil })
	f.cfg.Rules[0].Settle = time.Hour
	f.runner.StartErr = func(model.Run) error { return fmt.Errorf("%w: run x in /other", core.ErrLocked) }
	f.run(t)
	f.runNow(t, "review")
	eventually(t, func() bool { return len(f.events(model.EventNow)) == 1 })
	assert.Equal(t, []string{"now  1 could not start, 1 not ready"}, f.events(model.EventNow))
}

func TestRunNowStartsNothing(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"), item("b", "key", "k1"))
	f.cfg.Rules[0].When = mock.Condition(func(model.Item) (bool, error) { return false, nil })
	f.run(t)
	f.runNow(t, "review")
	eventually(t, func() bool { return len(f.events(model.EventNow)) == 1 })
	assert.Equal(t, []string{"now  nothing started, 2 not ready"}, f.events(model.EventNow))
}

func TestRunNowWithoutTheSource(t *testing.T) {
	f := newFixture(t)
	f.cfg.Triggers[0].Every = time.Hour
	f.answers.set(errors.New("no network, token s3cret"))
	f.run(t)
	eventually(t, func() bool { return f.answers.count() == 1 })
	f.runNow(t, "review")
	eventually(t, func() bool { return len(f.events(model.EventNow)) == 1 })
	assert.Equal(t, []string{"now  the trigger prs cannot be asked"}, f.events(model.EventNow))
	assert.Equal(t, 2, f.answers.count())
}

func TestIdleLoopDecidesNothing(t *testing.T) {
	f := newFixture(t, item("a", "key", "1"))
	f.cfg.Triggers[0].Every = time.Hour
	var looks atomic.Int64
	f.cfg.Rules[0].When = mock.Condition(func(model.Item) (bool, error) {
		looks.Add(1)
		return false, nil
	})
	f.run(t)
	require.Eventually(t, func() bool { return looks.Load() > 0 }, soon, time.Millisecond)
	time.Sleep(quiet)
	before := looks.Load()
	time.Sleep(quiet)
	assert.Equal(t, before, looks.Load(), "nothing changed, so nobody has to look again")
}

func TestRuleSeesAtOnceThatALaterOneGaveUp(t *testing.T) {
	f := newFixture(t, item("a", "key", "1"))
	f.cfg.Triggers[0].Every = time.Hour // so nothing but the decision itself can lead to the next one
	vote, ask := rule(t, "vote"), rule(t, "ask")
	ask.MaxRuns = 1
	vote.Results = true
	vote.When = mock.Condition(func(item model.Item) (bool, error) {
		return item.Runs["ask"].Ended && !item.Runs["ask"].OK, nil
	})
	f.cfg.Rules = []model.Rule{vote, ask}
	f.run(t)
	f.runner.End(f.waitRuns(t, 1)[0].ID, 0)
	eventually(t, func() bool { return f.answers.count() == 2 })

	f.answers.set(nil, item("a", "key", "2"))
	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Trigger: "prs"}))
	assert.Equal(t, "vote", f.waitRuns(t, 2)[1].Rule)
}

func TestResultWithoutAFieldIsAFailure(t *testing.T) {
	f := newFixture(t, item("a", "key", "1"))
	f.cfg.Rules[0].Fields = []string{"route", "note"}
	f.cfg.RetryPauses = []time.Duration{time.Millisecond}
	f.run(t)
	for index, printed := range []string{`"a text"`, `null`, `{"route": 1}`, `{"route": null, "note": 2}`} {
		run := f.waitRuns(t, index+1)[index]
		f.runner.Print(run.ID, printed)
		f.runner.End(run.ID, 0)
	}
	eventually(t, func() bool { return len(f.events(model.EventEnd)) == 4 })
	assert.Equal(t, []string{
		"end a exit 0, its result is not a JSON object with route, note", "end a exit 0, its result is not a JSON object with route, note", "end a exit 0, its result has no note", "end a exit 0",
	}, f.events(model.EventEnd))
	time.Sleep(quiet)
	assert.Len(t, f.runner.Runs(), 4)
	assert.Empty(t, f.store.State().Entries["review"]["a"].Result, "no rule uses it")
}

func TestForceStartsAnItemThatWaits(t *testing.T) {
	log := &lines{}
	f := newFixture(t, item("a", "key", "k1"))
	f.log = log
	f.cfg.Rules[0].When = mock.Condition(func(model.Item) (bool, error) { return false, nil })
	var locked atomic.Bool
	locked.Store(true)
	f.runner.StartErr = func(model.Run) error {
		if locked.Load() {
			return fmt.Errorf("%w: run x in /other", core.ErrLocked)
		}
		return nil
	}
	f.run(t)
	eventually(t, func() bool { return len(f.report(t).Verdicts) == 1 })
	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Rule: "review", ItemID: "a", Force: true}))
	eventually(t, func() bool { return len(f.events(model.EventRetry)) == 1 })
	time.Sleep(quiet)
	require.Empty(t, f.runner.Runs())
	locked.Store(false)
	f.runner.End(f.waitRuns(t, 1)[0].ID, 0)
	time.Sleep(quiet)
	assert.Len(t, f.runner.Runs(), 1, "only once")
	assert.Contains(t, log.all(), "retry | a | review | a person starts it in any state")
}

func TestNotes(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	f.run(t)
	run := f.waitRuns(t, 1)[0]
	assert.Empty(t, f.report(t).Progress)
	f.runner.Note(run.ID, &model.Note{Progress: "step 2 of 5", Session: "s1"})
	eventually(t, func() bool { return f.report(t).Progress[run.ID] == "step 2 of 5" })
	f.runner.Note(run.ID, nil) // it writes the file now
	time.Sleep(quiet)
	assert.Equal(t, "step 2 of 5", f.report(t).Progress[run.ID])
	f.runner.End(run.ID, 1)
	next := f.waitRuns(t, 2)[1]
	assert.Equal(t, "s1", next.Session)
	eventually(t, func() bool { return len(f.report(t).Progress) == 0 })

	f.runner.End(next.ID, 0)
	f.runner.Note(next.ID, &model.Note{NotReady: "no design"})
	eventually(t, func() bool {
		events := f.events(model.EventEnd)
		return len(events) > 1 && events[1] == "end a not ready: no design"
	}, "%v", f.events())
}

func TestActs(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	ctx := t.Context()
	require.NoError(t, f.store.AddRequest(ctx, model.Request{Act: model.ActDone, All: true})) // before the first poll
	f.run(t)
	eventually(t, func() bool { return slices.Equal(f.events(model.EventDone), []string{"done a " + reasonMarked}) })
	time.Sleep(quiet)
	assert.Empty(t, f.runner.Runs())

	f.answers.set(nil, item("a", "key", "k2"))
	run := f.waitRuns(t, 1)[0]
	require.NoError(t, f.store.AddRequest(ctx, model.Request{Act: model.ActSkip, ItemID: "a"}))
	eventually(t, func() bool { return slices.Equal(f.runner.Stopped(), []string{run.ID}) })
	eventually(t, func() bool { return slices.Contains(f.events(model.EventEnd), "end a skipped") })
	eventually(t, func() bool { return len(f.report(t).Skipped) == 1 })
	require.NoError(t, f.store.AddRequest(ctx, model.Request{Act: model.ActPause}))
	require.NoError(t, f.store.AddRequest(ctx, model.Request{Act: model.ActUnskip, ItemID: "a"}))
	eventually(t, func() bool { return !f.report(t).Paused.IsZero() && len(f.report(t).Skipped) == 0 })
	time.Sleep(quiet)
	assert.Len(t, f.runner.Runs(), 1)
	require.NoError(t, f.store.AddRequest(ctx, model.Request{Act: model.ActResume}))
	f.waitRuns(t, 2)
	assert.Equal(t, []string{"skip a ", "pause  ", "unskip a ", "resume  "}, f.events(model.EventSkip, model.EventUnskip, model.EventPause, model.EventResume))
}

func TestPollRequest(t *testing.T) {
	f := newFixture(t)
	f.cfg.Triggers[0].Every = time.Hour
	f.run(t)
	eventually(t, func() bool { return f.answers.count() == 1 })
	require.NoError(t, f.store.AddRequest(t.Context(), model.Request{Act: model.ActPoll}))
	eventually(t, func() bool { return f.answers.count() == 2 })
}

func TestUsageInTheReport(t *testing.T) {
	f := newFixture(t, item("a", "key", "k1"))
	f.cfg.MaxUsage, f.cfg.Rules[0].MaxUsage = 5, 3
	f.run(t)
	run := f.waitRuns(t, 1)[0]
	amount := 3.5
	f.runner.Note(run.ID, &model.Note{Usage: &amount})
	eventually(t, func() bool { return f.report(t).Active != nil })
	time.Sleep(quiet)
	f.runner.End(run.ID, 0)
	eventually(t, func() bool { return f.report(t).Usage == model.UsageReport{Used: 3.5, Max: 5, Runs: 1} })
	assert.Equal(t, model.UsageReport{Used: 3.5, Max: 3, Runs: 1}, f.report(t).Rules[0].Usage)
	f.answers.set(nil, item("a", "key", "k2"))
	eventually(t, func() bool { return f.report(t).Verdicts[0].State == model.VerdictUsage })
	assert.Len(t, f.runner.Runs(), 1)
}
