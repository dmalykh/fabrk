package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/testing/mock"
)

var t0 = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

type fields struct {
	Key  string
	When bool
	Done bool
	Note string
}

func item(id string, values fields) model.Item {
	raw, err := json.Marshal(values)
	if err != nil {
		panic(err)
	}
	return model.Item{ID: id, Raw: raw}
}

func read(item model.Item) fields {
	var values fields
	if err := json.Unmarshal(item.Raw, &values); err != nil {
		panic(err)
	}
	return values
}

// wanted is an item with a key that the rules want.
func wanted(id, key string) model.Item { return item(id, fields{Key: key, When: true}) }

func rule(name string) model.Rule {
	return model.Rule{
		Name: name, Trigger: "prs", MaxParallel: 1, Retries: 3, Timeout: time.Hour,
		When: mock.Condition(func(item model.Item) (bool, error) { return read(item).When, nil }),
		Key:  mock.Template(func(item model.Item, _ string) (string, error) { return read(item).Key, nil }),
	}
}

var doneWhen = mock.Condition(func(item model.Item) (bool, error) { return read(item).Done, nil })

// world is a snapshot that goes on in time, as the loop would do it.
type world struct {
	model.Snapshot
	engine *Engine
}

func newWorld(rules ...model.Rule) *world {
	return &world{engine: New(), Snapshot: model.Snapshot{
		Config: model.Config{
			MaxParallel: 3, CloseAfter: 3 * time.Minute, Rules: rules, Triggers: []model.Trigger{{Name: "prs"}},
			RetryPauses: []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute},
		},
		Polls: map[string]model.Poll{},
		Now:   t0,
	}}
}

func (w *world) pass(duration time.Duration) *world {
	w.Now = w.Now.Add(duration)
	return w
}

// poll gives the trigger new items, a moment after everything before.
func (w *world) poll(items ...model.Item) *world {
	w.pass(time.Millisecond)
	w.Polls["prs"] = model.Poll{Started: w.Now, OK: true, Items: items}
	return w
}

// decide keeps the new state and starts what the engine wants.
func (w *world) decide() model.Decision {
	decision := w.engine.Decide(w.Snapshot)
	w.State = decision.State
	for _, action := range decision.Actions {
		if action.Kind == model.ActionStart {
			w.Active = append(w.Active, model.Run{
				ID: fmt.Sprintf("run%d", len(w.Active)), Rule: action.Rule.Name, ItemID: action.Item.ID, Item: action.Item.Raw, Key: action.Key,
				Timeout: action.Rule.Timeout, Interactive: action.Rule.Interactive, Started: w.Now,
			})
		}
	}
	return decision
}

// end ends the first active run.
func (w *world) end(status model.RunStatus) model.Decision {
	run := w.Active[0]
	w.Active = slices.Delete(slices.Clone(w.Active), 0, 1)
	decision := w.engine.Finish(w.Snapshot, run, status)
	w.State = decision.State
	return decision
}

func (w *world) exit(code int) model.Decision {
	return w.end(model.RunStatus{State: model.RunExited, Code: code})
}

func starts(decision model.Decision) []string { return kinds(decision, model.ActionStart) }

func kinds(decision model.Decision, kind model.ActionKind) []string {
	return lo.FilterMap(decision.Actions, func(action model.Action, _ int) (string, bool) {
		return action.Rule.Name + "/" + action.Item.ID, action.Kind == kind
	})
}

func verdict(t *testing.T, decision model.Decision, rule, id string) model.Verdict {
	t.Helper()
	found := lo.Filter(decision.Verdicts, func(verdict model.Verdict, _ int) bool { return verdict.Rule == rule && verdict.ItemID == id })
	require.Len(t, found, 1)
	return found[0]
}

func TestOneRunPerItem(t *testing.T) {
	decision := newWorld(rule("first"), rule("second")).poll(wanted("a", "1")).decide()
	assert.Equal(t, []string{"first/a"}, starts(decision))
	assert.Equal(t, "1", decision.Actions[0].Key)
	assert.Equal(t, model.VerdictStart, verdict(t, decision, "first", "a").State)
	assert.Equal(t, model.Verdict{Rule: "second", ItemID: "a", State: model.VerdictRunning, Why: "first is running"}, verdict(t, decision, "second", "a"))
}

