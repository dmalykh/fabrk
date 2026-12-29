package screen

import (
	"errors"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

var t0 = time.Date(2026, 12, 24, 18, 0, 0, 0, time.Local)

func verdict(rule, item string, state model.VerdictState, why string, missing ...string) model.Verdict {
	return model.Verdict{Rule: rule, ItemID: item, Name: item, State: state, Why: why, Missing: missing}
}

func ended(rule, item, reason string) model.Event {
	return model.Event{Type: model.EventEnd, Rule: rule, Item: item, Name: item, RunID: "r-" + rule, Reason: reason, Time: t0.Add(-time.Hour)}
}

func project(name string, report model.Report, events ...model.Event) app.ProjectView {
	report.Time, report.Started, report.MaxParallel = t0, t0.Add(-2*time.Hour), 3
	report.Rules = []model.RuleReport{{Name: "work", Source: "issues", Identity: "writer", DoneWhen: true}, {Name: "review", Source: "prs", Identity: "reviewer"}, {Name: "fix", Source: "prs", Identity: "writer"}}
	return app.ProjectView{Dir: "/" + name, Name: name, Status: app.Status{Report: report, Running: true}, Events: events}
}

func overview(projects ...app.ProjectView) app.Overview {
	return app.Overview{Running: true, Projects: projects}
}

func all(view app.Overview) []Row {
	rows, _ := Rows(view, Filter{Waiting: true}, t0)
	return rows
}

func one(t *testing.T, view app.Overview) Row {
	t.Helper()
	rows := all(view)
	require.Len(t, rows, 1)
	return rows[0]
}

func names(rows []Row) []string {
	return lo.Map(rows, func(row Row, _ int) string { return row.Name })
}

func TestStateAndWhy(t *testing.T) {
	const waits, noMatch = model.VerdictWaits, model.VerdictNoMatch
	for name, test := range map[string]struct {
		verdicts []model.Verdict
		state    State
		rule     string
		why      string
	}{
		"starts":          {[]model.Verdict{verdict("review", "a", waits, "x", "x"), verdict("fix", "a", model.VerdictStart, "")}, Queued, "fix", "starts now"},
		"stuck first":     {[]model.Verdict{verdict("review", "a", model.VerdictSettling, "until 18:01"), verdict("fix", "a", model.VerdictStuck, "failed 4 times")}, Stuck, "fix", "failed 4 times"},
		"mistake":         {[]model.Verdict{verdict("review", "a", model.VerdictError, "when: no field x"), verdict("fix", "a", waits, "x", "x")}, Mistake, "review", "when: no field x"},
		"settles":         {[]model.Verdict{verdict("review", "a", model.VerdictSettling, "until 18:01")}, Settling, "review", "settles until 18:01"},
		"retries":         {[]model.Verdict{verdict("review", "a", model.VerdictRetry, "at 18:01")}, Queued, "review", "retries at 18:01"},
		"slot first":      {[]model.Verdict{verdict("review", "a", model.VerdictSettling, "until 18:01"), verdict("fix", "a", model.VerdictLimit, "limit: 3 in total")}, Queued, "fix", "no free slot, limit: 3 in total"},
		"no slot":         {[]model.Verdict{verdict("review", "a", model.VerdictLimit, "limit: 3 in total")}, Queued, "review", "no free slot, limit: 3 in total"},
		"one missing":     {[]model.Verdict{verdict("review", "a", waits, "x", "x")}, Waiting, "review", "needs x"},
		"three missing":   {[]model.Verdict{verdict("review", "a", waits, "x and y and z", "x", "y", "z")}, Waiting, "review", "needs x  +2 more"},
		"closest rule":    {[]model.Verdict{verdict("review", "a", noMatch, "x and y", "x", "y"), verdict("fix", "a", noMatch, "z", "z")}, Waiting, "fix", "needs z"},
		"partly true":     {[]model.Verdict{verdict("review", "a", noMatch, "x", "x"), verdict("fix", "a", waits, "y and z", "y", "z")}, Waiting, "fix", "needs y  +1 more"},
		"locked":          {[]model.Verdict{verdict("review", "a", waits, "run r1 of rule work in /b")}, Waiting, "review", "run r1 of rule work in /b"},
		"done":            {[]model.Verdict{verdict("review", "a", model.VerdictDone, "already done")}, Done, "review", "already done"},
		"done and waits":  {[]model.Verdict{verdict("review", "a", model.VerdictDone, "already done"), verdict("fix", "a", noMatch, "z", "z")}, Waiting, "fix", "needs z"},
		"waits for polls": {[]model.Verdict{verdict("review", "a", model.VerdictPoll, "waiting for a poll")}, Waiting, "review", "waiting for a poll"},
	} {
		t.Run(name, func(t *testing.T) {
			row := one(t, overview(project("p", model.Report{Verdicts: test.verdicts, Titles: map[string]string{"a": "Fix it"}})))
			assert.Equal(t, test.state, row.State)
			assert.Equal(t, test.rule, row.Rule)
			assert.Equal(t, test.why, row.Why)
			assert.Equal(t, "Fix it", row.Title)
			assert.Equal(t, map[string]string{"work": "writer", "review": "reviewer", "fix": "writer"}[test.rule], row.Identity)
		})
	}
}

func TestRunningRow(t *testing.T) {
	report := model.Report{
		Verdicts: []model.Verdict{verdict("review", "a", model.VerdictRunning, "fix is running"), verdict("fix", "a", model.VerdictRunning, "run r1")},
		Active:   []model.Run{{ID: "r1", Rule: "fix", Identity: "writer", ItemID: "a", ItemName: "a", Started: t0.Add(-4 * time.Minute)}},
	}
	row := one(t, overview(project("p", report)))
	assert.Equal(t, Row{
		Dir: "/p", Project: "p", ItemID: "a", Name: "a", Rule: "fix", Source: "prs", Identity: "writer", RunID: "r1", Why: "as writer", State: Running, Since: 4 * time.Minute,
	}, row)
	assert.Equal(t, "running 4m", row.StateText())

	report.Verdicts = nil
	assert.Equal(t, Running, one(t, overview(project("p", report))).State, "its item left the source")

	stopped := project("p", report)
	stopped.Running = false
	assert.Equal(t, "as writer, last seen 18:00", one(t, app.Overview{Projects: []app.ProjectView{stopped}}).Why)
	stopped.Ended = map[string]bool{"r1": true}
	row = one(t, app.Overview{Projects: []app.ProjectView{stopped}})
	assert.Equal(t, []string{"queued", "its command ended, the next start counts it"}, []string{row.StateText(), row.Why})
}

func TestFinished(t *testing.T) {
	fixNext := []model.Verdict{verdict("fix", "a", model.VerdictStart, "")}
	for name, test := range map[string]struct {
		verdicts []model.Verdict
		events   []model.Event
		want     string
	}{
		"nothing ran":     {fixNext, nil, ""},
		"one ran":         {fixNext, []model.Event{ended("review", "a", "exit 0")}, "review ✓"},
		"a loop":          {[]model.Verdict{verdict("review", "a", model.VerdictStart, "")}, []model.Event{ended("review", "a", "exit 0"), ended("fix", "a", "exit 0"), ended("review", "a", "exit 0")}, "review ✓ → fix ✓"},
		"failed":          {fixNext, []model.Event{ended("review", "a", "exit 1"), ended("review", "b", "exit 0")}, ""},
		"done_when":       {fixNext, []model.Event{ended("work", "a", "done_when is true")}, "work ✓"},
		"done":            {[]model.Verdict{verdict("review", "a", model.VerdictDone, "already done")}, []model.Event{ended("review", "a", "exit 0")}, "review ✓"},
		"ended too early": {[]model.Verdict{verdict("work", "a", model.VerdictStuck, "x")}, []model.Event{ended("work", "a", "exit 0")}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, one(t, overview(project("p", model.Report{Verdicts: test.verdicts}, test.events...))).Finished)
		})
	}
}

