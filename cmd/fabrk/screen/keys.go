package screen

import (
	"slices"
	"strconv"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
)

// The keys are those of k9s wherever both have the same thing.
var (
	keyUp     = bind("↑/k", "Up", "up", "k")
	keyDown   = bind("↓/j", "Down", "down", "j")
	keyPgUp   = bind("ctrl-b", "Page up", "pgup", "ctrl+b")
	keyPgDown = bind("ctrl-f", "Page down", "pgdown", "ctrl+f")
	keyTop    = bind("g", "Go to the top", "g", "home")
	keyBottom = bind("G", "Go to the bottom", "G", "end")
	keyQuit   = bind("ctrl-c", "Quit", "ctrl+c")
	keyTask   = bind("n", "New task", "n")
	keyAnswer = bind("a", "Answer", "a")
)

func bind(shown, what string, keys ...string) key.Binding {
	return key.NewBinding(key.WithKeys(keys...), key.WithHelp("<"+shown+">", what))
}

func tableKeys() table.KeyMap {
	return table.KeyMap{LineUp: keyUp, LineDown: keyDown, PageUp: keyPgUp, PageDown: keyPgDown, GotoTop: keyTop, GotoBottom: keyBottom}
}

func textKeys() viewport.KeyMap {
	return viewport.KeyMap{Up: keyUp, Down: keyDown, PageUp: keyPgUp, PageDown: keyPgDown}
}

// action is what a key does on some pages.
type action struct {
	key.Binding
	about string // for the help, when the name says too little
	pages []page // none means all
	menu  bool   // it is always visible, not only in the help
	do    func(*Screen) tea.Cmd
}

func (a action) on(page page) bool { return len(a.pages) == 0 || slices.Contains(a.pages, page) }

func plain(do func(*Screen)) func(*Screen) tea.Cmd {
	return func(s *Screen) tea.Cmd {
		do(s)
		return nil
	}
}