func TestSameItemTwiceInPoll(t *testing.T) {
	decision := newWorld(rule("first")).poll(wanted("a", "1"), wanted("a", "2")).decide()
	assert.Equal(t, []string{"first/a"}, starts(decision))
	assert.Len(t, decision.Verdicts, 1)
}

func TestActiveItemBlocksAllRules(t *testing.T) {
	w := newWorld(rule("first"), rule("second")).poll(wanted("a", "1"))
	w.decide()
	decision := w.poll(wanted("a", "2")).decide()
	assert.Empty(t, decision.Actions)
	assert.Equal(t, "run run0", verdict(t, decision, "first", "a").Why)
	assert.Equal(t, "first is running", verdict(t, decision, "second", "a").Why)
}

func TestNoPollYet(t *testing.T) {
	assert.Empty(t, newWorld(rule("first")).decide().Actions)
}

func TestPollOlderThanLastEnd(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.pass(time.Minute).exit(0)

	decision := w.decide()
	assert.Empty(t, decision.Actions)
	assert.Equal(t, model.VerdictPoll, verdict(t, decision, "first", "a").State)

	w.Polls["prs"] = model.Poll{Started: t0, OK: true}
	assert.Equal(t, []string{"1"}, w.decide().State.Entries["first"]["a"].Done, "the item may only be missing because the poll is old")
}

func TestFailedPollKeepsState(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.exit(0)
	w.poll()
	w.Polls["prs"] = model.Poll{Started: w.Now, OK: false, Items: []model.Item{wanted("a", "2")}}
	decision := w.decide()
	assert.Empty(t, decision.Actions)
	assert.Equal(t, []string{"1"}, decision.State.Entries["first"]["a"].Done)
}

func TestDoneKey(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.exit(0)

	decision := w.poll(wanted("a", "1")).decide()
	assert.Empty(t, decision.Actions)
	assert.Equal(t, model.VerdictDone, verdict(t, decision, "first", "a").State)

	assert.Len(t, starts(w.poll(wanted("a", "2")).decide()), 1, "a new key")
	w.exit(0)
	assert.Empty(t, w.poll(wanted("a", "1")).decide().Actions, "an older key is still done")

	w.poll(item("a", fields{Key: "1"})).decide()
	assert.Len(t, starts(w.poll(wanted("a", "1")).decide()), 1, "when was false in between")
}

func TestItemGoneForgets(t *testing.T) {
	limited := rule("first")
	limited.MaxRuns = 1
	w := newWorld(limited).poll(wanted("a", "1"))
	w.decide()
	w.exit(0)
	w.poll().decide()
	assert.Empty(t, w.poll().decide().State.Entries["first"])
	assert.Len(t, starts(w.poll(wanted("a", "1")).decide()), 1)
}

func TestItemMissingOnceIsNotForgotten(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.decide()
	w.exit(0)
	for range 2 { // two polls without it that do not follow each other
		w.poll().decide()
		w.decide() // the same poll again
		assert.Empty(t, starts(w.poll(wanted("a", "1")).decide()))
	}
}

func TestNextIsWhenTimeChangesTheDecision(t *testing.T) {
	slow := rule("first")
	slow.Settle = 2 * time.Minute
	w := newWorld(slow).poll(wanted("a", "1"))
	since := w.Now
	assert.Equal(t, since.Add(slow.Settle), w.decide().Next, "settle")

	started := w.pass(slow.Settle).Now
	w.decide()
	assert.Equal(t, started.Add(slow.Timeout), w.decide().Next, "timeout")

	w.exit(1)
	failed := w.Now
	assert.Equal(t, failed.Add(time.Minute), w.poll(wanted("a", "1")).decide().Next, "retry")

	assert.Zero(t, newWorld(rule("first")).poll().decide().Next, "nothing waits")

	closing := newWorld(interactive()).poll(wanted("a", "1"))
	closing.decide()
	closing.poll(finished("a", "1"))
	assert.Equal(t, closing.Now.Add(closing.Config.CloseAfter), closing.decide().Next, "close_after")
}

