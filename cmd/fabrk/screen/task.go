package screen

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
)

// taskSources are the sources that take a task, of the project of the filter.
func (s *Screen) taskSources() []SourceRow {
	return lo.Filter(s.feeds, func(source SourceRow, _ int) bool {
		return source.Driver == app.ManualDriver && (s.filter.Project == "" || s.filter.Project == source.Dir)
	})
}

// askTask opens the prompt for a task. The source that fits what is selected comes first.
func (s *Screen) askTask() {
	targets := s.taskSources()
	if len(targets) == 0 {
		s.notice, s.problem = `no source takes tasks: it needs driver = "manual", and fabrk must have worked with it once`, true
		return
	}
	selected := s.lists[s.page].key
	row, _ := s.current()
	rank := func(source SourceRow) int {
		switch {
		case s.page == pageSources && source.key() == selected:
			return 0
		case source.Dir == row.Dir:
			return 1
		default:
			return 2
		}
	}
	slices.SortStableFunc(targets, func(a, b SourceRow) int { return rank(a) - rank(b) })
	s.ask("", "")
	s.offer(targets)
}

// offer says where the task goes.
func (s *Screen) offer(targets []SourceRow) {
	s.targets = targets
	s.prompt.Prompt = "New task for " + targets[0].Project + "/" + targets[0].Name + lo.Ternary(len(targets) > 1, " (tab: another)", "") + ": "
}

func (s *Screen) pressTask(pressed tea.KeyPressMsg) tea.Cmd {
	switch name := pressed.String(); {
	case name == "tab":
		s.offer(append(slices.Clone(s.targets[1:]), s.targets[0]))
	case name == "esc", name == "backspace" && s.prompt.Value() == "":
		s.prompt.Blur()
	case name == "enter":
		s.prompt.Blur()
		if title := strings.TrimSpace(s.prompt.Value()); title != "" {
			return s.addTask(s.targets[0], title)
		}
	default:
		s.write(pressed)
	}
	return nil
}

func (s *Screen) addTask(target SourceRow, title string) tea.Cmd {
	after := ""
	switch {
	case len(target.Rules) == 0:
		after = ", but no rule uses this source"
	case !s.view.Running:
		after = ", it starts when fabrk runs"
	}
	return func() tea.Msg {
		id, err := s.source.AddTask(s.ctx, target.Dir, target.Name, title)
		return doneMsg{notice: id + " added to " + target.Project + "/" + target.Name + after, err: err}
	}
}
