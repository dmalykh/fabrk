package screen

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// taking is a view where some projects have a source for tasks.
func taking(dirs ...string) app.Overview {
	view := app.Overview{Running: true}
	for _, name := range []string{"api", "ui", "web"} {
		sources := []model.SourceReport{{Name: "issues", Driver: "github", Rules: []string{"do"}, Every: 1}}
		for _, dir := range dirs {
			if dir == name {
				sources = append(sources, model.SourceReport{Name: "tasks", Driver: app.ManualDriver, Rules: []string{"do"}, Every: 1})
			}
		}
		view.Projects = append(view.Projects, app.ProjectView{Dir: "/" + name, Name: name, Status: app.Status{Running: true, Report: model.Report{Time: t0, Sources: sources}}})
	}
	return view
}

func TestNewTask(t *testing.T) {
	p := open(t, taking("ui"))
	assert.Contains(t, p.sees(), "New task")
	assert.Contains(t, p.sees(), "<0>", "there is still room for the projects")
	p.press("n")
	assert.Contains(t, p.sees(), "New task for ui/tasks: ")
	p.write("Fix /it: nq")
	assert.Contains(t, p.sees(), "Fix /it: nq", "keys are text")
	p.press("enter")
	assert.Equal(t, []string{"task /ui tasks Fix /it: nq"}, p.source.calls)
	assert.Contains(t, p.sees(), "task-1 added to ui/tasks")
	assert.Empty(t, p.screen.filter.Text)
}

func TestNewTaskPicksTheSource(t *testing.T) {
	p := open(t, taking("api", "web"))
	p.press("n")
	assert.Contains(t, p.sees(), "New task for api/tasks (tab: another): ")
	p.write("Fix").press("tab")
	assert.Contains(t, p.sees(), "New task for web/tasks (tab: another): Fix")
	p.press("tab", "tab", "enter")
	assert.Equal(t, []string{"task /web tasks Fix"}, p.source.calls)

	p.press("3", "n")
	assert.Contains(t, p.sees(), "New task for web/tasks: ", "of the project of the filter")
	p.press("esc", "0").command("sources").sees()
	p.press("G", "n")
	assert.Contains(t, p.sees(), "New task for web/tasks (tab", "the selected one")
}

func TestNewTaskCanBeLeft(t *testing.T) {
	p := open(t, taking("ui"))
	p.press("/").write("abc").press("enter")
	p.press("n").write("x").press("esc")
	assert.Equal(t, "abc", p.screen.filter.Text, "the filter stays")
	p.press("n", "backspace", "n", "enter")
	p.press("n", " ", "enter")
	assert.False(t, p.screen.prompt.Focused())
	assert.Empty(t, p.source.calls)
	p.press(":")
	assert.NotContains(t, p.sees(), "New task for")
	assert.Contains(t, p.sees(), "events", "the prompt is for commands again")
}

func TestNewTaskPasteAndLongText(t *testing.T) {
	p := open(t, taking("ui"))
	p.press("n")
	long := strings.Repeat("word ", 60) + "end"
	p.send(tea.PasteMsg{Content: strings.Replace(long, " ", "\n", 1)})
	assert.Contains(t, p.sees(), "word end", "the end of a long text is visible")
	for _, line := range p.lines() {
		assert.LessOrEqual(t, len([]rune(line)), 120)
	}
	p.press("enter")
	assert.Equal(t, []string{"task /ui tasks " + long}, p.source.calls)
}

func TestNewTaskTellsProblems(t *testing.T) {
	p := open(t, taking())
	assert.NotContains(t, p.sees(), "New task")
	p.press("n")
	assert.Contains(t, p.sees(), `no source takes tasks: it needs driver = "manual"`)

	view := taking("ui")
	view.Running = false
	p = open(t, view)
	p.press("n").write("x").press("enter")
	assert.Contains(t, p.sees(), "it starts when fabrk runs")
	p.source.view.Projects[1].Report.Sources[1].Rules = nil
	p.look()
	p.press("n").write("x").press("enter")
	assert.Contains(t, p.sees(), "no rule uses this source")
	p.source.err = errors.New("disk full")
	p.press("n").write("x").press("enter")
	assert.Contains(t, p.sees(), "disk full")
}