func TestMaxRuns(t *testing.T) {
	limited := rule("first")
	limited.MaxRuns = 1
	w := newWorld(limited).poll(wanted("a", "1"))
	w.decide()
	w.exit(0)

	decision := w.poll(wanted("a", "2")).decide()
	assert.Equal(t, []string{"first/a"}, kinds(decision, model.ActionStuck))
	assert.Empty(t, starts(decision))
	assert.Equal(t, model.VerdictStuck, verdict(t, decision, "first", "a").State)
	assert.Contains(t, verdict(t, decision, "first", "a").Why, "max_runs")
	assert.Empty(t, w.poll(wanted("a", "3")).decide().Actions, "reported once, and a new key does not help")

	w.poll(item("a", fields{Key: "3"})).decide()
	assert.Empty(t, w.poll(wanted("a", "3")).decide().Actions, "when = false does not reset the count")

	w.Config.Rules[0].MaxRuns = 2
	assert.Len(t, starts(w.decide()), 1, "a higher limit after a reload frees it")
	w.exit(0)
	w.poll().decide()
	w.poll().decide()
	assert.Len(t, starts(w.poll(wanted("a", "3")).decide()), 1, "the item left the trigger")
}

func TestMaxRunsKeyStartsANewCount(t *testing.T) {
	limited := rule("first")
	limited.MaxRuns, limited.Ask = 1, "owner"
	limited.MaxRunsKey = mock.Template(func(item model.Item, _ string) (string, error) { return read(item).Note, nil })
	w := newWorld(limited)
	version := func(key, note string) model.Decision {
		return w.poll(item("a", fields{Key: key, When: true, Note: note})).decide()
	}
	version("1", "")
	w.exit(0)
	assert.Equal(t, []string{"first/a"}, kinds(version("2", ""), model.ActionStuck))
	w.poll(item("a", fields{Key: "2"})).decide()
	assert.Empty(t, version("2", "").Actions, "when = false changes nothing")

	assert.Equal(t, []string{"first/a"}, starts(version("2", "reviewed")))
	assert.Empty(t, w.State.Asking(), "and nobody has to answer any more")
	w.exit(0)
	assert.Equal(t, []string{"first/a"}, kinds(version("3", "reviewed"), model.ActionStuck))
}

func TestOnce(t *testing.T) {
	once := rule("first")
	once.Once, once.MaxRuns = true, 5
	w := newWorld(once).poll(wanted("a", "1"), wanted("b", "1"))
	w.decide()
	w.exit(0)
	w.poll(item("a", fields{Key: "1"})).decide()
	decision := w.poll(wanted("a", "1")).decide()
	assert.Empty(t, starts(decision), "when was false")
	assert.Equal(t, model.VerdictDone, verdict(t, decision, "first", "a").State)
	for range 3 {
		w.poll().decide()
	}
	assert.Equal(t, []string{"1"}, w.State.Entries["first"]["a"].Done)
	assert.NotContains(t, w.State.Entries["first"], "b", "nothing was done for it")
	assert.Empty(t, starts(w.poll(wanted("a", "1")).decide()), "it was gone")
	assert.Len(t, starts(w.poll(wanted("a", "2")).decide()), 1, "a new version")
	w.exit(0)
	assert.Len(t, starts(w.poll(wanted("a", "2")).force("first", "a").decide()), 1, "a person wants it")
}

func TestSettle(t *testing.T) {
	slow := rule("first")
	slow.Settle = 2 * time.Minute
	w := newWorld(slow).poll(wanted("a", "1"))
	since := w.Now

	decision := w.decide()
	assert.Empty(t, decision.Actions)
	assert.Equal(t, model.VerdictSettling, verdict(t, decision, "first", "a").State)
	assert.Contains(t, verdict(t, decision, "first", "a").Why, since.Add(2*time.Minute).Local().Format(time.TimeOnly))
	assert.Empty(t, w.pass(time.Minute).poll(wanted("a", "2")).decide().Actions, "a new key starts the wait again")
	assert.Empty(t, w.pass(2*time.Minute-time.Second).decide().Actions)
	assert.Len(t, starts(w.pass(time.Second).decide()), 1)
}

