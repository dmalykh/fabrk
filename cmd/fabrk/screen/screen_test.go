package screen

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// fake is a service that writes down what was asked.
type fake struct {
	view  app.Overview
	text  string
	err   error
	calls []string
	newer string
}

func (f *fake) Look(context.Context) app.Overview { return f.view }

func (f *fake) Tail(_ context.Context, dir, runID string) (string, error) {
	f.calls = append(f.calls, "tail "+dir+" "+runID)
	return f.text, f.err
}

func (f *fake) Retry(_ context.Context, dir, rule, itemID string) error {
	f.calls = append(f.calls, strings.Join([]string{"retry", dir, rule, itemID}, " "))
	return f.err
}

func (f *fake) Restart(_ context.Context, dir, rule, itemID string) error {
	f.calls = append(f.calls, strings.Join([]string{"restart", dir, rule, itemID}, " "))
	return f.err
}

func (f *fake) Do(_ context.Context, dir string, request model.Request) error {
	f.calls = append(f.calls, strings.TrimSpace(strings.Join([]string{string(request.Act), dir, request.Rule, request.ItemID, request.Note}, " ")))
	return f.err
}

func (f *fake) RunNow(_ context.Context, dir, rule string) error {
	f.calls = append(f.calls, "now "+dir+" "+rule)
	return f.err
}

func (f *fake) AddTask(_ context.Context, dir, trigger, title string) (string, error) {
	f.calls = append(f.calls, strings.Join([]string{"task", dir, trigger, title}, " "))
	return "task-1", f.err
}

func (f *fake) Answer(_ context.Context, dir, id, text string) error {
	f.calls = append(f.calls, strings.Join([]string{"answer", dir, id, text}, " "))
	return f.err
}

func (f *fake) Browse(_ context.Context, link string) error {
	f.calls = append(f.calls, "browse "+link)
	return f.err
}

func (f *fake) Start(context.Context) error { f.calls = append(f.calls, "start"); return f.err }
func (f *fake) Stop(context.Context) error  { f.calls = append(f.calls, "stop"); return f.err }

func (f *fake) Version() string                       { return "v0.10.0" }
func (f *fake) Newer(context.Context) (string, error) { return f.newer, f.err }
func (f *fake) UpgradeCommand() string                { return "brew update && brew upgrade fabrk" }

// person looks at a screen and presses keys.
type person struct {
	t      *testing.T
	data   *fake
	screen *Screen
}

func open(t *testing.T, view app.Overview) *person {
	t.Helper()
	data := &fake{view: view}
	p := &person{t: t, data: data, screen: New(t.Context(), data)}
	p.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	p.look()
	return p
}

func (p *person) send(msg tea.Msg) {
	p.t.Helper()
	_, cmd := p.screen.Update(msg)
	p.do(cmd)
}

// do runs what the screen asked for, without the pause until the next look.
func (p *person) do(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	answer := make(chan tea.Msg, 1)
	go func() { answer <- cmd() }()
	select {
	case msg := <-answer:
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, cmd := range batch {
				p.do(cmd)
			}
			return
		}
		p.send(msg)
	case <-time.After(20 * time.Millisecond):
	}
}

func (p *person) look() {
	p.t.Helper()
	p.send(lookMsg{view: p.data.view, at: t0})
}

var special = map[string]tea.Key{
	"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}, "up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown}, "backspace": {Code: tea.KeyBackspace}, "tab": {Code: tea.KeyTab},
	"ctrl+f": {Code: 'f', Mod: tea.ModCtrl}, "ctrl+b": {Code: 'b', Mod: tea.ModCtrl}, "ctrl+u": {Code: 'u', Mod: tea.ModCtrl},
	"ctrl+c": {Code: 'c', Mod: tea.ModCtrl}, "G": {Code: 'g', ShiftedCode: 'G', Text: "G", Mod: tea.ModShift}, "T": {Code: 't', ShiftedCode: 'T', Text: "T", Mod: tea.ModShift},
}

func keyOf(name string) tea.KeyPressMsg {
	if key, ok := special[name]; ok {
		return tea.KeyPressMsg(key)
	}
	return tea.KeyPressMsg{Code: []rune(name)[0], Text: name}
}

func (p *person) press(names ...string) *person {
	p.t.Helper()
	for _, name := range names {
		p.send(keyOf(name))
	}
	return p
}

func (p *person) write(text string) *person { return p.press(strings.Split(text, "")...) }

