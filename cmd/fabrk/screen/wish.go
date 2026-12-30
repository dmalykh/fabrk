package screen

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// Restart says which rules start an item again, as the key r does it. With force they start whatever their conditions say.
// Without the name of a rule it is the one in the line of the item, or all that gave up.
func Restart(project app.ProjectView, itemID, rule string) (rules []string, force bool, err error) {
	row, found := lo.Find(projectRows(project, "", time.Now()), func(row Row) bool { return row.ItemID == itemID })
	if !found {
		return nil, false, errors.New("the item is in no trigger now")
	}
	if rule != "" {
		wanted := lo.Filter(project.Report.Verdicts, func(verdict model.Verdict, _ int) bool {
			return verdict.ItemID == itemID && (verdict.Rule == rule || model.SameGroup(verdict.Rule, rule) && !strings.Contains(rule, "["))
		})
		if len(wanted) == 0 {
			return nil, false, fmt.Errorf("no rule %s sees %s", app.Clean(rule), row.Name)
		}
		project.Report.Verdicts = wanted
		rules := lo.Map(wanted, func(verdict model.Verdict, _ int) string { return verdict.Rule })
		project.Report.Active = lo.Filter(project.Report.Active, func(run model.Run, _ int) bool { return slices.Contains(rules, run.Rule) })
		row, _ = lo.Find(projectRows(project, "", time.Now()), func(row Row) bool { return row.ItemID == itemID })
	}
	wish := restartOf(row, project.Report.Verdicts)
	if wish.refusal != "" {
		return nil, false, errors.New(wish.refusal)
	}
	return wish.rules, wish.force, nil
}

// remark is a note that the prompt asks for.
type remark struct {
	row  Row
	wish restart
}

// askNote opens the prompt for a text that the next run of an item reads.
func (s *Screen) askNote() {
	row, found := s.current()
	if !found {
		return
	}
	wish := restartOf(row, s.project(row.Dir).Report.Verdicts)
	switch {
	case wish.refusal != "":
		s.notice, s.problem = wish.refusal, true
	case wish.force && !s.view.Running:
		s.notice, s.problem = notRunning, true
	default:
		s.ask("Start "+row.Name+" again with a note for "+strings.Join(wish.rules, ", ")+": ", "")
		s.remark = &remark{row: row, wish: wish}
	}
}

func (s *Screen) pressNote(pressed tea.KeyPressMsg) tea.Cmd {
	switch name := pressed.String(); {
	case name == "esc", name == "backspace" && s.prompt.Value() == "":
		s.prompt.Blur()
	case name == "enter":
		s.prompt.Blur()
		if text := strings.TrimSpace(s.prompt.Value()); text != "" {
			return s.restart(s.remark.row, s.remark.wish, text)
		}
	default:
		s.write(pressed)
	}
	return nil
}

// pressSkip takes an item out, or back in.
func (s *Screen) pressSkip() tea.Cmd {
	row, found := s.current()
	if !found {
		return nil
	}
	if lo.ContainsBy(s.project(row.Dir).Report.Skipped, func(skipped model.SkipReport) bool { return skipped.ItemID == row.ItemID }) {
		return s.do(row.Dir, model.Request{Act: model.ActUnskip, ItemID: row.ItemID}, row.Name+" is not skipped any more")
	}
	s.question = &question{text: "Skip " + row.Name + " until x is pressed again?" + lo.Ternary(row.State == Running, " Its command stops.", "") + " y/n", yes: func() tea.Cmd {
		return s.do(row.Dir, model.Request{Act: model.ActSkip, ItemID: row.ItemID}, row.Name+" is skipped")
	}}
	return nil
}

// pressDone finishes the work of the rule in the line without a run.
func (s *Screen) pressDone() tea.Cmd {
	row, found := s.current()
	refusal := ""
	switch {
	case !found:
		return nil
	case !s.view.Running:
		refusal = notRunning
	case row.State == Running:
		refusal = row.Name + " runs now, x stops it"
	case row.State >= Waiting:
		refusal = row.Rule + " would not start for " + row.Name + ", there is nothing to mark"
	}
	if refusal != "" {
		s.notice, s.problem = refusal, true
		return nil
	}
	s.question = &question{text: "Mark " + row.Rule + " as done for " + row.Name + ", without a run? y/n", yes: func() tea.Cmd {
		return s.do(row.Dir, model.Request{Act: model.ActDone, Rule: row.Rule, ItemID: row.ItemID}, row.Rule+" is done with "+row.Name)
	}}
	return nil
}

// chosenProject is the one that a key about a whole project means.
func (s *Screen) chosenProject() (app.ProjectView, bool) {
	dir := s.filter.Project
	if s.page == pageDirs {
		dir = s.lists[pageDirs].key
	} else if row, found := s.current(); found && dir == "" {
		dir = row.Dir
	}
	if dir == "" && len(s.view.Projects) == 1 {
		dir = s.view.Projects[0].Dir
	}
	return lo.Find(s.view.Projects, func(project app.ProjectView) bool { return project.Dir == dir })
}

func (s *Screen) pressPause() tea.Cmd {
	project, found := s.chosenProject()
	if !found {
		s.notice, s.problem = "choose a project first, for example with 1", true
		return nil
	}
	if !project.Report.Paused.IsZero() {
		return s.do(project.Dir, model.Request{Act: model.ActResume}, project.Name+" goes on")
	}
	s.question = &question{text: "Pause " + project.Name + "? Nothing new starts, running commands go on. y/n", yes: func() tea.Cmd {
		return s.do(project.Dir, model.Request{Act: model.ActPause}, project.Name+" is paused, P goes on")
	}}
	return nil
}

func (s *Screen) pressPoll() tea.Cmd {
	project, found := s.chosenProject()
	switch {
	case !found:
		s.notice, s.problem = "choose a project first, for example with 1", true
	case !s.view.Running:
		s.notice, s.problem = notRunning, true
	default:
		return s.do(project.Dir, model.Request{Act: model.ActPoll}, "all triggers of "+project.Name+" are asked now")
	}
	return nil
}

func (s *Screen) do(dir string, request model.Request, notice string) tea.Cmd {
	if !s.view.Running {
		notice += ", when fabrk runs"
	}
	return func() tea.Msg { return doneMsg{notice: notice, err: s.data.Do(s.ctx, dir, request)} }
}
