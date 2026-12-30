package engine

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/testing/mock"
)

// interactive is a rule for an open session that ends when the item is done.
func interactive() model.Rule {
	open := rule("first")
	open.Interactive, open.Timeout, open.DoneWhen = true, 0, doneWhen
	return open
}

func finished(id, key string) model.Item { return item(id, fields{Key: key, When: true, Done: true}) }

func stops(decision model.Decision) []string {
	var reasons []string
	for _, action := range decision.Actions {
		if action.Kind == model.ActionStop {
			reasons = append(reasons, action.RunID+" "+action.Reason)
		}
	}
	return reasons
}

func TestNormalEnd(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	decision := w.exit(0)
	assert.Empty(t, decision.Actions)
	entry := decision.State.Entries["first"]["a"]
	assert.Equal(t, []string{"1"}, entry.Done)
	assert.Equal(t, 1, entry.Finished)
	assert.True(t, decision.State.Handled["run0"])
	assert.Equal(t, w.Now, decision.State.LastEnd["a"])
	assert.Empty(t, w.poll(wanted("a", "1")).decide().Actions)
}

func TestRetries(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	for _, pause := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute} {
		require.Len(t, starts(w.decide()), 1)
		assert.Empty(t, w.exit(1).Actions)
		ended := w.Now
		decision := w.poll(wanted("a", "1")).decide()
		assert.Empty(t, decision.Actions)
		assert.Equal(t, model.VerdictRetry, verdict(t, decision, "first", "a").State)
		w.Now = ended.Add(pause - time.Second)
		assert.Empty(t, w.decide().Actions, pause)
		w.Now = ended.Add(pause)
	}
	require.Len(t, starts(w.decide()), 1)
	decision := w.exit(1)
	assert.Equal(t, []string{"first/a"}, kinds(decision, model.ActionStuck))
	assert.Contains(t, decision.Actions[0].Reason, "failed 4 times")
	assert.Contains(t, decision.Actions[0].Reason, "exit 1")

	decision = w.pass(24 * time.Hour).poll(wanted("a", "1")).decide()
	assert.Empty(t, decision.Actions)
	assert.Contains(t, verdict(t, decision, "first", "a").Why, "failed 4 times")
}

func TestLastPauseRepeats(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.Config.RetryPauses = []time.Duration{time.Minute}
	for range 3 {
		require.Len(t, starts(w.decide()), 1)
		w.exit(1)
		w.pass(time.Minute).poll(wanted("a", "1"))
	}
	assert.Len(t, starts(w.decide()), 1)
}

func TestLostRunIsFailure(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	entry := w.end(model.RunStatus{State: model.RunLost}).State.Entries["first"]["a"]
	assert.Equal(t, 1, entry.Failures)
	assert.Empty(t, entry.Done)
}

func TestStuckEndsOnNewKey(t *testing.T) {
	never := rule("first")
	never.Retries = 0
	w := newWorld(never).poll(wanted("a", "1"))
	w.decide()
	require.Len(t, kinds(w.exit(1), model.ActionStuck), 1)
	assert.Len(t, starts(w.poll(wanted("a", "2")).decide()), 1)

	w.exit(1)
	w.poll(item("a", fields{Key: "2"})).decide()
	assert.Len(t, starts(w.poll(wanted("a", "2")).decide()), 1, "when was false in between")
}

func TestCommentDuringRun(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "c1"))
	w.decide()
	assert.Empty(t, w.poll(wanted("a", "c2")).decide().Actions)
	w.exit(0)
	decision := w.poll(wanted("a", "c2")).decide()
	require.Len(t, starts(decision), 1)
	assert.Equal(t, "c2", decision.Actions[0].Key)
	w.exit(0)
	assert.Empty(t, w.poll(wanted("a", "c2")).decide().Actions)
}

