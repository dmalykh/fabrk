package screen

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// questionsAbout are the open questions about an item.
func questionsAbout(project app.ProjectView, itemID string) []model.QuestionReport {
	return lo.Filter(project.Report.Questions, func(question model.QuestionReport, _ int) bool { return question.ItemID == itemID })
}

// askAnswer opens the prompt for an answer. The question of the rule in the line comes first.
func (s *Screen) askAnswer() {
	row, found := s.current()
	if !found {
		return
	}
	questions := slices.Clone(questionsAbout(s.project(row.Dir), row.ItemID))
	if len(questions) == 0 {
		s.notice, s.problem = row.Name+" has no open question", true
		return
	}
	slices.SortStableFunc(questions, func(a, b model.QuestionReport) int {
		return lo.Ternary(a.Rule == row.Rule, 0, 1) - lo.Ternary(b.Rule == row.Rule, 0, 1)
	})
	s.ask("", "")
	s.answering = row.Dir
	s.offerQuestions(questions)
}

func (s *Screen) offerQuestions(questions []model.QuestionReport) {
	s.questions = questions
	s.prompt.Prompt = "Answer " + questions[0].Rule + " about " + questions[0].Name + lo.Ternary(len(questions) > 1, " (tab: another)", "") + ": "
}

func (s *Screen) pressAnswer(pressed tea.KeyPressMsg) tea.Cmd {
	switch name := pressed.String(); {
	case name == "tab":
		s.offerQuestions(append(slices.Clone(s.questions[1:]), s.questions[0]))
	case name == "esc", name == "backspace" && s.prompt.Value() == "":
		s.prompt.Blur()
	case name == "enter":
		s.prompt.Blur()
		if text := strings.TrimSpace(s.prompt.Value()); text != "" {
			return s.answer(s.answering, s.questions[0], text)
		}
	default:
		s.write(pressed)
	}
	return nil
}

func (s *Screen) answer(dir string, question model.QuestionReport, text string) tea.Cmd {
	notice := "answered, " + question.Rule + lo.Ternary(question.Final, " is done with ", " goes on with ") + question.Name + lo.Ternary(s.view.Running, "", " when fabrk runs")
	return func() tea.Msg { return doneMsg{notice: notice, err: s.data.Answer(s.ctx, dir, question.ID, text)} }
}

// questionLines are the open questions about the item, for its page.
func (s *Screen) questionLines(project app.ProjectView) []string {
	const indent = 6
	var lines []string
	for _, question := range questionsAbout(project, s.item.id) {
		head := "  " + bold.Render(question.Rule) + "  asks since " + clock(question.Asked, s.at)
		if question.Channel != "" {
			head += ", sent with " + question.Channel
		}
		lines = append(lines, head)
		for _, line := range s.wrap(question.Text, indent) {
			lines = append(lines, strings.Repeat(" ", indent)+line)
		}
		if question.Problem != "" {
			for _, line := range s.wrap("not sent: "+question.Problem, indent) {
				lines = append(lines, strings.Repeat(" ", indent)+alarm.Render(line))
			}
		}
	}
	if len(lines) > 0 {
		lines = append(lines, faint.Render("  a answers"))
	}
	return lines
}