func (p *person) sees() string { return ansi.Strip(p.screen.View().Content) }

func (p *person) lines() []string { return strings.Split(p.sees(), "\n") }

// inside is a line without the frame around it.
func inside(line string) string { return strings.Trim(line, "│ ") }

func (p *person) command(text string) *person { return p.press(":").write(text).press("enter") }

// marked is the selected row.
func (p *person) marked() string {
	for _, line := range strings.Split(p.screen.View().Content, "\n") {
		if strings.Contains(line, "\x1b[7m") {
			return inside(ansi.Strip(line))
		}
	}
	return ""
}

func (p *person) hasItems(names ...string) {
	p.t.Helper()
	for _, name := range []string{"api#1", "api#2", "api#3", "ui#1", "ui#2", "ui#9", "ui#48"} {
		found := lo.SomeBy(p.lines(), func(line string) bool { return strings.HasPrefix(inside(line), name+" ") })
		assert.Equal(p.t, lo.Contains(names, name), found, "%s in\n%s", name, p.sees())
	}
}

func TestFirstLook(t *testing.T) {
	p := &person{t: t, data: &fake{}, screen: New(t.Context(), &fake{})}
	assert.Empty(t, p.sees(), "before the size is known")
	p.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	assert.Contains(t, p.sees(), "reading")

	p = open(t, sample())
	assert.True(t, p.screen.View().AltScreen)
	assert.Regexp(t, `^Service: +running since 16:00 `, p.lines()[0])
	assert.Regexp(t, `^Project: +all `, p.lines()[1])
	assert.Regexp(t, `^Identity: +all `, p.lines()[2])
	assert.Regexp(t, `^Items: +1 running  3 queued  1 stuck  1 waiting `, p.lines()[3])
	assert.Regexp(t, `^┌─+ Items\(all\)\[5\] ─+┐$`, p.lines()[5])
	assert.Regexp(t, `^<items>`, p.lines()[28])
	for _, hint := range []string{"<?> Help", "<:q> Quit", "<enter> Open", "<l> Output", "<0> all", "<1> zeta", "<2> alpha"} {
		assert.Regexp(t, strings.NewReplacer("?", `\?`, "> ", "> +").Replace(hint), strings.Join(p.lines()[:5], "\n"))
	}
	assert.Regexp(t, `ITEM +TYPE +TITLE +RULE +IDENTITY +STATE +FINISHED +WHY`, p.sees())
	assert.Regexp(t, `ui#48 +pr +Show the Clock +review +reviewer +queued +- +starts now`, p.sees())
	p.hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48")
	p.press("w").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48", "ui#1", "ui#2")
	p.press("w").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48")
}

func TestFilterKeys(t *testing.T) {
	p := open(t, sample())
	p.press("p").hasItems("ui#9", "ui#48")
	assert.Contains(t, p.sees(), "Items(zeta)[2]")
	p.press("p").hasItems("api#1", "api#2", "api#3")
	p.press("i").hasItems("api#1", "api#2")
	assert.Contains(t, p.sees(), "Items(alpha, reviewer)[2]")
	p.press("i").hasItems("api#3")
	p.press("i", "p").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48")

	p.press("/").write("uix").press("backspace").hasItems("ui#9", "ui#48")
	assert.Contains(t, p.lines()[6], "/ui")
	p.press("enter").hasItems("ui#9", "ui#48")
	assert.Contains(t, p.sees(), "Items(all)[2] </ui>")
	p.press("esc").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48")
	p.press("/").write("ui").press("esc").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48")
	p.press("/").write("q").press("enter")
	assert.Contains(t, p.sees(), "no items fit, esc clears the filters", "q is a letter here")
	p.press("q", "/")
	p.send(tea.PasteMsg{Content: "ui#4\x1b[2J\n"})
	p.hasItems("ui#48")
}

func TestSelectionStays(t *testing.T) {
	p := open(t, sample())
	assert.Contains(t, p.marked(), "api#3")
	p.press("down", "j", "j")
	assert.Contains(t, p.marked(), "ui#9")

	more := project("beta", model.Report{Verdicts: []model.Verdict{verdict("fix", "new#1", model.VerdictStuck, "x")}})
	p.data.view.Projects = append(p.data.view.Projects, more)
	p.look()
	assert.Contains(t, p.marked(), "ui#9", "a row came above it")

	p.data.view = overview(sample().Projects[0], more)
	p.data.view.Projects[0].Report.Verdicts = p.data.view.Projects[0].Report.Verdicts[:1]
	p.look()
	assert.Contains(t, p.marked(), "ui#48", "its row left")
	p.press("G", "down", "down")
	assert.Contains(t, p.marked(), "ui#48")
	p.press("g")
	assert.Contains(t, p.marked(), "new#1")
}