func TestDoneWhen(t *testing.T) {
	w := newWorld(interactive()).poll(wanted("a", "1"))
	w.decide()
	assert.Contains(t, verdict(t, w.decide(), "first", "a").Why, "done when: condition")

	w.poll(finished("a", "1"))
	since := w.Now
	assert.Empty(t, w.decide().Actions)
	w.Now = since.Add(3*time.Minute - time.Second)
	assert.Empty(t, w.decide().Actions)
	w.Now = since.Add(3 * time.Minute)
	assert.Equal(t, []string{"run0 done"}, stops(w.decide()))

	entry := w.exit(129).State.Entries["first"]["a"]
	assert.Equal(t, []string{"1"}, entry.Done)
	assert.Equal(t, 1, entry.Finished)
	assert.Zero(t, entry.Failures)
	assert.Zero(t, entry.DoneAt)
	assert.Empty(t, w.poll(finished("a", "1")).decide().Actions)
}

func TestDoneWhenStaysSet(t *testing.T) {
	w := newWorld(interactive()).poll(wanted("a", "1"))
	w.decide()
	w.poll(finished("a", "1")).decide()
	assert.Empty(t, w.poll(wanted("a", "1")).decide().Actions)
	assert.NotEmpty(t, stops(w.pass(3*time.Minute).decide()))
}

func TestDoneWhenAndItemGone(t *testing.T) {
	w := newWorld(interactive()).poll(wanted("a", "1"))
	w.decide()
	w.poll(finished("a", "1")).decide()
	w.poll().decide()
	assert.NotEmpty(t, stops(w.pass(3*time.Minute).decide()))
	assert.Equal(t, []string{"1"}, w.exit(0).State.Entries["first"]["a"].Done)
}

func TestDoneWhenAlreadyTrue(t *testing.T) {
	decision := newWorld(interactive()).poll(finished("a", "1")).decide()
	assert.Empty(t, decision.Actions)
	assert.Equal(t, model.VerdictDone, verdict(t, decision, "first", "a").State)
}

func TestClosedTooEarly(t *testing.T) {
	w := newWorld(interactive()).poll(wanted("a", "1"))
	w.decide()
	w.exit(0)
	decision := w.poll(wanted("a", "1")).decide()
	assert.Empty(t, decision.Actions)
	assert.Equal(t, 1, decision.State.Entries["first"]["a"].Failures)
	assert.Equal(t, 1, w.decide().State.Entries["first"]["a"].Failures, "counted once")
	assert.Len(t, starts(w.pass(time.Minute).decide()), 1)
}

func TestExitJustBeforePoll(t *testing.T) {
	w := newWorld(interactive()).poll(wanted("a", "1"))
	w.decide()
	w.exit(0)
	entry := w.poll(finished("a", "1")).decide().State.Entries["first"]["a"]
	assert.Equal(t, []string{"1"}, entry.Done)
	assert.Zero(t, entry.Failures)
	assert.False(t, entry.Unclear)
}

func TestUnclearWithWhenFalse(t *testing.T) {
	w := newWorld(interactive()).poll(wanted("a", "1"))
	w.decide()
	w.exit(0)
	entry := w.poll(item("a", fields{Key: "1", Done: true})).decide().State.Entries["first"]["a"]
	assert.Equal(t, 1, entry.Finished)
	assert.Zero(t, entry.Failures)
}

func TestTimeout(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	assert.Empty(t, stops(w.pass(time.Hour-time.Second).decide()))
	assert.Equal(t, []string{"run0 timeout"}, stops(w.pass(time.Second).decide()))
	assert.Equal(t, 1, w.exit(0).State.Entries["first"]["a"].Failures)

	w = newWorld(interactive()).poll(wanted("a", "1"))
	w.decide()
	assert.Empty(t, w.pass(48*time.Hour).decide().Actions)
}

func TestTimeoutWithoutAPoll(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.Polls = map[string]model.Poll{}
	assert.Equal(t, []string{"run0 timeout"}, stops(w.pass(time.Hour).decide()))
}

func TestTimeoutIsFromTheRun(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.Config.Rules[0].Timeout = 10 * time.Minute
	assert.Empty(t, stops(w.pass(11*time.Minute).decide()))
}

func TestTimeoutWithDoneWhen(t *testing.T) {
	limited := interactive()
	limited.Timeout = time.Hour
	w := newWorld(limited).poll(wanted("a", "1"))
	w.decide()
	w.pass(time.Hour).decide()
	entry := w.exit(143).State.Entries["first"]["a"]
	assert.Equal(t, 1, entry.Failures, "a timeout is a failure at once")
	assert.False(t, entry.Unclear)
	assert.False(t, entry.TimedOut)
}

