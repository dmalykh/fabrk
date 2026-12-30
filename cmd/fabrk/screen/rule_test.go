package screen

import (
	"errors"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

func withRules() app.Overview {
	view := sample()
	view.Projects[0].Report.Rules[1] = model.RuleReport{
		Name: "review", Trigger: "prs", Identity: "reviewer", Settle: 2 * time.Minute, Timeout: 90 * time.Minute, Retries: 3, MaxParallel: 2,
		Text: model.RuleText{When: []string{"item.ready", "!item.draft"}, DoneWhen: []string{"item.reviewed"}, Key: "item.head_sha", Workdir: `"~/work"`, Run: "<<-EOT\n  first\n  second\nEOT"},
	}
	return view
}

func TestTypeAndRuleKeys(t *testing.T) {
	p := open(t, sample())
	p.press("t").hasItems("ui#9")
	assert.Contains(t, p.sees(), "Items(issue)[1]")
	p.press("t").hasItems("ui#48")
	p.press("t", "R").hasItems("ui#9")
	assert.Contains(t, p.sees(), "Items(fix)[1]")
	p.press("w").hasItems("ui#9", "ui#1")
	p.press("w", "R").hasItems("api#1", "api#2", "ui#48")
	p.press("q").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48")

	p.press("/").write("reviewer").press("enter").hasItems("api#1", "api#2", "ui#48")
}

func TestRulesList(t *testing.T) {
	p := open(t, withRules()).command("rules")
	assert.Contains(t, p.sees(), "Rules(all)[6]")
	assert.Regexp(t, `RULE +PROJECT +IDENTITY +TRIGGER +RUNNING +QUEUED +SETTLING +STUCK +WAITING +WHEN`, p.sees())
	assert.Regexp(t, `review +zeta +reviewer +prs +0/2 +1 +- +- +- +item.ready && !item.draft`, p.sees())
	assert.Regexp(t, `work +alpha +writer +issues +1 +- +- +- +- +always`, p.sees())

	p.press("i")
	assert.Contains(t, p.sees(), "Rules(reviewer)[2]")
	p.press("1")
	assert.Contains(t, p.sees(), "Rules(zeta, reviewer)[1]")
	p.press("enter").hasItems("ui#48", "ui#2")
	assert.Contains(t, p.sees(), "Items(zeta, review)[2]", "also those that wait")

	p = open(t, sample()).command("rules").press("/").write("draft").press("enter")
	assert.Contains(t, p.sees(), "Rules(all)[0]")
	p.press("d")
	assert.Contains(t, p.sees(), "Rules(all)[0]", "nothing to open")
}

func TestRulePage(t *testing.T) {
	p := open(t, withRules()).command("rules").press("down", "d")
	for _, want := range []string{
		`Rule\(zeta/review\)`, `Items +1 queued  1 done`, `Trigger +prs`, `Identity +reviewer`, `Workdir +"~/work"`, `Key +item.head_sha`, `Settle +2m`, `Timeout +1h30m`,
		`Retries +3`, `Max runs +no limit`, `Max parallel +2`, `Interactive +no`,
		`WHEN, all of +│\n│ +item.ready +│\n│ +!item.draft`, `DONE WHEN, all of +│\n│ +item.reviewed`, `<rules> <review>`,
	} {
		assert.Regexp(t, want, p.sees())
	}
	assert.NotContains(t, p.sees(), "STOP")
	p.press("G")
	assert.Regexp(t, `first +│\n│ +second`, p.sees())

	p.data.view.Projects[0].Report.Rules[1].Retries = 9
	p.look()
	p.press("g")
	assert.Regexp(t, `Retries +9`, p.sees(), "a changed configuration")
	p.press("q")
	assert.Contains(t, p.marked(), "review")

	p = open(t, sample()).command("rules").press("d")
	assert.Contains(t, p.sees(), "The service is older than this screen")
}

func TestRulePageCountsWhatIsFalse(t *testing.T) {
	view := withRules()
	view.Projects[0].Report.Verdicts = []model.Verdict{
		verdict("review", "a", model.VerdictWaits, "", "item.ready   [item.ready = false]"), verdict("review", "b", model.VerdictNoMatch, "", "item.ready   [item.ready = false]", "!item.draft"),
		verdict("review", "c", model.VerdictDone, "done"), verdict("fix", "d", model.VerdictWaits, "", "item.ready"),
	}
	view.Projects[0].Report.Verdicts[0].State = model.VerdictAsks
	p := open(t, view).command("rules")
	assert.Regexp(t, `review +zeta +reviewer +prs +0/2 +- +- +- +2 `, p.sees(), "an item that needs you waits too")
	p.press("down", "d")
	assert.Regexp(t, `Items +1 needs you  1 waiting  1 done`, p.sees())
	assert.Regexp(t, `false for 2 of 3 +item.ready +│\n│ +false for 1 of 3 +!item.draft `, p.sees())
}

func TestNarrowTableKeepsTheRule(t *testing.T) {
	p := open(t, sample())
	p.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	assert.Regexp(t, `ITEM +.*RULE +.*STATE`, p.sees())
}

func TestRunNowKey(t *testing.T) {
	view := withRules()
	p := open(t, view).command("rules")
	assert.Regexp(t, `<r> +Run now`, p.sees())
	p.press("/").write("fix").press("enter", "r")
	assert.Equal(t, []string{"now /zeta fix"}, p.data.calls)
	assert.Contains(t, p.sees(), "fix: asking the trigger…")

	now := func(rule, reason string, at time.Time) model.Event {
		return model.Event{Time: at, Type: model.EventNow, Rule: rule, Reason: reason}
	}
	later := time.Now().Add(time.Minute)
	events := &p.data.view.Projects[0].Events
	*events = []model.Event{now("fix", "an old answer", t0), now("review", "of another rule", later)}
	p.look()
	assert.Contains(t, p.sees(), "fix: asking the trigger…")
	*events = append(*events, now("fix", "2 started", later))
	p.press("down").look()
	assert.Contains(t, p.sees(), "fix: 2 started", "also after another key")
	p.press("down").look()
	assert.NotContains(t, p.sees(), "fix: 2 started", "said once")

	p.press("g", "d", "r")
	assert.Equal(t, []string{"now /zeta fix", "now /zeta fix"}, p.data.calls, "also on the page of the rule")
}

func TestRunNowNeedsTheService(t *testing.T) {
	view := withRules()
	view.Running = false
	p := open(t, view).command("rules").press("r")
	assert.Empty(t, p.data.calls)
	assert.Contains(t, p.sees(), "fabrk does not run, start it with s")
}

func TestRunNowFails(t *testing.T) {
	p := open(t, withRules()).command("rules")
	p.data.err = errors.New("no\x1b[2J disk")
	p.press("r")
	assert.Contains(t, p.sees(), "no disk")
	p.press("/").write("no such rule").press("enter", "r")
	assert.Len(t, p.data.calls, 1)
}

func TestUsageText(t *testing.T) {
	assert.Equal(t, "-", usageText(model.UsageReport{}))
	assert.Equal(t, "12.50 in 24h, limit 20, 1 of 3 runs did not say it and count as an average one", usageText(model.UsageReport{Used: 12.5, Max: 20, Runs: 3, Guessed: 1}))
}
