package engine

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
)

func (w *world) says(note model.Note) model.Decision {
	return w.end(model.RunStatus{State: model.RunExited, Note: &note})
}

func TestNotReadyIsNoFailureAndWaitsLongerEachTime(t *testing.T) {
	limited := rule("first")
	limited.Retries, limited.MaxRuns = 0, 1
	w := newWorld(limited).poll(wanted("a", "1"))
	for _, pause := range []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 16 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
		require.Len(t, starts(w.decide()), 1, pause)
		entry := w.says(model.Note{NotReady: "no design"}).State.Entries["first"]["a"]
		assert.Zero(t, entry.Failures)
		assert.Zero(t, entry.Finished)
		assert.Empty(t, entry.Done)
		ended := w.Now
		decision := w.poll(wanted("a", "1")).decide()
		assert.Empty(t, decision.Actions)
		assert.Equal(t, model.VerdictRetry, verdict(t, decision, "first", "a").State)
		assert.Contains(t, verdict(t, decision, "first", "a").Why, "or when the item changes, not ready: no design")
		assert.Equal(t, ended.Add(pause), decision.Next)
		w.Now = ended.Add(pause)
	}
	require.Len(t, starts(w.decide()), 1)
	w.exit(0)
	assert.Zero(t, w.State.Entries["first"]["a"].NotReady)
	assert.Equal(t, model.VerdictDone, verdict(t, w.poll(wanted("a", "1")).decide(), "first", "a").State)
}

func TestNotReadyStartsWhenTheItemChanges(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.says(model.Note{NotReady: "no design"})
	own := item("a", fields{Key: "1", When: true, Note: "a comment of the run itself"})
	assert.Empty(t, w.poll(own).decide().Actions)
	assert.Empty(t, w.pass(10*time.Minute).poll(own).decide().Actions)
	assert.Len(t, starts(w.poll(item("a", fields{Key: "1", When: true, Note: "a design"})).decide()), 1)

	w.says(model.Note{NotReady: "no design"})
	ended := w.Now
	w.poll(own).decide()
	changed := item("a", fields{Key: "1", When: true, Note: "at once"})
	decision := w.poll(changed).decide()
	assert.Empty(t, decision.Actions, "a field that always changes must not start it at every poll")
	assert.Equal(t, ended.Add(time.Minute), decision.Next)
	assert.Len(t, starts(w.pass(time.Minute).decide()), 1)

	w.says(model.Note{NotReady: "no design"})
	assert.Len(t, starts(w.poll(wanted("a", "2")).decide()), 1, "a new key")
}

func TestNotReadyDoesNotHideDone(t *testing.T) {
	session := rule("first")
	session.DoneWhen = doneWhen
	w := newWorld(session).poll(wanted("a", "1"))
	w.decide()
	w.says(model.Note{NotReady: "no design"})
	assert.Equal(t, model.VerdictRetry, verdict(t, w.poll(wanted("a", "1")).decide(), "first", "a").State)
	assert.Equal(t, model.VerdictDone, verdict(t, w.poll(finished("a", "1")).decide(), "first", "a").State)

	w = newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.says(model.Note{NotReady: "no design"})
	assert.Len(t, starts(w.poll(wanted("a", "1")).force("first", "a").decide()), 1, "a person starts it")
}

func TestSessionGoesToTheNextRun(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	assert.Empty(t, w.decide().Actions[0].Session)
	w.end(model.RunStatus{State: model.RunLost, Note: &model.Note{Session: "s1"}})
	next := w.pass(time.Hour).poll(wanted("a", "2")).decide()
	require.Len(t, starts(next), 1)
	assert.Equal(t, "s1", next.Actions[0].Session, "also for another key, because the work is not finished")

	w.asks("A or B?")
	w.poll(item("a", fields{Key: "2"})).decide()
	w.answers("run0", "A")
	next = w.poll(wanted("a", "2")).decide()
	require.Len(t, starts(next), 1)
	assert.Equal(t, "s1", next.Actions[0].Session, "a question can change the item")

	w.exit(0)
	next = w.poll(wanted("a", "3")).decide()
	require.Len(t, starts(next), 1)
	assert.Empty(t, next.Actions[0].Session)
}

func TestUncertainRunsCanWaitForAPerson(t *testing.T) {
	careful := rule("first")
	careful.Uncertain = model.UncertainStuck
	session := careful
	session.DoneWhen = doneWhen
	for name, test := range map[string]struct {
		rule   model.Rule
		status model.RunStatus
		stuck  bool
	}{
		"killed":                  {careful, model.RunStatus{State: model.RunLost}, true},
		"ended by a signal":       {careful, model.RunStatus{State: model.RunExited, Code: 137}, true},
		"failed":                  {careful, model.RunStatus{State: model.RunExited, Code: 1}, false},
		"killed, done_when":       {session, model.RunStatus{State: model.RunLost}, true},
		"ended early, done_when":  {session, model.RunStatus{State: model.RunExited}, false},
		"killed, but it may":      {rule("first"), model.RunStatus{State: model.RunLost}, false},
		"killed, another command": {rule("first"), model.RunStatus{State: model.RunExited, Code: 143}, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(test.rule).poll(wanted("a", "1"))
			w.decide()
			w.end(test.status)
			state := verdict(t, w.poll(wanted("a", "1")).decide(), "first", "a")
			assert.Equal(t, map[bool]model.VerdictState{true: model.VerdictStuck, false: model.VerdictRetry}[test.stuck], state.State, state.Why)
			if test.stuck {
				assert.Contains(t, state.Why, "nobody knows how far it came")
			}
		})
	}

	w := newWorld(careful).poll(wanted("a", "1"))
	w.decide()
	require.Equal(t, []string{"run0 timeout"}, stops(w.pass(2*time.Hour).decide()))
	assert.Len(t, kinds(w.exit(143), model.ActionStuck), 1)

	w = newWorld(session).poll(wanted("a", "1"))
	w.decide()
	w.end(model.RunStatus{State: model.RunLost})
	assert.Equal(t, model.VerdictDone, verdict(t, w.poll(finished("a", "1")).decide(), "first", "a").State)
}