func TestStartFailed(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	action := w.engine.Decide(w.Snapshot).Actions[0]
	w.State = w.engine.Decide(w.Snapshot).State

	decision := w.engine.StartFailed(w.Snapshot, action, "no workdir", false)
	assert.Empty(t, decision.Actions)
	w.State = decision.State
	assert.Contains(t, verdict(t, w.decide(), "first", "a").Why, "no workdir")
	assert.Len(t, starts(w.pass(time.Minute).decide()), 1)
}

func TestStartFailedFinal(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	first := w.engine.Decide(w.Snapshot)
	w.State = first.State
	decision := w.engine.StartFailed(w.Snapshot, first.Actions[0], "unsafe", true)
	require.Equal(t, []string{"first/a"}, kinds(decision, model.ActionStuck))
	assert.Equal(t, "unsafe", decision.Actions[0].Reason)
	w.State = decision.State
	assert.Empty(t, w.pass(time.Hour).poll(wanted("a", "1")).decide().Actions)
	assert.Len(t, starts(w.poll(wanted("a", "2")).decide()), 1)
}

func TestRemovedRule(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.Config.Rules = nil
	decision := w.pass(time.Hour).decide()
	assert.Equal(t, []string{"run0 timeout"}, stops(decision))
	assert.Equal(t, "first", decision.Actions[0].Rule.Name)
	assert.True(t, w.exit(143).State.Handled["run0"])
}

func TestGoneSessionDoesNotBlockTheRule(t *testing.T) {
	rule := interactive()
	rule.MaxParallel = 1
	w := newWorld(rule)
	require.Len(t, starts(w.poll(wanted("a", "k"), wanted("b", "k")).decide()), 1)
	assert.Empty(t, starts(w.pass(time.Minute).poll(wanted("a", "k"), wanted("b", "k")).decide()))
	decision := w.pass(time.Minute).poll(wanted("b", "k")).decide()
	assert.Len(t, starts(decision), 1, "a was closed on the web, its session stays open")
	assert.Empty(t, stops(decision), "a person may still use it")
}

func TestRetry(t *testing.T) {
	entries := func() map[string]map[string]model.Entry {
		return map[string]map[string]model.Entry{"first": {
			"failed": {Done: []string{"k0"}, Key: "k1", Failures: 4, LastFailure: "exit 1", RetryAt: t0, Finished: 2, Stuck: "failed 4 times"},
			"max":    {Done: []string{"k0"}, Key: "k1", Finished: 2, Stuck: "max_runs reached", StuckOnMax: true},
			"fine":   {Key: "k1", Failures: 1, LastFailure: "exit 1", RetryAt: t0, Finished: 1},
		}}
	}
	w := newWorld(rule("first"))
	w.State = model.State{Entries: entries()}
	retry := func(rule, item string) model.State {
		return w.engine.Retry(w.Snapshot, model.Request{Rule: rule, ItemID: item}).State
	}
	assert.Equal(t, model.Entry{Done: []string{"k0"}, Key: "k1", Finished: 2}, retry("first", "failed").Entries["first"]["failed"])
	assert.Equal(t, model.Entry{Done: []string{"k0"}, Key: "k1"}, retry("first", "max").Entries["first"]["max"])
	for _, request := range [][2]string{{"first", "fine"}, {"first", "gone"}, {"nope", "failed"}} {
		assert.Equal(t, entries(), retry(request[0], request[1]).Entries, request)
	}
	assert.Equal(t, entries(), w.State.Entries, "the input is not changed")
}

func (w *world) force(rule, item string) *world {
	w.State = w.engine.Retry(w.Snapshot, model.Request{Rule: rule, ItemID: item, Force: true}).State
	return w
}

