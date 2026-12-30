package screen

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmalykh/fabrk/internal/core/model"
)

func TestNoteKey(t *testing.T) {
	p := open(t, overview(project("p", model.Report{Verdicts: []model.Verdict{verdict("fix", "ui#1", model.VerdictStuck, "failed")}})))
	p.press("c")
	assert.Contains(t, p.sees(), "Start ui#1 again with a note for fix: ")
	p.write("use B").press("enter")
	assert.Equal(t, []string{"/p fix ui#1 use B"}, p.data.calls)
	p.press("c").write("x").press("esc", "c", "enter")
	assert.Len(t, p.data.calls, 1)
}

func TestSkipKey(t *testing.T) {
	view := overview(project("p", model.Report{Verdicts: []model.Verdict{verdict("fix", "ui#1", model.VerdictStuck, "failed")}}))
	p := open(t, view)
	p.press("x")
	assert.Contains(t, p.sees(), "Skip ui#1 until x is pressed again? y/n")
	p.press("n")
	assert.Empty(t, p.data.calls)
	p.press("x", "y")
	assert.Equal(t, []string{"skip /p  ui#1"}, p.data.calls)

	p.data.view = overview(project("p", model.Report{
		Verdicts: []model.Verdict{verdict("fix", "ui#1", model.VerdictSkipped, "since 15:00")}, Skipped: []model.SkipReport{{ItemID: "ui#1", Name: "ui#1"}},
	}))
	p.look()
	p.press("g").hasItems()
	p.press("w").hasItems("ui#1")
	p.press("r")
	assert.Contains(t, p.sees(), "ui#1 is skipped, take it back first")
	p.press("x")
	assert.Equal(t, "unskip /p  ui#1", p.data.calls[1])
}

func TestDoneKey(t *testing.T) {
	p := open(t, sample())
	p.press("m")
	assert.Contains(t, p.sees(), "api#3 runs now, x stops it")
	p.press("down", "m", "y")
	assert.Equal(t, []string{"done /alpha review api#2"}, p.data.calls)
}

func TestPauseAndPollKeys(t *testing.T) {
	p := open(t, sample())
	p.press("1", "P", "y", "u")
	assert.Equal(t, []string{"pause /zeta", "poll /zeta"}, p.data.calls)
	p.data.view = sample()
	p.data.view.Projects[0].Report.Paused = t0
	p.look()
	assert.Contains(t, p.sees(), "1 paused, P goes on")
	p.command("dirs")
	assert.Contains(t, p.sees(), "paused since")
	p.press("P")
	assert.Equal(t, "resume /zeta", p.data.calls[2])
}

func TestRestartWithARule(t *testing.T) {
	report := model.Report{Verdicts: []model.Verdict{
		verdict("fix", "a", model.VerdictStuck, "failed"), verdict("review", "a", model.VerdictDone, "done"), verdict("ask[x]", "a", model.VerdictDone, ""), verdict("ask[y]", "a", model.VerdictDone, ""),
	}}
	for name, test := range map[string]struct {
		rules []string
		force bool
	}{"": {[]string{"fix"}, false}, "review": {[]string{"review"}, true}, "ask": {[]string{"ask[x]", "ask[y]"}, true}, "ask[y]": {[]string{"ask[y]"}, true}} {
		rules, force, err := Restart(project("p", report), "a", name)
		require.NoError(t, err, name)
		assert.Equal(t, test.rules, rules, name)
		assert.Equal(t, test.force, force, name)
	}
	_, _, err := Restart(project("p", report), "b", "")
	require.ErrorContains(t, err, "in no trigger")
}
