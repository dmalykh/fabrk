package screen

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

func withTriggers() app.Overview {
	view := sample()
	view.Projects[0].Report.Triggers = []model.TriggerReport{
		{
			Name: "issues", Identity: "writer", Driver: "github", Every: 5 * time.Minute, Polled: t0.Add(-time.Minute), Next: t0.Add(4 * time.Minute), ItemIDs: []string{"a", "b"}, Rules: []string{"work"},
			Text: []model.Setting{{Name: "driver", Text: `"github"`}, {Name: "query", Text: `"org:x is:issue"`}, {Name: "filter", Text: "item.a ||\n  item.b"}},
		},
		{Name: "prs", Identity: "reviewer", Every: 90 * time.Second, Error: "no network", Polled: t0, Next: t0.Add(30 * time.Second), Rules: []string{"review", "fix"}, Text: []model.Setting{{Name: "command", Text: `"cat prs.json"`}}},
	}
	view.Projects[1].Report.Triggers = []model.TriggerReport{{Name: "issues", Rules: []string{"work"}}}
	return view
}

func TestTriggersList(t *testing.T) {
	p := open(t, withTriggers()).command("triggers")
	assert.Contains(t, p.sees(), "Triggers(all)[3]")
	assert.Regexp(t, `TRIGGER +PROJECT +IDENTITY +FROM +ITEMS +EVERY +NEXT +STATE +RULES +ASKS FOR`, p.sees())
	assert.Regexp(t, `issues +zeta +writer +github +2 +5m +4m +ok, 17:59 +work +"org:x is:issue"`, p.sees())
	assert.Regexp(t, `prs +zeta +reviewer +command +- +1m30s +30s +failed: no network +review, fix +"cat prs.json"`, p.sees())
	assert.Regexp(t, `issues +alpha +- +- +- +- +- +not polled yet +work`, p.sees())

	p.press("i")
	assert.Contains(t, p.sees(), "Triggers(reviewer)[1]")
	p.press("esc", "/").write("org:x").press("enter")
	assert.Contains(t, p.sees(), "Triggers(all)[1]")
	p.press("esc", "1")
	assert.Contains(t, p.sees(), "Triggers(zeta)[2]")
}

func TestItemsOfATrigger(t *testing.T) {
	p := open(t, withTriggers()).command("triggers").press("down", "enter")
	p.hasItems("ui#9", "ui#48", "ui#1", "ui#2")
	assert.Contains(t, p.sees(), "Items(zeta, prs)[4]", "also those that wait")
	p.press("esc").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48", "ui#1", "ui#2")
}

func TestTriggerPage(t *testing.T) {
	p := open(t, withTriggers()).command("triggers").press("d")
	for _, want := range []string{
		`Trigger\(zeta/issues\)`, `State +ok, 17:59`, `Items +2`, `Rules +work`, `Identity +writer`, `Every +5m`, `Next poll +in 4m`, `<triggers> <issues>`,
		`DRIVER +│\n│ +"github"`, `QUERY +│\n│ +"org:x is:issue"`, `FILTER +│\n│ +item.a \|\| +│\n│ +item.b`,
	} {
		assert.Regexp(t, want, p.sees())
	}
	p.press("q")
	assert.Contains(t, p.marked(), "issues")
	p.press("G", "d")
	assert.Contains(t, p.sees(), "The service is older than this screen")
}