func sample() app.Overview {
	return overview(
		project("zeta", model.Report{Verdicts: []model.Verdict{
			verdict("review", "ui#48", model.VerdictStart, ""), verdict("fix", "ui#9", model.VerdictStart, ""),
			verdict("fix", "ui#1", model.VerdictWaits, "labels", "labels"), verdict("review", "ui#2", model.VerdictDone, "already done"),
		}, Titles: map[string]string{"ui#48": "Show the Clock"}, Types: map[string]string{"ui#48": "pr", "ui#9": "issue"}}),
		project("alpha", model.Report{
			Verdicts: []model.Verdict{verdict("review", "api#1", model.VerdictStart, ""), verdict("review", "api#2", model.VerdictStuck, "failed")},
			Active:   []model.Run{{ID: "r1", Rule: "work", Identity: "writer", ItemID: "api#3", ItemName: "api#3", Started: t0}},
		}),
	)
}

func TestOrderAndCounts(t *testing.T) {
	assert.Equal(t, []string{"api#3", "api#2", "api#1", "ui#9", "ui#48", "ui#1", "ui#2"}, names(all(sample())))
	rows, counts := Rows(sample(), Filter{}, t0)
	assert.Equal(t, []string{"api#3", "api#2", "api#1", "ui#9", "ui#48"}, names(rows))
	assert.Equal(t, map[State]int{Running: 1, Stuck: 1, Queued: 3, Waiting: 1, Done: 1}, counts)
}