func TestLimits(t *testing.T) {
	five := []model.Item{wanted("a", "1"), wanted("b", "1"), wanted("c", "1"), wanted("d", "1"), wanted("e", "1")}
	two := rule("two")
	two.MaxParallel = 2
	many := rule("many")
	many.MaxParallel = 9

	decision := newWorld(two).poll(five...).decide()
	assert.Equal(t, []string{"two/a", "two/b"}, starts(decision))
	assert.Equal(t, model.VerdictLimit, verdict(t, decision, "two", "c").State)
	assert.Contains(t, verdict(t, decision, "two", "c").Why, "2 of this rule")

	w := newWorld(two, many).poll(five...)
	decision = w.decide()
	assert.Equal(t, []string{"two/a", "two/b", "many/c"}, starts(decision))
	assert.Contains(t, verdict(t, decision, "many", "d").Why, "3 in total")
	assert.Empty(t, w.decide().Actions, "active runs count as well")

	open := many
	open.Name, open.Interactive = "open", true
	w = newWorld(open, two).poll(five...)
	assert.Len(t, starts(w.decide()), 5, "interactive runs are not limited in total")
	w.Polls["prs"] = model.Poll{Started: w.Now, OK: true, Items: append(five, wanted("f", "1"))}
	w.Config.Rules = []model.Rule{two}
	assert.Equal(t, []string{"two/f"}, starts(w.decide()), "and do not count for others, also without their rule")
}

func TestExpressionError(t *testing.T) {
	broken := rule("first")
	broken.MaxParallel = 2
	broken.When = mock.Condition(func(item model.Item) (bool, error) {
		if item.ID == "a" {
			return false, errors.New("no field x")
		}
		return true, nil
	})
	decision := newWorld(broken).poll(wanted("a", "1"), wanted("b", "1")).decide()
	assert.Equal(t, []string{"first/b"}, starts(decision))
	assert.Equal(t, model.VerdictError, verdict(t, decision, "first", "a").State)
	assert.Contains(t, verdict(t, decision, "first", "a").Why, "no field x")
}

func TestWaitsAndNoMatch(t *testing.T) {
	parts := rule("first")
	parts.When = mock.Parts(func(item model.Item) []model.Part {
		return []model.Part{{OK: read(item).When, Text: "labeled"}, {Text: "not blocked"}, {Text: "open"}}
	})
	decision := newWorld(parts).poll(wanted("a", "1"), item("b", fields{})).decide()
	assert.Equal(t, model.Verdict{Rule: "first", ItemID: "a", State: model.VerdictWaits, Why: "not blocked and open", Missing: []string{"not blocked", "open"}}, verdict(t, decision, "first", "a"))
	assert.Equal(t, model.Verdict{Rule: "first", ItemID: "b", State: model.VerdictNoMatch, Why: "labeled and not blocked and open", Missing: []string{"labeled", "not blocked", "open"}}, verdict(t, decision, "first", "b"))
}

func TestEveryPairHasAVerdict(t *testing.T) {
	w := newWorld(rule("first"), rule("second"))
	w.Config.MaxParallel = 1
	decision := w.poll(wanted("a", "1"), wanted("b", "1"), item("c", fields{})).decide()
	pairs := lo.Map(decision.Verdicts, func(verdict model.Verdict, _ int) string { return verdict.Rule + "/" + verdict.ItemID })
	assert.ElementsMatch(t, []string{"first/a", "first/b", "first/c", "second/a", "second/b", "second/c"}, pairs)
}

func TestRuleWithoutWhenAndKey(t *testing.T) {
	bare := rule("first")
	bare.When, bare.Key = nil, nil
	w := newWorld(bare).poll(wanted("a", "1"))
	assert.Equal(t, "a", w.decide().Actions[0].Key)
	w.exit(0)
	assert.Empty(t, w.poll(wanted("a", "2")).decide().Actions)
}

