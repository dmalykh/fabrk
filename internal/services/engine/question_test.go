package engine

import (
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// asks ends the active run with a question.
func (w *world) asks(text string) model.Decision {
	return w.end(model.RunStatus{State: model.RunExited, Question: text})
}

func (w *world) answers(id, text string) *world {
	w.State = w.engine.Answer(w.Snapshot, model.Answer{ID: id, Text: text}).State
	return w
}

// sent is what the loop does when a channel delivered the question.
func (w *world) sent(rule, id string) *world {
	w.State = w.State.Clone()
	w.State.Entries[rule][id].Questions[0].Channel = "owner"
	return w
}

func closing(state model.State) []string {
	return lo.Map(state.Closing, func(question model.Question, _ int) string { return question.ID })
}

func TestQuestionHoldsTheItemUntilTheAnswer(t *testing.T) {
	w := newWorld(rule("first"), rule("second")).poll(wanted("a", "1"), wanted("b", "1"))
	w.Config.Rules[1].When = nil
	w.poll(wanted("a", "1"))
	w.decide()
	entry := w.asks("A or B?").State.Entries["first"]["a"]
	assert.Empty(t, entry.Done)
	assert.Zero(t, entry.Failures)
	assert.Zero(t, entry.Finished)

	for name, now := range map[string]model.Item{"the same": wanted("a", "1"), "another key": wanted("a", "2"), "when is false": item("a", fields{Key: "1"})} {
		decision := w.poll(now).decide()
		assert.Empty(t, decision.Actions, name)
		assert.Equal(t, model.VerdictAsks, verdict(t, decision, "first", "a").State, name)
		assert.Equal(t, "A or B?", verdict(t, decision, "first", "a").Why, name)
		assert.Equal(t, "first waits for an answer", verdict(t, decision, "second", "a").Why, name)
	}

	assert.Equal(t, w.State, w.engine.Answer(w.Snapshot, model.Answer{ID: "other", Text: "A"}).State)
	w.answers("run0", "A")
	assert.Equal(t, "A", w.State.Entries["first"]["a"].Questions[0].Answer)
	assert.Empty(t, closing(w.State), "no channel knows it")
	decision := w.poll(wanted("a", "1")).decide()
	require.Equal(t, []string{"first/a"}, starts(decision))
	require.Len(t, decision.Actions[0].Said, 1)
	assert.Equal(t, "A or B?", decision.Actions[0].Said[0].Question)
	assert.Equal(t, "A", decision.Actions[0].Said[0].Answer)
}

func TestAnswersOfOneConversation(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.asks("one?")
	w.answers("run0", "1").poll(item("a", fields{Key: "1"})).decide()
	w.poll(wanted("a", "1")).decide()
	require.Len(t, w.Active, 1, "the answer is still there after when was false")
	w.Active[0].ID = "again"
	w.asks("two?")
	w.answers("again", "2").poll(wanted("a", "1"))
	require.Len(t, w.decide().Actions[0].Said, 2)
	w.exit(1)
	w.pass(time.Minute).poll(wanted("a", "1"))
	require.Len(t, w.decide().Actions[0].Said, 2, "a failed run gets them again")
	assert.Empty(t, w.exit(0).State.Entries["first"]["a"].Questions)
	assert.Empty(t, w.poll(wanted("a", "1")).decide().Actions)
}

func TestQuestionNeedsAnEndByItself(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	entry := w.end(model.RunStatus{State: model.RunExited, Code: 1, Question: "?"}).State.Entries["first"]["a"]
	assert.Len(t, entry.Questions, 1, "whatever the exit code")

	w = newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.pass(time.Hour).decide()
	entry = w.asks("?").State.Entries["first"]["a"]
	assert.Empty(t, entry.Questions, "it was stopped")
	assert.Equal(t, 1, entry.Failures)
}

func TestQuestionOfADoneItemIsClosed(t *testing.T) {
	w := newWorld(interactive()).poll(wanted("a", "1"))
	w.decide()
	w.asks("?")
	w.sent("first", "a")
	assert.Equal(t, model.VerdictAsks, verdict(t, w.poll(wanted("a", "1")).decide(), "first", "a").State)
	decision := w.poll(finished("a", "1")).decide()
	assert.Equal(t, model.VerdictDone, verdict(t, decision, "first", "a").State)
	assert.Equal(t, []string{"run0"}, closing(decision.State))
	assert.Empty(t, decision.State.Asking())
}

func TestStartWithoutAnAnswer(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.asks("?")
	w.sent("first", "a")
	w.State = w.engine.Retry(w.Snapshot, model.Request{Rule: "first", ItemID: "a", Force: true}).State
	decision := w.poll(wanted("a", "1")).decide()
	require.Equal(t, []string{"first/a"}, starts(decision))
	assert.Empty(t, decision.Actions[0].Said)
	assert.Equal(t, []string{"run0"}, closing(decision.State))
}

func TestAnswerToAForcedRunStartsItAgain(t *testing.T) {
	unwanted := item("a", fields{Key: "1"})
	w := newWorld(rule("first")).poll(unwanted)
	w.State = w.engine.Retry(w.Snapshot, model.Request{Rule: "first", ItemID: "a", Force: true}).State
	require.Len(t, starts(w.decide()), 1)
	w.Active[0].Forced = true
	w.asks("?")
	w.answers("run0", "A")
	assert.Len(t, starts(w.poll(unwanted).decide()), 1, "when is false, as it was before")
}

func TestQuestionStaysWhenTheItemLeaves(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.asks("?")
	w.sent("first", "a")
	for range 3 {
		w.poll().decide()
	}
	assert.Len(t, w.State.Asking(), 1, "the label of a channel can take it out of the query")
	w.pass(keepQuestions + time.Minute).poll().decide()
	assert.Empty(t, w.State.Entries["first"])
	assert.Equal(t, []string{"run0"}, closing(w.State))
}
