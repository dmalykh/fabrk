package screen

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

func withSources() app.Overview {
	view := sample()
	view.Projects[0].Report.Sources = []model.SourceReport{
		{
			Name: "issues", Identity: "writer", Driver: "github", Every: 5 * time.Minute, Polled: t0.Add(-time.Minute), Next: t0.Add(4 * time.Minute), ItemIDs: []string{"a", "b"}, Rules: []string{"work"},
			Text: []model.Setting{{Name: "driver", Text: `"github"`}, {Name: "query", Text: `"org:x is:issue"`}, {Name: "attention", Text: "item.a ||\n  item.b"}},
		},
		{Name: "prs", Identity: "reviewer", Every: 90 * time.Second, Error: "no network", Polled: t0, Next: t0.Add(30 * time.Second), Rules: []string{"review", "fix"}, Text: []model.Setting{{Name: "command", Text: `"cat prs.json"`}}},
	}
	view.Projects[1].Report.Sources = []model.SourceReport{{Name: "issues", Rules: []string{"work"}}}
	return view
}

func TestSourcesList(t *testing.T) {
	p := open(t, withSources()).command("sources")
	assert.Contains(t, p.sees(), "Sources(all)[3]")
	assert.Regexp(t, `SOURCE +PROJECT +IDENTITY +FROM +ITEMS +EVERY +NEXT +STATE +RULES +ASKS FOR`, p.sees())
	assert.Regexp(t, `issues +zeta +writer +github +2 +5m +4m +ok, 17:59 +work +"org:x is:issue"`, p.sees())
	assert.Regexp(t, `prs +zeta +reviewer +command +- +1m30s +30s +failed: no network +review, fix +"cat prs.json"`, p.sees())
	assert.Regexp(t, `issues +alpha +- +- +- +- +- +not polled yet +work`, p.sees())

	p.press("i")
	assert.Contains(t, p.sees(), "Sources(reviewer)[1]")
	p.press("esc", "/").write("org:x").press("enter")
	assert.Contains(t, p.sees(), "Sources(all)[1]")
	p.press("esc", "1")
	assert.Contains(t, p.sees(), "Sources(zeta)[2]")
}

func TestItemsOfASource(t *testing.T) {
	p := open(t, withSources()).command("sources").press("down", "enter")
	p.hasItems("ui#9", "ui#48", "ui#1", "ui#2")
	assert.Contains(t, p.sees(), "Items(zeta, prs)[4]", "also those that wait")
	p.press("esc").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48", "ui#1", "ui#2")
}

func TestSourcePage(t *testing.T) {
	p := open(t, withSources()).command("sources").press("d")
	for _, want := range []string{
		`Source\(zeta/issues\)`, `State +ok, 17:59`, `Items +2`, `Rules +work`, `Identity +writer`, `Every +5m`, `Next poll +in 4m`, `<sources> <issues>`,
		`DRIVER +│\n│ +"github"`, `QUERY +│\n│ +"org:x is:issue"`, `ATTENTION +│\n│ +item.a \|\| +│\n│ +item.b`,
	} {
		assert.Regexp(t, want, p.sees())
	}
	p.press("q")
	assert.Contains(t, p.marked(), "issues")
	p.press("G", "d")
	assert.Contains(t, p.sees(), "The service is older than this screen")
}