func TestInputIsNotChanged(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.State = model.State{Entries: map[string]map[string]model.Entry{"first": {"gone": {Failures: 1}, "a": {Key: "0"}}}}
	before := w.State.Clone()
	w.engine.Decide(w.Snapshot)
	w.engine.Finish(w.Snapshot, model.Run{ID: "r", Rule: "first", ItemID: "a"}, model.RunStatus{State: model.RunExited})
	w.engine.StartFailed(w.Snapshot, model.Action{Rule: w.Config.Rules[0], Item: wanted("a", "1")}, "x", true)
	assert.Equal(t, before.Entries, w.State.Entries)
	assert.Nil(t, w.State.Handled)
}

func TestOldEndsAreForgotten(t *testing.T) {
	w := newWorld(rule("first")).poll(wanted("a", "1"))
	w.State.LastEnd = map[string]time.Time{"x": w.Now.Add(-time.Hour), "a": w.Now.Add(time.Second)}
	assert.Equal(t, map[string]time.Time{"a": w.Now.Add(time.Second)}, w.decide().State.LastEnd)
}

func TestVerdictNamesMissingParts(t *testing.T) {
	parts := func(a, b, c bool) mock.Parts {
		return func(model.Item) []model.Part {
			return []model.Part{{OK: a, Text: "a"}, {OK: b, Text: "b"}, {OK: c, Text: "c"}}
		}
	}
	for name, test := range map[string]struct {
		when    mock.Parts
		state   model.VerdictState
		why     string
		missing []string
	}{
		"waits":    {parts(true, false, false), model.VerdictWaits, "b and c", []string{"b", "c"}},
		"no match": {parts(false, false, false), model.VerdictNoMatch, "a and b and c", []string{"a", "b", "c"}},
		"start":    {parts(true, true, true), model.VerdictStart, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := rule("review")
			r.When = test.when
			got := verdict(t, newWorld(r).poll(wanted("a", "k1")).decide(), "review", "a")
			assert.Equal(t, test.state, got.State)
			assert.Equal(t, test.why, got.Why)
			assert.Equal(t, test.missing, got.Missing)
		})
	}
}

func TestHurrySkipsThePauses(t *testing.T) {
	slow, other := rule("slow"), rule("other")
	slow.Settle, other.Settle = time.Hour, time.Hour
	other.Trigger = "issues"
	w := newWorld(slow, other).poll(wanted("a", "1"), wanted("b", "1"), item("no", fields{Key: "1"}))
	w.Polls["issues"] = model.Poll{Started: w.Now, OK: true, Items: []model.Item{wanted("x", "1")}}
	require.Empty(t, starts(w.decide()))

	w.Hurry = map[string]bool{"slow": true}
	decision := w.decide()
	assert.Equal(t, []string{"slow/a"}, starts(decision), "only this rule, only what fits when, and only as many as the limit allows")
	assert.Equal(t, model.VerdictLimit, verdict(t, decision, "slow", "b").State)

	w.Hurry = nil
	w.exit(1)
	decision = w.poll(wanted("a", "1"), wanted("b", "1")).decide()
	assert.Equal(t, []string{"slow/b"}, starts(decision), "what had no free slot does not settle again")
	assert.Equal(t, model.VerdictRetry, verdict(t, decision, "slow", "a").State)

	w.exit(0)
	w.poll(wanted("a", "1"), wanted("b", "1"))
	w.Hurry = map[string]bool{"slow": true}
	decision = w.decide()
	assert.Equal(t, []string{"slow/a"}, starts(decision), "the pause before a retry is skipped")
	assert.Equal(t, model.VerdictDone, verdict(t, decision, "slow", "b").State, "finished work stays finished")
}

func TestHurryLeavesStuckItems(t *testing.T) {
	never := rule("first")
	never.Retries = 0
	w := newWorld(never).poll(wanted("a", "1"))
	w.decide()
	w.exit(1)
	w.Hurry = map[string]bool{"first": true}
	decision := w.poll(wanted("a", "1")).decide()
	assert.Empty(t, starts(decision))
	assert.Equal(t, model.VerdictStuck, verdict(t, decision, "first", "a").State)
}