func TestForceStartsAnyState(t *testing.T) {
	slow, broken := rule("slow"), rule("broken")
	slow.Settle = time.Hour
	broken.When = mock.Condition(func(model.Item) (bool, error) { return false, errors.New("no field x") })
	unwanted := item("a", fields{Key: "1"})
	for name, test := range map[string]struct {
		rule  model.Rule
		item  model.Item
		entry model.Entry
		state model.VerdictState
	}{
		"settling": {slow, wanted("a", "1"), model.Entry{}, model.VerdictSettling},
		"waiting":  {rule("work"), unwanted, model.Entry{}, model.VerdictWaits},
		"mistake":  {broken, wanted("a", "1"), model.Entry{}, model.VerdictError},
		"done":     {rule("work"), wanted("a", "1"), model.Entry{Done: []string{"1"}, Key: "1", KeySince: t0, Finished: 1}, model.VerdictDone},
		"retry":    {rule("work"), wanted("a", "1"), model.Entry{Key: "1", KeySince: t0, Failures: 1, RetryAt: t0.Add(time.Hour)}, model.VerdictRetry},
		"stuck":    {rule("work"), wanted("a", "1"), model.Entry{Key: "1", KeySince: t0, Failures: 4, Stuck: "failed"}, model.VerdictStuck},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(test.rule)
			w.State.Entries = map[string]map[string]model.Entry{test.rule.Name: {"a": test.entry}}
			before := w.poll(test.item).decide()
			if test.state == model.VerdictWaits {
				assert.Contains(t, []model.VerdictState{model.VerdictWaits, model.VerdictNoMatch}, before.Verdicts[0].State)
			} else {
				assert.Equal(t, test.state, before.Verdicts[0].State)
			}
			require.Empty(t, starts(before))

			decision := w.force(test.rule.Name, "a").decide()
			assert.Equal(t, []string{test.rule.Name + "/a"}, starts(decision))
			entry := w.State.Entries[test.rule.Name]["a"]
			assert.False(t, entry.Forced)
			assert.Empty(t, entry.Done)
			assert.Empty(t, entry.Stuck)

			w.force(test.rule.Name, "a")
			w.exit(0)
			assert.Empty(t, starts(w.poll(test.item).decide()), "once, also when it is asked again while it runs")
		})
	}
}

func TestForceWaitsForAFreeSlot(t *testing.T) {
	w := newWorld(rule("work")).poll(wanted("a", "1"), item("b", fields{Key: "1"}))
	require.Equal(t, []string{"work/a"}, starts(w.decide()))
	decision := w.force("work", "b").decide()
	assert.Equal(t, model.VerdictLimit, verdict(t, decision, "work", "b").State)
	w.exit(0)
	assert.Equal(t, []string{"work/b"}, starts(w.poll(wanted("a", "1"), item("b", fields{Key: "1"})).decide()))
}

func TestForceStartsTheCountForMaxRunsAnew(t *testing.T) {
	limited := rule("work")
	limited.MaxRuns = 1
	w := newWorld(limited).poll(wanted("a", "1"))
	w.decide()
	w.exit(0)
	assert.Equal(t, []string{"work/a"}, starts(w.poll(wanted("a", "1")).force("work", "a").decide()))
	assert.Zero(t, w.State.Entries["work"]["a"].Finished)
}

func TestForceIgnoresWhatItCannotStart(t *testing.T) {
	w := newWorld(rule("work"), rule("other")).poll(wanted("a", "1"))
	w.decide()
	before := w.State
	w.force("work", "a").force("other", "a").force("work", "gone").force("nope", "a")
	assert.Equal(t, before.Entries, w.State.Entries)
}

func TestForceWithDoneWhenThatIsTrueAlready(t *testing.T) {
	session := rule("work")
	session.DoneWhen = doneWhen
	done, open := item("a", fields{Key: "1", When: true, Done: true}), wanted("a", "1")
	w := newWorld(session).poll(done)
	require.Empty(t, starts(w.decide()))
	require.Len(t, starts(w.force("work", "a").decide()), 1)

	w.poll(done).decide()
	assert.Empty(t, w.poll(done).pass(10*time.Minute).decide().Actions, "it says nothing about this run")
	ended := *w
	ended.exit(0)
	ended.poll(done).decide()
	assert.Equal(t, []string{"1"}, ended.State.Entries["work"]["a"].Done, "the end of the command finishes it")

	w.poll(open).decide()
	w.poll(done).decide()
	actions := w.pass(3 * time.Minute).decide().Actions
	require.Len(t, actions, 1)
	assert.Equal(t, "done", actions[0].Reason, "it was false in between")
}
