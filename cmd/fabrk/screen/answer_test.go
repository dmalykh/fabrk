package screen

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

func withQuestions(questions ...model.QuestionReport) app.Overview {
	report := model.Report{Questions: questions, Verdicts: []model.Verdict{verdict("fix", "ui#2", model.VerdictLimit, "limit: 1 of this rule")}}
	for _, question := range questions {
		report.Verdicts = append(report.Verdicts, verdict(question.Rule, question.ItemID, model.VerdictAsks, "A or B?"))
	}
	report.Verdicts = append(report.Verdicts, verdict("work", "ui#1", model.VerdictWaits, "review waits for an answer"))
	return overview(project("ui", report))
}

func about(id, rule string) model.QuestionReport {
	return model.QuestionReport{ID: id, Rule: rule, ItemID: "ui#1", Name: "ui#1", Text: "A or B?\nB is slower.", Asked: t0}
}

func TestAnswer(t *testing.T) {
	question := about("q1", "review")
	question.Channel = "owner"
	p := open(t, withQuestions(question))
	assert.Regexp(t, `ui#1 .*review .*needs you .*asks: A or B\?`, p.sees())
	assert.Contains(t, p.sees(), "1 needs you")
	assert.Contains(t, p.sees(), "Answer")
	p.press("enter")
	for _, text := range []string{"QUESTIONS", "review  asks since 18:00, sent with owner", "B is slower.", "a answers"} {
		assert.Contains(t, p.sees(), text)
	}
	p.press("a")
	assert.Contains(t, p.sees(), "Answer review about ui#1: ")
	p.write("Take /A").press("enter")
	assert.Equal(t, []string{"answer /ui q1 Take /A"}, p.source.calls)
	assert.Contains(t, p.sees(), "answered, review goes on with ui#1")
}

func TestAnswerPicksTheQuestion(t *testing.T) {
	broken := about("q2", "fix")
	broken.Problem = "no network"
	p := open(t, withQuestions(about("q1", "review"), broken))
	p.press("a")
	assert.Contains(t, p.sees(), "(tab: another)")
	first := p.screen.questions[0].ID
	p.press("tab").write("B").press("enter")
	assert.Len(t, p.source.calls, 1)
	assert.NotContains(t, p.source.calls[0], first)
	p.press("a", "esc", "enter")
	assert.Contains(t, p.sees(), "not sent: no network")
	assert.Len(t, p.source.calls, 1)
	p.press(":")
	assert.Contains(t, p.sees(), "events", "the prompt is for commands again")
}

func TestNothingToAnswer(t *testing.T) {
	p := open(t, withQuestions())
	assert.NotContains(t, p.sees(), "Answer")
	p.press("a")
	assert.Contains(t, p.sees(), "ui#2 has no open question")
}