func many(count int) app.Overview {
	const title = "一二三四五六七八九十 a long title that goes on and on"
	report := model.Report{Titles: map[string]string{}}
	for index := range count {
		id := fmt.Sprintf("repo#%d", index)
		report.Titles[id] = title
		report.Verdicts = append(report.Verdicts, verdict("review", id, model.VerdictStuck, "failed 4 times, last: run abc: exit 1 "+strings.Repeat("long ", 30)))
	}
	return overview(project("p", report, ended("work", "repo#0", "exit 0"), ended("review", "repo#0", strings.Repeat("x", 300))))
}

func TestSizes(t *testing.T) {
	for _, size := range [][2]int{{40, 10}, {80, 24}, {200, 50}, {10, 3}, {1, 1}, {500, 5}, {60, 18}, {59, 40}, {120, 12}} {
		p := open(t, many(100))
		p.data.text = strings.Repeat("一二三 out ", 5000)
		p.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		check := func(where string) {
			lines := p.lines()
			assert.LessOrEqual(t, len(lines), size[1], "%s %v", where, size)
			for _, line := range lines {
				assert.LessOrEqual(t, lipgloss.Width(line), size[0], "%s %v: %q", where, size, line)
			}
		}
		check("items")
		p.press("G")
		check("last item")
		if size[1] >= 10 {
			assert.Contains(t, p.marked(), "repo#99")
			assert.Contains(t, p.marked(), "stuck")
		}
		p.press("g", "enter")
		check("item")
		p.press("enter")
		check("output")
		for _, list := range []string{"rules", "dirs", "events", "help"} {
			p.press(":").write(list).press("enter")
			check(list)
		}
		p.press("/").write(strings.Repeat("long", 100))
		check("input")
	}
}

func TestColumnsStayAligned(t *testing.T) {
	view := many(3)
	view.Projects[0].Report.Titles["repo#1"] = "short"
	p := open(t, view)
	var columns []int
	for _, line := range p.lines() {
		if before, _, found := strings.Cut(line, " stuck "); found && strings.HasPrefix(inside(line), "repo#") {
			columns = append(columns, lipgloss.Width(before))
		}
	}
	require.Len(t, columns, 3)
	assert.Len(t, lo.Uniq(columns), 1)
}

func TestLongReasonLeavesRoomForTheTitle(t *testing.T) {
	const title = "Show the clock in the header"
	long := "contains(item.labels, \"ready\")   [item.labels = " + strings.Repeat("x", 200) + "]"
	view := overview(project("a-long-project-name", model.Report{
		Titles: map[string]string{"ui#1": title}, Verdicts: []model.Verdict{verdict("review", "ui#1", model.VerdictStuck, long)},
	}, model.Event{Type: model.EventStuck, Item: "ui#1", Rule: "review", Reason: long, Time: t0}))
	p := open(t, view)
	assert.Contains(t, p.sees(), title)
	assert.Contains(t, p.sees(), "contains(item.labels")
	p.press(":").write("events").press("enter")
	assert.Contains(t, p.sees(), "24 Dec 18:00:00")
	assert.Contains(t, p.sees(), "a-long-project-name")
}

func TestEmpty(t *testing.T) {
	assert.Contains(t, open(t, app.Overview{}).sees(), "no directories added yet, add one with: fabrk add <dir>")
	assert.Contains(t, open(t, app.Overview{Err: errors.New("dirs.json: broken")}).sees(), "dirs.json: broken")
	never := app.Overview{Projects: []app.ProjectView{{Dir: "/p", Name: "p"}}}
	assert.Contains(t, open(t, never).sees(), "fabrk did not work here yet, s starts it")
	never.Running = true
	assert.Contains(t, open(t, never).sees(), "no items")
	quiet := open(t, overview(project("p", model.Report{Verdicts: []model.Verdict{verdict("fix", "a", model.VerdictWaits, "x", "x")}})))
	assert.Contains(t, quiet.sees(), "w shows 1 waiting or done")
}

