package engine

import (
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/testing/mock"
)

func (w *world) act(request model.Request) model.Decision {
	decision := w.engine.Act(w.Snapshot, request)
	w.State = decision.State
	return decision
}

func marked(decision model.Decision) []string {
	return lo.Map(decision.Verdicts, func(verdict model.Verdict, _ int) string { return verdict.Rule + "/" + verdict.ItemID })
}

func TestMarkAllAsDone(t *testing.T) {
	slow, last := rule("slow"), rule("last")
	slow.Settle = time.Hour
	last.Results = true
	last.When = mock.Condition(func(item model.Item) (bool, error) { return item.Runs["slow"].OK, nil })
	w := newWorld(slow, last).poll(wanted("a", "1"), wanted("stuck", "1"), item("b", fields{Key: "1"}))
	w.State.Entries = map[string]map[string]model.Entry{"slow": {"stuck": {Key: "1", KeySince: t0, Stuck: "failed"}}}

	decision := w.act(model.Request{Act: model.ActDone, All: true})
	assert.Equal(t, []string{"slow/a", "last/a"}, marked(decision), "also what the end of the first one would start")
	assert.Empty(t, w.pass(2*time.Hour).poll(wanted("a", "1"), wanted("stuck", "1")).decide().Actions)
	assert.Zero(t, w.State.Entries["slow"]["a"].Finished, "max_runs counts only runs")
	assert.Equal(t, model.VerdictStuck, verdict(t, w.decide(), "slow", "stuck").State)
	w.poll(wanted("a", "2")).decide()
	assert.Equal(t, []string{"slow/a"}, starts(w.pass(time.Hour).decide()), "a new version")
}

func TestMarkOneAsDone(t *testing.T) {
	w := newWorld(rule("first"), rule("second")).poll(wanted("a", "1"), wanted("b", "1"))
	w.Config.Rules[0].Retries = 0
	w.decide()
	assert.Equal(t, []string{"second/a"}, marked(w.act(model.Request{Act: model.ActDone, ItemID: "a"})), "the first one runs")
	w.exit(1)
	w.poll(wanted("a", "1"), wanted("b", "1"))
	assert.Equal(t, []string{"first/a"}, marked(w.act(model.Request{Act: model.ActDone, Rule: "first", ItemID: "a"})), "it was stuck")
	assert.Equal(t, model.VerdictDone, verdict(t, w.decide(), "first", "a").State)
	assert.Empty(t, marked(w.act(model.Request{Act: model.ActDone, ItemID: "gone"})))
}

func TestMarkClosesTheQuestion(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.asks("A or B?")
	w.sent("first", "a").poll(wanted("a", "1"))
	assert.Len(t, marked(w.act(model.Request{Act: model.ActDone, ItemID: "a"})), 1)
	assert.Equal(t, []string{"run0"}, closing(w.State))
	assert.Equal(t, model.VerdictDone, verdict(t, w.decide(), "first", "a").State)
}

func TestSkip(t *testing.T) {
	w := newWorld(rule("first"), rule("second")).poll(wanted("a", "1"))
	w.decide()
	w.act(model.Request{Act: model.ActSkip, ItemID: "a"})
	assert.Equal(t, []string{"run0 skipped"}, stops(w.decide()))
	entry := w.exit(143).State.Entries["first"]["a"]
	assert.Zero(t, entry.Failures)
	assert.Empty(t, entry.Done)
	decision := w.poll(wanted("a", "2")).decide()
	assert.Empty(t, decision.Actions)
	assert.Equal(t, model.VerdictSkipped, verdict(t, decision, "first", "a").State)
	assert.Equal(t, model.VerdictSkipped, verdict(t, decision, "second", "a").State)

	w.poll().decide()
	w.poll().decide()
	w.poll().decide()
	assert.Empty(t, w.poll(wanted("a", "2")).decide().Actions, "also when it left the trigger and came back")
	w.act(model.Request{Act: model.ActUnskip, ItemID: "a"})
	assert.Len(t, starts(w.decide()), 1)

	w.act(model.Request{Act: model.ActSkip, ItemID: "a"})
	assert.Equal(t, []string{"2"}, w.exit(0).State.Entries["first"]["a"].Done, "it came to its end before the stop")
}

func TestSkipClosesQuestions(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.asks("A or B?")
	w.sent("first", "a").act(model.Request{Act: model.ActSkip, ItemID: "a"})
	assert.Equal(t, []string{"run0"}, closing(w.State))
	assert.Empty(t, w.State.Asking())
}

func TestPause(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"), wanted("b", "1"))
	w.Config.Rules[0].MaxParallel = 2
	w.Config.MaxParallel = 1
	w.decide()
	w.act(model.Request{Act: model.ActPause})
	since := w.State.Paused
	w.pass(time.Minute).act(model.Request{Act: model.ActPause})
	assert.Equal(t, since, w.State.Paused)
	assert.Empty(t, stops(w.decide()), "running commands go on")
	w.exit(0)
	decision := w.poll(wanted("a", "1"), wanted("b", "1")).force("first", "b").decide()
	assert.Empty(t, decision.Actions, "also not when a person starts one")
	assert.Equal(t, model.VerdictPaused, verdict(t, decision, "first", "b").State)
	w.act(model.Request{Act: model.ActResume})
	assert.Equal(t, []string{"first/b"}, starts(w.decide()))
}

func TestNoteForTheNextRun(t *testing.T) {
	never := rule("first")
	never.Retries = 0
	w := newWorld(never).poll(wanted("a", "1"))
	w.decide()
	w.exit(1)
	w.State = w.engine.Retry(w.Snapshot, model.Request{Rule: "first", ItemID: "a", Note: "use the other API"}).State
	decision := w.poll(wanted("a", "1")).decide()
	require.Len(t, starts(decision), 1)
	require.Len(t, decision.Actions[0].Said, 1)
	assert.Equal(t, "use the other API", decision.Actions[0].Said[0].Answer)

	w.asks("A or B?")
	w.State = w.engine.Retry(w.Snapshot, model.Request{Rule: "first", ItemID: "a", Force: true, Note: "B"}).State
	decision = w.poll(wanted("a", "1")).decide()
	require.Len(t, starts(decision), 1)
	assert.Equal(t, []string{"use the other API", "B"}, lo.Map(decision.Actions[0].Said, func(said model.Said, _ int) string { return said.Answer }))
}
