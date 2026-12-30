package screen

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

func history(minutes int, kind model.EventType, rule, id, reason string) model.Event {
	return model.Event{Type: kind, Rule: rule, Identity: "me", Item: "b#7", Name: "b#7", RunID: id, Reason: reason, Time: t0.Add(time.Duration(-minutes) * time.Minute)}
}

func busyItem(interactive bool) app.Overview {
	return overview(
		project("other", model.Report{Verdicts: []model.Verdict{verdict("fix", "a#1", model.VerdictStart, "")}}),
		project("p", model.Report{
			Titles:   map[string]string{"b#7": "Fix it"},
			Verdicts: []model.Verdict{verdict("review", "b#7", model.VerdictWaits, "x and y", "x is false", "y is false"), verdict("fix", "b#7", model.VerdictRunning, "run run3"), verdict("work", "b#7", model.VerdictRunning, "fix is running")},
			Active:   []model.Run{{ID: "run3", Rule: "fix", Identity: "writer", ItemID: "b#7", ItemName: "b#7", Started: t0.Add(-2 * time.Minute), Interactive: interactive}},
		},
			history(90, model.EventSeen, "", "", ""),
			history(80, model.EventStart, "review", "run1", "run run1 as me"), history(70, model.EventEnd, "review", "run1", "exit 0"),
			history(60, model.EventStart, "fix", "run2", "run run2 as me"), history(30, model.EventEnd, "fix", "run2", "exit 1"),
			history(2, model.EventStart, "fix", "run3", "run run3 as writer"),
		),
	)
}

func TestItemView(t *testing.T) {
	p := open(t, busyItem(false))
	assert.Contains(t, p.marked(), "b#7")
	p.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	p.press("down", "up", "enter")
	text := strings.Join(lo.Map(p.lines(), func(line string, _ int) string { return strings.TrimRight(strings.TrimPrefix(line, "│ "), "│ ") }), "\n")
	assert.Contains(t, text, "Item(b#7)")
	assert.Contains(t, text, "Fix it")
	assert.Regexp(t, `(?s)review +as reviewer +waiting\n +does not start, 2 of 2 conditions false:\n +✗ x is false\n +✗ y is false\n +fix +as writer +running`, text)
	assert.Regexp(t, `work +as writer +waiting\n +fix is running`, text)
	assert.Regexp(t, `(?s)17:58 +fix +as writer +running 2m +run3.*17:00 +fix +as me +exit 1 after 30m +run2.*16:40 +review +as me +exit 0 after 10m +run1`, text)
	assert.Regexp(t, `(?s)HISTORY.*17:58:00 +start +fix.*16:30:00 +seen`, text)
	assert.Contains(t, p.marked(), "run3", "the newest run can be opened at once")
	p.press("esc")
	assert.Contains(t, p.marked(), "b#7")
	p.hasItems()
}

func TestItemPageExplainsWhyNothingStarts(t *testing.T) {
	view := overview(project("p", model.Report{Verdicts: []model.Verdict{
		verdict("work", "a", model.VerdictWaits, "x", `item.sub_issues == 0   [item.sub_issues = 6]`),
	}}))
	view.Projects[0].Report.Rules[0].Text.When = []string{`contains(item.assignees, "bot")`, "item.sub_issues == 0"}
	p := open(t, view)
	p.press("w")
	assert.Contains(t, p.sees(), "needs item.sub_issues == 0, now item.sub_issues = 6")
	p.press("enter")
	assert.Regexp(t, `does not start, 1 of 2 conditions false: +│\n│ +✓ contains\(item.assignees, "bot"\) +│\n│ +✗ item.sub_issues == 0 +│\n│ +now item.sub_issues = 6 `, p.sees())

	p.source.view.Projects[0].Report.Rules[0].Text.When = []string{"another"}
	p.look()
	assert.Contains(t, p.sees(), "1 of 1 conditions false", "the rule changed after the decision")
	assert.NotContains(t, p.sees(), "another")
}

func TestItemPageSaysWhatAPersonShouldDo(t *testing.T) {
	const text = "all tasks are closed: release if planned, then close the epic"
	view := overview(project("p", model.Report{
		Verdicts:  []model.Verdict{verdict("work", "a", model.VerdictWaits, "x", "x is false"), verdict("work", "b", model.VerdictStart, "")},
		Attention: map[string]bool{"a": true, "b": true}, Todos: map[string]string{"a": text, "b": text},
	}))
	p := open(t, view)
	p.press("enter")
	assert.Regexp(t, `NEEDS YOU +│\n│ +`+text+` +│\n│ +│\n│ RULES`, p.sees())
	assert.Contains(t, p.sees(), "x is false", "the conditions are still there")
	p.send(tea.WindowSizeMsg{Width: 50, Height: 30})
	assert.Contains(t, p.sees(), "close the epic", "a long one is wrapped")

	p.press("esc", "down", "enter")
	assert.Contains(t, p.sees(), "Item(b)")
	assert.NotContains(t, p.sees(), "NEEDS YOU", "it starts by itself")
}