func TestItemsThatNeedAPerson(t *testing.T) {
	report := model.Report{
		Verdicts: []model.Verdict{
			verdict("fix", "waits", model.VerdictWaits, "x", "x"), verdict("fix", "done", model.VerdictDone, "done"), verdict("fix", "starts", model.VerdictStart, ""),
			verdict("fix", "stuck", model.VerdictStuck, "x"), verdict("fix", "other", model.VerdictWaits, "x", "x"),
		},
		Attention: map[string]bool{"waits": true, "done": true, "starts": true, "stuck": true},
	}
	rows, counts := Rows(overview(project("p", report)), Filter{}, t0)
	assert.Equal(t, []string{"stuck", "done", "waits", "starts"}, names(rows), "shown without w, before what starts by itself")
	assert.Equal(t, []State{Stuck, NeedsYou, NeedsYou, Queued}, lo.Map(rows, func(row Row, _ int) State { return row.State }))
	assert.Equal(t, map[State]int{Stuck: 1, NeedsYou: 2, Queued: 1, Waiting: 1}, counts)
	assert.Equal(t, "needs you", rows[1].StateText())
}

func TestWhatAPersonShouldDo(t *testing.T) {
	report := model.Report{
		Verdicts: []model.Verdict{
			verdict("fix", "told", model.VerdictWaits, "x", "x"), verdict("fix", "untold", model.VerdictWaits, "x", "x"), verdict("fix", "stuck", model.VerdictStuck, "failed"),
		},
		Attention: map[string]bool{"told": true, "untold": true, "stuck": true},
		Todos:     map[string]string{"told": "close it", "stuck": "close it"},
	}
	rows, _ := Rows(overview(project("p", report)), Filter{}, t0)
	assert.Equal(t, []string{"stuck: failed", "told: close it", "untold: needs x"}, lo.Map(rows, func(row Row, _ int) string { return row.Name + ": " + row.Why }))
	rows, _ = Rows(overview(project("p", report)), Filter{Text: "close"}, t0)
	assert.Equal(t, []string{"told"}, names(rows), "the filter finds the text")
}

func TestSettlingItems(t *testing.T) {
	report := model.Report{
		Time: t0,
		Verdicts: []model.Verdict{
			verdict("fix", "waits", model.VerdictWaits, "x", "x"), verdict("fix", "settles", model.VerdictSettling, "until 18:01"), verdict("fix", "starts", model.VerdictStart, ""),
		},
		Attention: map[string]bool{"settles": true},
	}
	view := overview(project("p", report))
	rows, counts := Rows(view, Filter{}, t0)
	assert.Equal(t, []string{"starts", "settles"}, names(rows), "shown without w, after what is ready")
	assert.Equal(t, map[State]int{Queued: 1, Settling: 1, Waiting: 1}, counts)
	assert.Equal(t, "settling", rows[1].StateText())
	dir := Projects(view, t0)[0]
	assert.Equal(t, []int{1, 1}, []int{dir.Queued, dir.Settling})
}

func TestClosestItemsFirst(t *testing.T) {
	report := model.Report{Verdicts: []model.Verdict{
		verdict("fix", "a", model.VerdictNoMatch, "x", "x"), verdict("fix", "b", model.VerdictWaits, "x", "x", "y"), verdict("fix", "c", model.VerdictWaits, "x", "x"),
	}}
	assert.Equal(t, []string{"c", "b", "a"}, names(all(overview(project("p", report)))))
}

func TestFilters(t *testing.T) {
	for name, test := range map[string]struct {
		filter Filter
		want   []string
	}{
		"project":  {Filter{Project: "/alpha"}, []string{"api#3", "api#2", "api#1"}},
		"identity": {Filter{Identity: "writer"}, []string{"api#3", "ui#9"}},
		"both":     {Filter{Project: "/alpha", Identity: "reviewer"}, []string{"api#2", "api#1"}},
		"title":    {Filter{Text: "CLOCK"}, []string{"ui#48"}},
		"type":     {Filter{Type: "pr"}, []string{"ui#48"}},
		"one rule": {Filter{Rule: "fix", Waiting: true}, []string{"ui#9", "ui#1"}},
		"rule":     {Filter{Text: "review"}, []string{"api#2", "api#1", "ui#48"}},
		"why":      {Filter{Text: "failed"}, []string{"api#2"}},
		"waiting":  {Filter{Text: "ui", Waiting: true}, []string{"ui#9", "ui#48", "ui#1", "ui#2"}},
		"nothing":  {Filter{Text: "nope"}, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			rows, _ := Rows(sample(), test.filter, t0)
			assert.Equal(t, test.want, names(rows))
		})
	}
}