func quits(p *person, name string) bool {
	_, cmd := p.screen.Update(keyOf(name))
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestCommands(t *testing.T) {
	view := sample()
	view.Projects[0].Events = []model.Event{
		ended("work", "ui#1", "exit 0"), {Type: model.EventReason, Item: "ui#1", Rule: "fix", Reason: "waits: labels", Time: t0},
		{Type: model.EventReload, Time: t0.Add(-time.Minute)},
	}
	view.Projects[1].Report.ConfigError = "rules.hcl:3: no"
	p := open(t, view)
	assert.Contains(t, p.sees(), "1 directory with a problem, see :dirs")

	p.press(":").write("dirs").press("enter")
	assert.Regexp(t, `zeta +running since 16:00`, p.sees())
	assert.Contains(t, p.sees(), "problem: configuration error: rules.hcl:3: no")
	p.press("down", "enter").hasItems("api#1", "api#2", "api#3")

	p.press("esc", ":").write("events").press("enter")
	assert.Regexp(t, `(?s)zeta +reload.*zeta +end +ui#1 +work +exit 0`, p.sees())
	assert.NotContains(t, p.sees(), "waits: labels")
	p.press("w")
	assert.Contains(t, p.sees(), "waits: labels")
	p.press("g", "enter")
	assert.Contains(t, p.sees(), "RULES")
	p.press("esc")
	assert.Contains(t, p.sees(), "Events(all)")

	p.press(":").write("nope").press("enter")
	assert.Contains(t, p.sees(), "unknown: nope")
	p.press("?")
	assert.Contains(t, p.sees(), "Start an item now, in any state")
}

func TestDirsShowTheFullPath(t *testing.T) {
	const path = "/Users/me/Documents/Projects/company/trustattic"
	view := sample()
	view.Projects[0].Dir = path
	p := open(t, view).command("dirs")
	assert.Regexp(t, path+" +running", p.sees())
	assert.Regexp(t, "/"+view.Projects[1].Name+" +", p.sees())

	p.send(tea.WindowSizeMsg{Width: 80, Height: 30})
	assert.Regexp(t, path+" +running", p.sees(), "other columns leave first")

	p.send(tea.WindowSizeMsg{Width: 50, Height: 30})
	assert.Regexp(t, `…\S*/company/trustattic +running`, p.sees(), "the end of the path stays")

	view.Projects[0].Report.ConfigError = "rules.hcl:3: no"
	p = open(t, view).command("dirs")
	p.send(tea.WindowSizeMsg{Width: 80, Height: 30})
	assert.Regexp(t, `…\S*/trustattic +problem: configuration error: rules.hcl:3: no`, p.sees())
}

func TestLeavingLikeK9s(t *testing.T) {
	for _, command := range []string{"q", "q!", "quit", "exit"} {
		p := open(t, sample())
		p.press(":").write(command)
		assert.True(t, quits(p, "enter"), command)
	}
	p := open(t, sample())
	assert.True(t, quits(p, "ctrl+c"))
	for _, name := range []string{"q", "esc"} {
		assert.False(t, quits(p, name), "%s never leaves the screen", name)
	}
	p.press("/")
	assert.False(t, quits(p, "q"))
	assert.True(t, quits(p, "ctrl+c"))
}

func TestQGoesBack(t *testing.T) {
	for _, back := range []string{"q", "esc"} {
		p := open(t, busyItem(false))
		p.press("/").write("b#7").press("enter", "enter", "enter")
		assert.Contains(t, p.sees(), "Output(")
		assert.Contains(t, p.sees(), "<items> <b#7> <output>")
		p.press("?")
		assert.Contains(t, p.sees(), "KEYS")
		p.press(back)
		assert.Contains(t, p.sees(), "Output(")
		p.press(back)
		assert.Contains(t, p.sees(), "HISTORY")
		p.press(back)
		assert.Contains(t, p.sees(), "Items(all)[1] </b#7>")
		p.press(back)
		assert.Contains(t, p.sees(), "Items(all)[2]")
		p.press(back)
		assert.Contains(t, p.sees(), "Items(all)[2]")
	}
}

func TestProjectNumbers(t *testing.T) {
	p := open(t, sample())
	p.press("2").hasItems("api#1", "api#2", "api#3")
	p.press("1").hasItems("ui#9", "ui#48")
	p.press("9").hasItems("ui#9", "ui#48")
	p.press("0").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48")
}

func TestViewHistory(t *testing.T) {
	p := open(t, sample())
	at := func(name string) {
		t.Helper()
		assert.Contains(t, p.sees(), " "+name+"(")
	}
	p.press("[", "]", "-")
	at("Items")
	p.command("dirs").command("events")
	at("Events")
	p.press("[")
	at("Dirs")
	p.press("[", "[")
	at("Items")
	p.press("]")
	at("Dirs")
	p.press("-")
	at("Items")
	p.press("-")
	at("Dirs")
}

func TestPromptShowsTheCommands(t *testing.T) {
	p := open(t, sample())
	const everything = "items  rules  triggers  dirs  events  help  quit"
	p.press(":")
	assert.Regexp(t, `│ : {20,24}`+everything+` +│`, p.sees())
	p.write("e")
	assert.Regexp(t, `│ :events {14,18}events +│`, p.sees(), "only what fits, next to the cursor")
	p.press("backspace").write("x")
	assert.Regexp(t, `│ :x {19,23}no such command, there is: +`+everything+` +│`, p.sees(), "nothing fits, so all of them")
	p.press("enter")
	assert.Contains(t, p.sees(), "unknown: x, there is: items, rules, triggers, dirs, events, help, quit")

	p.press("/")
	assert.NotContains(t, p.sees(), everything, "a filter is any text")
	p.press("esc", ":").write(strings.Repeat("x", 90))
	assert.NotContains(t, p.sees(), everything, "no room")

	p = open(t, sample())
	p.send(tea.WindowSizeMsg{Width: 60, Height: 12})
	p.press(":")
	assert.Contains(t, p.lines()[len(p.lines())-1], everything)
	p.send(tea.WindowSizeMsg{Width: 30, Height: 12})
	assert.NotContains(t, p.sees(), "items  rules")
}

func TestPrompt(t *testing.T) {
	p := open(t, sample())
	p.press(":").write("ev").press("tab", "enter")
	assert.Contains(t, p.sees(), "Events(")
	p.press(":").write("nonsense").press("ctrl+u").write("dirs").press("enter")
	assert.Contains(t, p.sees(), "Dirs(")
	p.press(":", "backspace").command("items")
	assert.Contains(t, p.sees(), "Items(", "backspace leaves an empty prompt")
}

func TestSettlingIsCounted(t *testing.T) {
	view := sample()
	view.Projects[0].Report.Verdicts[0] = verdict("review", "ui#48", model.VerdictSettling, "until 18:01")
	p := open(t, view)
	assert.Regexp(t, `Items: +1 running  2 queued  1 settling  1 stuck  1 w`, p.lines()[3])
	assert.Regexp(t, `ui#48 +pr +Show the Clock +review +reviewer +settling +- +settles until 18:01`, p.sees())
	p.press("/").write("ui#").press("enter")
	assert.Regexp(t, `Items: +0 running  1 queued  1 settling  1 waiting `, p.lines()[3], "no zeros, there is little room")
	p.press("esc").command("rules")
	assert.Regexp(t, `RUNNING +QUEUED +SETTLING +STUCK`, p.sees())
	assert.Regexp(t, `review +zeta +reviewer +prs +\S+ +- +1 +- +-`, p.sees())
	p.command("dirs")
	assert.Regexp(t, `QUEUED +SETTLING +STUCK`, p.sees())
}

func TestNeedsYouHasItsOwnColor(t *testing.T) {
	view := sample()
	needsYou(&view, "ui#1")
	p := open(t, view)
	p.hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48", "ui#1")
	assert.Regexp(t, `Items: +1 running  3 queued  1 stuck  1 needs you`, p.sees())
	line, found := lo.Find(strings.Split(p.screen.View().Content, "\n"), func(line string) bool { return strings.Contains(line, "needs you") && strings.Contains(line, "ui#1") })
	require.True(t, found)
	assert.Contains(t, line, "\x1b[1;35m", "bold magenta")

	needsYou(&view, "ui#2")
	view.Projects[1].Report.Verdicts = nil
	view.Projects[0].Report.Verdicts = view.Projects[0].Report.Verdicts[2:]
	p = open(t, view)
	assert.Regexp(t, `Items: +1 running  2 need you  0 waiting`, p.sees())
}

// needsYou adds a rule that only asks, with an open question.
func needsYou(view *app.Overview, itemID string) {
	report := &view.Projects[0].Report
	report.Rules = append(report.Rules, model.RuleReport{Name: "close", Trigger: "prs", OnlyAsks: true, Text: model.RuleText{When: []string{"item.done"}, Question: `"Close it"`}})
	report.Verdicts = append(report.Verdicts, verdict("close", itemID, model.VerdictAsks, "Close it"))
	report.Questions = append(report.Questions, model.QuestionReport{ID: "q" + itemID, Rule: "close", ItemID: itemID, Name: itemID, Final: true, Text: "Close it", Asked: t0})
}

// click presses the mouse on a text.
func (p *person) click(text string) {
	p.t.Helper()
	for y, line := range p.lines() {
		if before, _, found := strings.Cut(line, text); found {
			p.send(tea.MouseClickMsg{X: lipgloss.Width(before) + 2, Y: y, Button: tea.MouseLeft})
			return
		}
	}
	require.Fail(p.t, "not visible", text)
}

func withLinks() app.Overview {
	view := busyItem(false)
	index := slices.IndexFunc(view.Projects, func(project app.ProjectView) bool { return len(project.Report.Active) > 0 })
	view.Projects = view.Projects[index : index+1]
	report := &view.Projects[0].Report
	id := report.Active[0].ItemID
	report.Links = map[string]string{id: "https://example.com/7"}
	report.Verdicts[0].Missing = []string{`length(item.blocked_by) == 0   [item.blocked_by = ["https://example.com/9"]]`}
	return view
}

func TestLinks(t *testing.T) {
	p := open(t, withLinks())
	p.press("o")
	assert.Equal(t, []string{"browse https://example.com/7"}, p.data.calls)
	assert.Contains(t, p.sees(), "opened https://example.com/7")

	p.press("enter")
	assert.Regexp(t, `│ Fix it   https://example.com/7 +│`, p.sees())
	p.data.calls = nil
	p.press("o")
	p.click("https://example.com/7")
	p.click("https://example.com/9")
	assert.Equal(t, []string{"browse https://example.com/7", "browse https://example.com/7", "browse https://example.com/9"}, p.data.calls)
	p.click("RULES")
	assert.Len(t, p.data.calls, 3, "a click elsewhere does nothing")
	p.send(tea.WindowSizeMsg{Width: 120, Height: 16})
	assert.Contains(t, p.sees(), "https://example.com/7", "also when the page is scrolled")

	p.data.err = errors.New("no browser")
	p.press("o")
	assert.Contains(t, p.sees(), "no browser")

	p = open(t, sample())
	p.press("o")
	assert.Contains(t, p.sees(), "api#3 has no link")
	assert.Empty(t, p.data.calls)
}

// hover moves the mouse to a text, and returns what the terminal is told.
func (p *person) hover(text string) string {
	p.t.Helper()
	for y, line := range p.lines() {
		if before, _, found := strings.Cut(line, text); found {
			_, cmd := p.screen.Update(tea.MouseMotionMsg{X: lipgloss.Width(before) + 2, Y: y})
			if cmd == nil {
				return ""
			}
			raw, _ := cmd().(tea.RawMsg)
			return fmt.Sprint(raw.Msg)
		}
	}
	require.Fail(p.t, "not visible", text)
	return ""
}

func TestPointerOverALink(t *testing.T) {
	const hand, arrow, underlined = "\x1b]22;pointer\x07", "\x1b]22;default\x07", `\x1b\[(\d+;)*4[;m]`
	p := open(t, withLinks())
	p.press("enter")
	assert.NotRegexp(t, underlined, p.screen.View().Content)
	assert.Equal(t, hand, p.hover("https://example.com/7"))
	assert.Regexp(t, underlined, p.screen.View().Content)
	assert.Contains(t, p.sees(), "https://example.com/7", "its text stays")
	assert.Empty(t, p.hover("example.com/7"), "it is a hand already")
	assert.Equal(t, arrow, p.hover("RULES"))
	assert.NotRegexp(t, underlined, p.screen.View().Content)
	assert.Empty(t, p.hover("RUNS"))
	assert.Empty(t, p.data.calls, "only a click opens it")

	p.hover("https://example.com/7")
	p.press("q")
	assert.NotRegexp(t, underlined, p.screen.View().Content, "the link is gone")
	assert.Equal(t, arrow, p.hover("ITEM"))
}

func TestCutLinkIsNotOpened(t *testing.T) {
	view := withLinks()
	view.Projects[0].Report.Verdicts[0].Missing = []string{"x   [https://example.com/" + strings.Repeat("a", 200) + "]"}
	p := open(t, view)
	p.press("enter")
	assert.Empty(t, p.hover("https://example.com/aaa"), "no hand")
	p.click("https://example.com/aaa")
	assert.Empty(t, p.data.calls)
	assert.Contains(t, p.sees(), "the link does not fit")
}

func TestMouseWheel(t *testing.T) {
	p := open(t, many(100))
	assert.Equal(t, tea.MouseModeAllMotion, p.screen.View().MouseMode)
	wheel := func(button tea.MouseButton) { p.send(tea.MouseWheelMsg{Button: button}) }
	wheel(tea.MouseWheelDown)
	wheel(tea.MouseWheelDown)
	assert.Contains(t, p.marked(), "repo#2")
	wheel(tea.MouseWheelUp)
	assert.Contains(t, p.marked(), "repo#1")
	wheel(tea.MouseWheelLeft)
	assert.Contains(t, p.marked(), "repo#1")

	p.press("s")
	wheel(tea.MouseWheelDown)
	assert.NotNil(t, p.screen.question, "only a key answers a question")
	p.press("n", "/")
	wheel(tea.MouseWheelDown)
	p.write("repo#7").press("enter")
	assert.Contains(t, p.sees(), "</repo#7>")

	p.press("?")
	p.send(tea.WindowSizeMsg{Width: 60, Height: 12})
	before := p.sees()
	wheel(tea.MouseWheelDown)
	assert.NotEqual(t, before, p.sees(), "the help scrolls too")
}

func TestPages(t *testing.T) {
	p := open(t, many(100))
	p.press("ctrl+f")
	assert.Regexp(t, `^repo#20 `, p.marked(), "20 rows are visible")
	p.press("ctrl+b")
	assert.Contains(t, p.marked(), "repo#0")
	p.press("space")
	assert.Contains(t, p.marked(), "repo#0", "space marks in k9s, so it does not move here")
	for range 40 {
		p.press("j")
	}
	assert.Contains(t, p.marked(), "repo#40")
	for range 40 {
		p.press("k")
	}
	assert.Contains(t, p.marked(), "repo#0")
}

func TestHelpFitsASmallScreen(t *testing.T) {
	p := open(t, sample())
	p.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	assert.Regexp(t, `<\?> +Help`, p.sees())
	assert.Regexp(t, `<:q> +Quit`, p.sees())
	p.send(tea.WindowSizeMsg{Width: 80, Height: 12})
	assert.Contains(t, p.sees(), "<?> Help")
	assert.Contains(t, p.sees(), "<:q> Quit")
	p.press("?")
	assert.NotContains(t, p.sees(), "nothing to do")
	p.press("G")
	assert.Contains(t, p.sees(), "nothing to do")
	p.press("enter").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48")
	p.press("?", "?").hasItems("api#1", "api#2", "api#3", "ui#9", "ui#48")
}

func TestEventsAreNewAfterALook(t *testing.T) {
	view := sample()
	view.Projects[0].Events = []model.Event{ended("work", "ui#1", "exit 0")}
	p := open(t, view)
	p.press(":").write("events").press("enter")
	assert.Contains(t, p.sees(), "exit 0")
	p.data.view.Projects[0].Events = append(p.data.view.Projects[0].Events, ended("fix", "ui#1", "exit 5"))
	p.look()
	assert.Contains(t, p.sees(), "exit 5")
	p.press("/").write("exit 5")
	assert.NotContains(t, p.sees(), "exit 0")
}

func TestVersion(t *testing.T) {
	p := open(t, app.Overview{})
	assert.Regexp(t, `^<items> +v0\.10\.0$`, p.lines()[28])
	p.data.newer = "v0.11.0"
	p.send(askMsg{})
	assert.Regexp(t, `^<items> +v0\.10\.0  v0\.11\.0 is available: brew update && brew upgrade fabrk$`, p.lines()[28])
	p.data.err = errors.New("offline")
	p.send(askMsg{})
	assert.Contains(t, p.sees(), "v0.11.0 is available", "a failed question changes nothing")
	p.send(tea.WindowSizeMsg{Width: 60, Height: 30})
	assert.Regexp(t, `^<items> +v0\.10\.0  v0\.11\.0 is available$`, p.lines()[28])
	p.send(tea.WindowSizeMsg{Width: 60, Height: 10})
	assert.Contains(t, p.lines()[0], "fabrk v0.10.0  v0.11.0 is available")
}