func numbered(count int) string {
	var text strings.Builder
	for index := range count {
		fmt.Fprintf(&text, "line-%d\n", index+1)
	}
	return text.String()
}

func TestLiveOutput(t *testing.T) {
	p := open(t, busyItem(false))
	p.source.text = numbered(100)
	p.press("enter", "enter")
	assert.Equal(t, []string{"tail /p run3"}, p.source.calls)
	assert.Contains(t, p.sees(), "running 2m   run run3")
	assert.Contains(t, p.sees(), "line-100")
	p.source.text = numbered(101)
	p.look()
	assert.Contains(t, p.sees(), "line-101", "it follows")

	p.press("up", "up")
	p.source.text = numbered(105)
	p.look()
	assert.NotContains(t, p.sees(), "line-100 ", "it stays where the person reads")
	assert.Contains(t, p.sees(), "line-99")
	p.press("G")
	p.source.text = numbered(110)
	p.look()
	assert.Contains(t, p.sees(), "line-110")
	p.press("g")
	assert.Contains(t, p.sees(), "line-1 ")

	p.press("esc")
	assert.Contains(t, p.sees(), "HISTORY")
	before := len(p.source.calls)
	p.look()
	assert.Len(t, p.source.calls, before, "nobody looks at it")

	p.press("down")
	p.source.text, p.source.err = "", core.ErrRunNotFound
	p.press("enter")
	assert.Equal(t, "tail /p run2", p.source.calls[before])
	assert.Contains(t, p.sees(), "folder of this run is gone")
	p.source.err = nil
	p.look()
	assert.Contains(t, p.sees(), "it printed nothing")
}

func TestInteractiveRunHasNoOutput(t *testing.T) {
	p := open(t, busyItem(true))
	p.press("enter", "enter")
	assert.Contains(t, p.sees(), "This is an interactive session, it has no output here")
	assert.Empty(t, p.source.calls)
}

func TestRetryKey(t *testing.T) {
	p := open(t, sample())
	p.press("r")
	assert.Contains(t, p.sees(), "api#3 runs now, there is nothing to restart")
	assert.Empty(t, p.source.calls)
	p.press("down", "r")
	assert.Equal(t, []string{"retry /alpha review api#2"}, p.source.calls)
	assert.Contains(t, p.sees(), "api#2 will be tried again: review")
	p.press("enter", "r")
	assert.Len(t, p.source.calls, 2, "also on the page of the item")
	p.source.err = errors.New("no\x1b[2J disk")
	p.press("r")
	assert.Contains(t, p.sees(), "no disk")
	p.source.view.Running = false
	p.source.err = nil
	p.look()
	p.press("r")
	assert.Contains(t, p.sees(), "will be tried again: review, when fabrk runs")
}

func TestRestartKey(t *testing.T) {
	const label, open3 = `!contains(item.labels, "hold")   [item.labels = ["hold"]]`, `item.open   [item.open = false]`
	of := func(rule string, state model.VerdictState, why string, missing ...string) model.Verdict {
		return verdict(rule, "b#7", state, why, missing...)
	}
	for name, test := range map[string]struct {
		verdicts []model.Verdict
		question string // empty when it starts at once
		rules    []string
	}{
		"settling": {[]model.Verdict{of("fix", model.VerdictSettling, "until 16:05"), of("work", model.VerdictWaits, "", label)}, "", []string{"fix"}},
		"retry":    {[]model.Verdict{of("fix", model.VerdictRetry, "at 16:05")}, "", []string{"fix"}},
		"waiting":  {[]model.Verdict{of("merge", model.VerdictWaits, "", label, open3), of("fix", model.VerdictWaits, "", label)}, `Start fix for b#7 anyway? y/n   needs !contains(item.labels, "hold"), now`, []string{"fix"}},
		"done":     {[]model.Verdict{of("fix", model.VerdictDone, "already done")}, "Start fix for b#7 anyway? y/n   already done", []string{"fix"}},
		"mistake":  {[]model.Verdict{of("fix", model.VerdictError, "when: no field x")}, "Start fix for b#7 anyway? y/n   when: no field x", []string{"fix"}},
		"for_each": {[]model.Verdict{of("ask[a]", model.VerdictSettling, "until 16:05"), of("ask[b]", model.VerdictSettling, "until 16:05"), of("ask[c]", model.VerdictDone, ""), of("fix", model.VerdictSettling, "until 16:05")}, "", []string{"ask[a]", "ask[b]"}},
	} {
		t.Run(name, func(t *testing.T) {
			calls := lo.Map(test.rules, func(rule string, _ int) string { return "restart /p " + rule + " b#7" })
			view := overview(project("p", model.Report{Verdicts: test.verdicts}))
			view.Running = true
			p := open(t, view).press("w", "r")
			if test.question != "" {
				assert.Contains(t, p.sees(), test.question)
				assert.Empty(t, p.source.calls)
				p.press("n")
				assert.Empty(t, p.source.calls)
				assert.NotContains(t, p.sees(), "y/n")
				p.press("r", "y")
			}
			assert.Equal(t, calls, p.source.calls)
			assert.Contains(t, p.sees(), "b#7 starts now: "+strings.Join(test.rules, ", "))

			p.source.view.Running, p.source.calls = false, nil
			p.look()
			p.press("enter", "r")
			assert.Contains(t, p.sees(), "fabrk does not run, start it with s", "also on the page of the item")
			assert.Empty(t, p.source.calls)
		})
	}
}