func TestRuleSeesItsOwnItems(t *testing.T) {
	report := model.Report{
		Verdicts: []model.Verdict{verdict("review", "a", model.VerdictRunning, "fix is running"), verdict("fix", "a", model.VerdictRunning, "run r1"), verdict("fix", "b", model.VerdictStuck, "failed")},
		Active:   []model.Run{{ID: "r1", Rule: "fix", Identity: "writer", ItemID: "a", ItemName: "a", Started: t0}},
	}
	view := overview(project("p", report))
	rows, _ := Rows(view, Filter{Rule: "review", Waiting: true}, t0)
	require.Len(t, rows, 1)
	assert.Equal(t, []any{Waiting, "review", "fix is running", "reviewer"}, []any{rows[0].State, rows[0].Rule, rows[0].Why, rows[0].Identity}, "another rule runs, not this one")

	rules := Rules(view, t0)
	assert.Equal(t, []string{"work", "review", "fix"}, lo.Map(rules, func(rule RuleRow, _ int) string { return rule.Name }))
	assert.Equal(t, []map[State]int{{}, {Waiting: 1}, {Running: 1, Stuck: 1}}, lo.Map(rules, func(rule RuleRow, _ int) map[State]int { return rule.Counts }))
	assert.Equal(t, "1", rules[2].Limit(), "an older service gives no limit")
	rules[2].MaxParallel = 2
	assert.Equal(t, "1/2", rules[2].Limit())
}

func TestProjects(t *testing.T) {
	never := app.ProjectView{Dir: "/never", Name: "never"}
	damaged := app.ProjectView{Dir: "/bad", Name: "bad", Err: errors.New("report.json: broken")}
	wrong := project("wrong", model.Report{ConfigError: "rules.hcl:1: x"})
	offline := project("offline", model.Report{Sources: []model.SourceReport{{Name: "prs", Error: "no network", Next: t0.Add(time.Minute)}}})
	stopped, silent := project("stopped", model.Report{}), project("silent", model.Report{})
	stopped.Running = false
	silent.Report.Time = t0.Add(-time.Hour)
	good := sample().Projects[1]
	good.Report.Sources = []model.SourceReport{{Name: "a", Next: t0.Add(3 * time.Minute), ItemIDs: []string{"1", "2"}}, {Name: "b", Next: t0.Add(40 * time.Second), ItemIDs: []string{"3"}}}
	good.Events = []model.Event{ended("work", "api#7", "exit 0")}

	rows := Projects(overview(never, damaged, wrong, offline, stopped, silent, good), t0)
	assert.Equal(t, []string{
		"has not run yet", "report.json: broken", "configuration error: rules.hcl:1: x", "last poll of prs failed: no network",
		"not running, last seen 18:00", "silent since 17:00", "running since 16:00",
	}, lo.Map(rows, func(row ProjectRow, _ int) string { return row.State }))
	assert.Equal(t, ProjectRow{
		Dir: "/alpha", Name: "alpha", State: "running since 16:00", Runs: "1/3", NextPoll: "40s", LastEvent: "17:00 end api#7", Items: 3, Queued: 1, Stuck: 1,
	}, rows[6])
	assert.True(t, rows[1].Problem)
	assert.False(t, rows[6].Problem)
}

func TestProblemOfAProject(t *testing.T) {
	never := app.ProjectView{Dir: "/p", Name: "p", Problem: "rules.hcl:1: no"}
	repaired := project("old", model.Report{ConfigError: "x"})
	repaired.Running = false
	rows := Projects(overview(never, repaired), t0)
	assert.Equal(t, []string{"rules.hcl:1: no", "not running, last seen 18:00"}, []string{rows[0].State, rows[1].State})
	assert.True(t, rows[0].Problem)
}

func TestEntriesOfOneItemAreOneRow(t *testing.T) {
	running := func(id, rule string) model.Run {
		return model.Run{ID: id, Rule: rule, Identity: "me", ItemID: "a", ItemName: "a", Started: t0.Add(-time.Minute)}
	}
	view := project("p", model.Report{
		Verdicts: []model.Verdict{verdict("ask[x]", "a", model.VerdictRunning, "run r1"), verdict("ask[y]", "a", model.VerdictRunning, "run r2"), verdict("fix", "a", model.VerdictRunning, "ask[x] is running")},
		Active:   []model.Run{running("r1", "ask[x]"), running("r2", "ask[y]")},
	})
	row := one(t, overview(view))
	assert.Equal(t, []string{"ask[x]", "as me, with ask[y]"}, []string{row.Rule, row.Why})
	rows, _ := Rows(overview(view), Filter{Rule: "ask[y]"}, t0)
	assert.Equal(t, "r2", rows[0].RunID, "as this rule sees it")

	p := open(t, overview(view))
	p.press("enter")
	assert.Regexp(t, `(?s)ask\[x\] +as +running.*ask\[y\] +as +running.*fix +as writer +waiting`, p.sees())
}