// newActions returns all actions in the order of the menu. The first one that is on a page wins.
func newActions() []action {
	filtered, narrowed := []page{pageItems, pageEvents}, []page{pageItems, pageEvents, pageRules, pageSources}
	return []action{
		{Binding: bind("?", "Help", "?"), menu: true, do: plain((*Screen).help)},
		{Binding: bind(":q", "Quit", ":q"), about: "Leave the screen, everything goes on", menu: true}, // written in the prompt
		{Binding: bind("q", "Back", "q", "esc"), about: "Back, or clear the filters; also esc", menu: true, do: plain((*Screen).back)},
		{Binding: bind("enter", "Back", "enter"), pages: []page{pageHelp}, do: plain((*Screen).back)},
		{Binding: bind("enter", "Open", "enter"), about: "Open an item, a run, the items of a rule", pages: []page{pageItems, pageRules, pageSources, pageDirs, pageEvents, pageItem}, menu: true, do: (*Screen).enter},
		{Binding: bind("d", "Describe", "d"), about: "Open an item", pages: filtered, do: (*Screen).enter},
		{Binding: bind("d", "Describe", "d"), about: "All settings of a rule or a trigger", pages: []page{pageRules, pageSources}, menu: true, do: (*Screen).describe},
		{Binding: bind("l", "Output", "l"), about: "Output of the newest run", pages: []page{pageItems, pageItem}, menu: true, do: (*Screen).openNewest},
		{Binding: bind("o", "Browser", "o"), about: "Open the page of an item; a click opens any link", pages: []page{pageItems, pageItem, pageOutput}, menu: true, do: (*Screen).openLink},
		{Binding: bind("r", "Restart", "r"), about: "Start an item now, in any state", pages: []page{pageItems, pageItem, pageOutput}, menu: true, do: (*Screen).pressRestart},
		{Binding: bind("r", "Run now", "r"), about: "On a rule: run it now, without its pauses", pages: []page{pageRules, pageRule}, menu: true, do: (*Screen).pressRunNow},
		{Binding: bind("c", "Comment", "c"), about: "Start an item again with a note for its command", pages: []page{pageItems, pageItem, pageOutput}, do: plain((*Screen).askNote)},
		{Binding: bind("x", "Skip", "x"), about: "Stop an item and leave it alone, or take it back", pages: []page{pageItems, pageItem, pageOutput}, do: (*Screen).pressSkip},
		{Binding: bind("m", "Mark done", "m"), about: "The rule in the line is done with the item, without a run", pages: []page{pageItems, pageItem, pageOutput}, do: (*Screen).pressDone},
		{Binding: bind("P", "Pause", "P"), about: "Start nothing new in the project, or go on", pages: []page{pageItems, pageRules, pageSources, pageDirs, pageEvents}, do: (*Screen).pressPause},
		{Binding: bind("u", "Poll", "u"), about: "Ask all triggers of the project now", pages: []page{pageItems, pageRules, pageSources, pageDirs}, do: (*Screen).pressPoll},
		{Binding: bind("w", "Waiting", "w"), about: "Also show what waits or is done", pages: filtered, menu: true, do: plain(func(s *Screen) { s.filter.Waiting = !s.filter.Waiting })},
		{Binding: bind("s", "Autoscroll", "s"), about: "In the output: follow it, or stay", pages: []page{pageOutput}, menu: true, do: plain(func(s *Screen) { s.output.stay = !s.output.stay })},
		{Binding: bind("s", "Start/stop", "s"), about: "Elsewhere: start or stop the service", pages: []page{pageItems, pageRules, pageSources, pageDirs, pageEvents, pageItem}, menu: true, do: (*Screen).pressService},
		{Binding: bind("/", "Filter", "/"), about: "Filter by text", pages: narrowed, menu: true, do: plain(func(s *Screen) { s.ask("/", s.filter.Text) })},
		{Binding: bind(":", "Command", ":"), about: "Command, for example :triggers", menu: true, do: plain(func(s *Screen) { s.ask(":", "") })},
		{Binding: bind("i", "Identity", "i"), about: "Next identity", pages: narrowed, menu: true, do: plain(func(s *Screen) { s.filter.Identity = next(s.identities(), s.filter.Identity) })},
		{Binding: bind("t", "Type", "t"), about: "Next type: pr, issue, …", pages: filtered, menu: true, do: plain(func(s *Screen) { s.filter.Type = next(s.types(), s.filter.Type) })},
		{Binding: bind("R", "Rule", "R"), about: "Next rule", pages: filtered, menu: true, do: plain(func(s *Screen) { s.filter.Rule = next(s.ruleNames(), s.filter.Rule) })},
		{Binding: keyAnswer, about: "Answer the question of an item that needs you", pages: []page{pageItems, pageItem, pageOutput}, menu: true, do: plain((*Screen).askAnswer)},
		{Binding: keyTask, about: "Write a task for a trigger with the driver manual", pages: []page{pageItems, pageSources}, menu: true, do: plain((*Screen).askTask)},
		{Binding: bind("T", "Tree", "T"), about: "Items under their parent, or one list", pages: []page{pageItems}, menu: true, do: plain(func(s *Screen) { s.flat = !s.flat })},
		{Binding: bind("p", "Project", "p"), about: "Next project", pages: narrowed, do: plain(func(s *Screen) { s.filter.Project = next(s.projectDirs(), s.filter.Project) })},
		{Binding: bind("0-9", "Project", "0", "1", "2", "3", "4", "5", "6", "7", "8", "9"), about: "One project, 0 is all", pages: narrowed},
		{Binding: bind("-", "Last view", "-"), about: "Last view", do: plain(func(s *Screen) { s.goTo(s.last) })},
		{Binding: bind("[", "View back", "["), about: "View back", do: plain(func(s *Screen) { s.walk(-1) })},
		{Binding: bind("]", "View forward", "]"), about: "View forward", do: plain(func(s *Screen) { s.walk(1) })},
	}
}

// menu returns the keys that are always visible on this page. The one for tasks needs a trigger that takes them, and the one for answers a question.
func (s *Screen) menu() []key.Binding {
	asking := lo.ContainsBy(s.view.Projects, func(project app.ProjectView) bool { return len(project.Report.Questions) > 0 })
	return lo.FilterMap(s.actions, func(action action, _ int) (key.Binding, bool) {
		return action.Binding, action.menu && action.on(s.page) && (action.Help() != keyTask.Help() || len(s.taskTriggers()) > 0) && (action.Help() != keyAnswer.Help() || asking)
	})
}

func (s *Screen) projectDirs() []string {
	return lo.Map(s.view.Projects, func(project app.ProjectView, _ int) string { return project.Dir })
}

// sorted returns the values that are in use, for a key that goes through them.
func sorted(values []string) []string {
	slices.Sort(values)
	return lo.Without(slices.Compact(values), "")
}

func (s *Screen) types() []string {
	return sorted(lo.FlatMap(s.view.Projects, func(project app.ProjectView, _ int) []string { return lo.Values(project.Report.Types) }))
}

func (s *Screen) ruleNames() []string {
	return sorted(lo.FilterMap(s.rules, func(rule RuleRow, _ int) (string, bool) {
		return rule.Name, s.filter.Project == "" || s.filter.Project == rule.Dir
	}))
}

// pickProject is about the keys 0 to 9.
func (s *Screen) pickProject(name string) {
	number, err := strconv.Atoi(name)
	dirs := s.projectDirs()
	switch {
	case err != nil || number > len(dirs):
	case number == 0:
		s.filter.Project = ""
	default:
		s.filter.Project = dirs[number-1]
	}
}