func TestRestartKeyOfAnItemThatNeedsYou(t *testing.T) {
	report := model.Report{Verdicts: []model.Verdict{verdict("fix", "b#7", model.VerdictWaits, "", "item.ok")}, Attention: map[string]bool{"b#7": true}}
	view := overview(project("p", report))
	view.Running = true
	p := open(t, view).press("r")
	assert.Contains(t, p.sees(), "Start fix for b#7 anyway? y/n   needs item.ok")
	p.press("y")
	assert.Equal(t, []string{"restart /p fix b#7"}, p.source.calls)
}

func TestRestartKeyRefuses(t *testing.T) {
	limit := model.Report{Verdicts: []model.Verdict{verdict("fix", "b#7", model.VerdictLimit, "limit: 3 in total")}}
	p := open(t, overview(project("p", limit))).press("r")
	assert.Contains(t, p.sees(), "b#7 starts by itself: no free slot, limit: 3 in total")
	assert.Empty(t, p.source.calls)

	other := model.Report{Verdicts: []model.Verdict{verdict("fix", "b#7", model.VerdictRunning, "work is running")}}
	p = open(t, overview(project("p", other)))
	p.screen.filter = Filter{Rule: "fix", Waiting: true}
	p.press("r")
	assert.Contains(t, p.sees(), "b#7 runs now, there is nothing to restart")
	assert.Empty(t, p.source.calls)
}

func TestServiceKey(t *testing.T) {
	p := open(t, sample())
	p.press("s")
	assert.Contains(t, p.sees(), "Stop the service? Running commands go on. y/n")
	assert.Empty(t, p.source.calls)
	p.press("n")
	assert.NotContains(t, p.sees(), "y/n")
	p.press("s", "enter", "s", "y")
	assert.Equal(t, []string{"stop"}, p.source.calls)
	assert.Contains(t, p.sees(), "fabrk stopped; running commands go on")

	p.source.view.Running = false
	p.look()
	assert.Contains(t, p.sees(), "not running, s starts it")
	p.press("s")
	assert.Equal(t, []string{"stop", "start"}, p.source.calls)
	assert.Contains(t, p.sees(), "fabrk started")
	p.source.err = errors.New("no disk")
	p.press("s")
	assert.Contains(t, p.sees(), "no disk")

	_, cmd := p.screen.Update(keyOf("s"))
	assert.NotNil(t, cmd)
	_, again := p.screen.Update(keyOf("s"))
	assert.Nil(t, again, "it starts already")
}

func TestRetryNamesEveryStuckRule(t *testing.T) {
	view := busyItem(false)
	view.Projects[1].Report.Verdicts = []model.Verdict{
		verdict("review", "b#7", model.VerdictStuck, "x"), verdict("fix", "b#7", model.VerdictRunning, "run run3"), verdict("work", "b#7", model.VerdictStuck, "x"),
	}
	p := open(t, view)
	p.press("r")
	assert.Equal(t, []string{"retry /p review b#7", "retry /p work b#7"}, p.source.calls)
	assert.Contains(t, p.sees(), "b#7 will be tried again: review, work")
}

func TestHeadOfAnItemWithoutHistory(t *testing.T) {
	report := model.Report{Active: []model.Run{{ID: "r1", Rule: "fix", ItemID: "s3cret", ItemName: "***", Started: t0}}}
	p := open(t, overview(project("p", report)))
	p.press("enter")
	assert.NotContains(t, p.sees(), "s3cret")
}

func TestOutputKeyOpensTheNewestRun(t *testing.T) {
	p := open(t, busyItem(false))
	p.source.text = numbered(100)
	p.press("l")
	assert.Equal(t, []string{"tail /p run3"}, p.source.calls)
	p.press("s")
	p.source.text = numbered(200)
	p.look()
	assert.Contains(t, p.sees(), "autoscroll off")
	assert.NotContains(t, p.sees(), "line-200")
	assert.NotContains(t, p.sees(), "y/n", "s is about scrolling here, as in the logs of k9s")
	p.press("s")
	assert.Contains(t, p.sees(), "line-200")
	p.press("q")
	assert.Contains(t, p.sees(), "Items(", "back to where it was opened")

	p.press("down", "l")
	assert.Contains(t, p.sees(), "no command ran for a#1 yet")
	p.press("d")
	assert.Contains(t, p.sees(), "Item(a#1)")
}
