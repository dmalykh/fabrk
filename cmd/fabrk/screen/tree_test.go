package screen

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// family makes items from "name" or "name<parent". Rows come in this order.
func family(texts ...string) []Row {
	return lo.Map(texts, func(text string, _ int) Row {
		name, parent, _ := strings.Cut(text, "<")
		return Row{Dir: "/p", ItemID: name, Name: name, Parent: parent}
	})
}

func drawn(branches []branch) []string {
	return lo.Map(branches, func(branch branch, _ int) string {
		return branch.lines + branch.Name + lo.Ternary(branch.above, " (above)", "")
	})
}

func TestTree(t *testing.T) {
	for name, test := range map[string]struct {
		rows, hidden []string
		want         []string
	}{
		"nothing":               {nil, nil, []string{}},
		"flat":                  {[]string{"b", "a"}, nil, []string{"b", "a"}},
		"under its parent":      {[]string{"a", "x", "b<a", "c<a"}, nil, []string{"a", "├─ b", "└─ c", "x"}},
		"three levels":          {[]string{"a", "b<a", "c<b", "d<a", "e<d"}, nil, []string{"a", "├─ b", "│  └─ c", "└─ d", "   └─ e"}},
		"the first moves all":   {[]string{"c<b", "x", "a", "d<a", "b<a"}, nil, []string{"a", "├─ b", "│  └─ c", "└─ d", "x"}},
		"hidden parents":        {[]string{"x", "c<b"}, []string{"a", "b<a", "d<a"}, []string{"x", "a (above)", "└─ b (above)", "   └─ c"}},
		"unknown parent":        {[]string{"a<gone", "b"}, nil, []string{"a", "b"}},
		"its own parent":        {[]string{"a<a", "b<a"}, nil, []string{"a", "└─ b"}},
		"a circle":              {[]string{"a<b", "b<a", "c<b"}, nil, []string{"a", "b", "└─ c"}},
		"under a hidden circle": {[]string{"c<b"}, []string{"a<b", "b<a"}, []string{"b (above)", "└─ c"}},
	} {
		t.Run(name, func(t *testing.T) {
			rows := family(test.rows...)
			assert.Equal(t, test.want, drawn(tree(rows, byKey(append(family(test.hidden...), rows...)))))
		})
	}
}

func TestTreeStaysInItsProject(t *testing.T) {
	rows := family("a", "b<a")
	rows[1].Dir = "/other"
	assert.Equal(t, []string{"a", "b"}, drawn(tree(rows, byKey(rows))))
}

// epic has a plan that waits with two tasks, one of them stuck and with a PR, and an item that starts.
func epic() app.Overview {
	return overview(project("p", model.Report{
		Verdicts: []model.Verdict{
			verdict("work", "plan#1", model.VerdictWaits, "x", "x"), verdict("work", "api#2", model.VerdictWaits, "x", "x"), verdict("work", "api#3", model.VerdictStuck, "failed"),
			verdict("review", "api#4", model.VerdictWaits, "x", "x"), verdict("work", "ui#5", model.VerdictStart, ""),
		},
		Parents: map[string]string{"api#2": "plan#1", "api#3": "plan#1", "api#4": "api#3"},
		Types:   map[string]string{"plan#1": "issue", "api#2": "issue", "api#3": "issue", "api#4": "pr", "ui#5": "issue"},
	}))
}

var itemCell = regexp.MustCompile(`^│ ([ │├└─]*\w+#\d+) `)

// tree returns the first column as it is on the screen.
func (p *person) tree() []string {
	return lo.FilterMap(p.lines(), func(line string, _ int) (string, bool) {
		found := itemCell.FindStringSubmatch(line)
		return strings.Join(lo.Drop(found, 1), ""), found != nil
	})
}

func TestTreeOnTheScreen(t *testing.T) {
	p := open(t, epic())
	assert.Equal(t, []string{"plan#1", "└─ api#3", "ui#5"}, p.tree(), "the parent of a stuck item is visible too")
	assert.Contains(t, p.sees(), "Items(all)[2]", "but it is not counted")
	assert.Equal(t, []string{"plan#1", "├─ api#3", "│  └─ api#4", "└─ api#2", "ui#5"}, p.press("w").tree())
	assert.Contains(t, p.sees(), "Items(all)[5]")

	assert.Equal(t, []string{"api#3", "ui#5", "api#2", "api#4", "plan#1"}, p.press("T").tree(), "one list, by state")
	assert.Equal(t, []string{"plan#1", "├─ api#3", "│  └─ api#4", "└─ api#2", "ui#5"}, p.press("T").tree())
	assert.Regexp(t, `<T> +Tree`, p.sees())
}

func TestFilterKeepsTheWayToAnItem(t *testing.T) {
	p := open(t, epic()).press("w")
	assert.Equal(t, []string{"plan#1", "└─ api#3", "   └─ api#4"}, p.press("/").write("api#4").press("enter").tree())
	assert.Contains(t, p.sees(), "Items(all)[1]")
	p.press("esc")
	p.screen.filter.Rule = "review"
	assert.Equal(t, []string{"plan#1", "└─ api#3", "   └─ api#4"}, p.tree(), "their rule is another one")
	p.screen.filter = Filter{Text: "nothing like this"}
	assert.Contains(t, p.sees(), "no items fit")
}

func TestParentThatOnlyShowsTheWay(t *testing.T) {
	p := open(t, epic())
	line, _ := lo.Find(strings.Split(p.screen.View().Content, "\n"), func(line string) bool { return strings.Contains(line, "api#3") })
	assert.Contains(t, line, alarm.Render("└─ api#3")[:5], "its own color")

	p.press("g")
	assert.Regexp(t, `^plan#1 `, p.marked(), "it can be selected")
	p.press("r")
	assert.Contains(t, p.sees(), "nothing failed, so there is nothing to retry")
	p.screen.filter.Rule = "review"
	p.press("w", "g", "r")
	assert.Contains(t, p.sees(), "nothing failed, so there is nothing to retry", "also when its rule does not fit")
	p.press("enter")
	assert.Contains(t, p.sees(), "<plan#1>")
}

func TestStuckParentThatOnlyShowsTheWay(t *testing.T) {
	view := epic()
	view.Projects[0].Report.Attention = map[string]bool{"plan#1": true}
	p := open(t, view)
	p.press("/").write("api#3").press("enter", "G")
	line, found := lo.Find(strings.Split(p.screen.View().Content, "\n"), func(line string) bool { return strings.Contains(ansi.Strip(line), " plan#1 ") })
	require.True(t, found)
	assert.Contains(t, line, faint.Render("x")[:4], "grey, whatever its state is")
	assert.NotContains(t, line, yours.Render("x")[:6])
}

func TestTreeInASmallScreen(t *testing.T) {
	p := open(t, epic()).press("w")
	p.send(tea.WindowSizeMsg{Width: 60, Height: 20})
	assert.Equal(t, []string{"plan#1", "├─ api#3", "│  └─ api#4", "└─ api#2", "ui#5"}, p.tree())
}