// chain is triage, then ask for each of three, then decide.
func chain() []model.Rule {
	rules := lo.Map([]string{"triage", "ask[a]", "ask[b]", "ask[c]", "decide"}, func(name string, _ int) model.Rule {
		result := rule(name)
		result.Results, result.Retries = true, 0
		return result
	})
	for index := 1; index <= 3; index++ {
		rules[index].When = mock.Condition(func(item model.Item) (bool, error) { return item.Runs["triage"].OK, nil })
	}
	rules[4].When = mock.Condition(func(item model.Item) (bool, error) {
		return item.Runs["ask[a]"].Ended && item.Runs["ask[b]"].Ended && item.Runs["ask[c]"].Ended, nil
	})
	return rules
}

func active(w *world) []string {
	return lo.Map(w.Active, func(run model.Run, _ int) string { return run.Rule })
}

func TestEntriesRunTogetherAndTheNextRuleWaits(t *testing.T) {
	w := newWorld(chain()...).poll(wanted("1", "k"))
	w.Config.MaxParallel = 10
	w.decide()
	assert.Equal(t, []string{"triage"}, active(w))

	w.end(model.RunStatus{State: model.RunExited, Result: json.RawMessage(`{"route":"x"}`)})
	w.decide()
	assert.Empty(t, active(w), "nothing starts before the next poll")
	w.poll(wanted("1", "k")).decide()
	assert.Equal(t, []string{"ask[a]", "ask[b]", "ask[c]"}, active(w))

	w.exit(0)
	w.exit(1)
	w.poll(wanted("1", "k"))
	verdicts := lo.KeyBy(w.decide().Verdicts, func(verdict model.Verdict) string { return verdict.Rule })
	assert.Equal(t, model.VerdictDone, verdicts["ask[a]"].State)
	assert.Equal(t, model.VerdictStuck, verdicts["ask[b]"].State)
	assert.Equal(t, model.VerdictRunning, verdicts["ask[c]"].State)
	assert.Equal(t, "ask[c] is running", verdicts["decide"].Why)

	w.exit(0)
	decision := w.poll(wanted("1", "k")).decide()
	require.Equal(t, []string{"decide"}, active(w))
	start, _ := lo.Find(decision.Actions, func(action model.Action) bool { return action.Kind == model.ActionStart })
	assert.Equal(t, model.Outcomes{
		"triage": {OK: true, Ended: true, Result: json.RawMessage(`{"route":"x"}`)},
		"ask[a]": {OK: true, Ended: true}, "ask[b]": {Ended: true}, "ask[c]": {OK: true, Ended: true},
	}, start.Item.Runs, "without its own")
}

func TestOutcomeIsAboutTheCurrentKey(t *testing.T) {
	w := newWorld(chain()...).poll(wanted("1", "old"))
	w.Config.MaxParallel = 10
	w.decide()
	w.end(model.RunStatus{State: model.RunExited, Result: json.RawMessage(`1`)})
	w.poll(wanted("1", "new")).decide()
	assert.Equal(t, []string{"triage"}, active(w), "the others wait for the new version")
}

func TestResultThatCannotBeReadIsAFailure(t *testing.T) {
	w := newWorld(chain()...).poll(wanted("1", "k"))
	w.decide()
	w.end(model.RunStatus{State: model.RunExited, Problem: "too large"})
	assert.Contains(t, w.State.Entries["triage"]["1"].Stuck, "too large")
}

func TestOutcomeWithDoneWhen(t *testing.T) {
	rules := chain()
	rules[0].DoneWhen = doneWhen
	w := newWorld(rules...).poll(item("1", fields{Key: "k", When: true, Done: true}))
	w.Config.MaxParallel = 10
	w.decide()
	assert.Equal(t, []string{"ask[a]", "ask[b]", "ask[c]"}, active(w), "its work is finished, although it never ran")
}
