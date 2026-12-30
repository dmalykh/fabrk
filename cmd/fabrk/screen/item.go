package screen

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// run is one start of a command for an item, from the history and from what runs now.
type run struct {
	id          string
	rule        string
	identity    string
	started     time.Time // zero when the history begins later
	ended       time.Time // zero while it runs
	result      string
	progress    string // what its command says about it now
	interactive bool
	active      bool
}

func (r run) state(now time.Time) string {
	switch {
	case r.active && !r.started.IsZero():
		return "running " + short(now.Sub(r.started)) + lo.Ternary(r.progress == "", "", ": "+r.progress)
	case r.ended.IsZero():
		return "end not seen"
	case r.started.IsZero():
		return r.result
	default:
		return r.result + " after " + short(r.ended.Sub(r.started))
	}
}

func sameRun(id string) func(run) bool { return func(other run) bool { return other.id == id } }

// runsOf returns the runs of an item, the newest first.
func runsOf(project app.ProjectView, itemID string) []run {
	var runs []run
	at := func(id string) *run {
		index := slices.IndexFunc(runs, sameRun(id))
		if index < 0 {
			runs = append(runs, run{id: id})
			index = len(runs) - 1
		}
		return &runs[index]
	}
	for _, event := range project.Events {
		if event.Item != itemID || event.RunID == "" {
			continue
		}
		known := at(event.RunID)
		known.rule, known.identity = event.Rule, event.Identity
		switch event.Type {
		case model.EventStart:
			known.started = event.Time
		case model.EventEnd:
			known.ended, known.result = event.Time, event.Reason
		}
	}
	for _, active := range project.Report.Active {
		if active.ItemID == itemID {
			known := at(active.ID)
			known.rule, known.identity, known.started = active.Rule, active.Identity, active.Started
			known.progress = project.Report.Progress[active.ID]
			known.interactive, known.active = active.Interactive, known.ended.IsZero() && !project.Ended[active.ID]
		}
	}
	slices.Reverse(runs)
	return runs
}

func (s *Screen) openItem(dir, itemID string) {
	s.item = itemRef{dir: dir, id: itemID}
	first := ""
	if runs := runsOf(s.project(dir), itemID); len(runs) > 0 {
		first = runs[0].id
	}
	s.lists[pageItem] = newList()
	s.lists[pageItem].key = first
	s.open(pageItem)
}

// openNewest shows the output of the newest run of the marked item.
func (s *Screen) openNewest() tea.Cmd {
	row, found := s.current()
	if !found {
		return nil
	}
	runs := runsOf(s.project(row.Dir), row.ItemID)
	if len(runs) == 0 {
		s.notice, s.problem = "no command ran for "+row.Name+" yet", true
		return nil
	}
	s.item = itemRef{dir: row.Dir, id: row.ItemID}
	return s.openRun(runs[0])
}

// itemRows shows the rules of one item with all reasons, its runs and its history.
func (s *Screen) itemRows() *rows {
	project := s.project(s.item.dir)
	runs := runsOf(project, s.item.id)
	const wide = 1 << 16
	head := strings.TrimSpace(lo.CoalesceOrEmpty(project.Report.Titles[s.item.id], "(no title)") + "   " + project.Report.Links[s.item.id])
	result := &rows{
		title:   "Item(" + s.itemName(project) + ")",
		columns: []column{{head, 1, wide, 0, 0}}, // always visible
	}
	runAt := map[int]run{}
	add := func(key, line string) {
		result.cells = append(result.cells, []string{line})
		result.keys = append(result.keys, lo.CoalesceOrEmpty(key, "line "+strconv.Itoa(len(result.cells))))
	}
	section := func(name string) {
		if len(result.cells) > 0 {
			add("", "")
		}
		add("", bold.Render(name))
	}
	table := func(columns []column, cells [][]string, keys []string) {
		sizes := widths(columns, cells, s.textWidth()-2)
		for index, row := range cells {
			parts := lo.FilterMap(row, func(cell string, at int) (string, bool) { return fit(cell, sizes[at]), sizes[at] > 0 })
			add(keys[index], "  "+strings.Join(parts, strings.Repeat(" ", columnGap)))
		}
	}

	if lines := s.questionLines(project); len(lines) > 0 {
		section("QUESTIONS")
		for _, line := range lines {
			add("", line)
		}
	}
	section("RULES")
	s.addRules(project, func(line string) { add("", line) })
	section("RUNS")
	if len(runs) == 0 {
		add("", faint.Render("  none"))
	}
	for index, run := range runs {
		runAt[len(result.cells)+index] = run
	}
	table([]column{{"", 5, 12, 3, 3}, {"", 6, 30, 0, 0}, {"", 6, 30, 2, 2}, {"", 8, 60, 0, 0}, {"", 12, 12, 1, 1}}, lo.Map(runs, func(run run, _ int) []string {
		started := "?"
		if !run.started.IsZero() {
			started = clock(run.started, s.at)
		}
		return []string{started, run.rule, "as " + run.identity, run.state(s.at), run.id}
	}), lo.Map(runs, func(run run, _ int) string { return run.id }))

	section("HISTORY")
	events := lo.Filter(project.Events, func(event model.Event, _ int) bool { return event.Item == s.item.id })
	slices.Reverse(events)
	for _, event := range events {
		head := "  " + event.Time.Local().Format("2 Jan 15:04:05") + "  " + strings.TrimSpace(string(event.Type)+"  "+event.Rule) + "  "
		for index, line := range s.wrap(event.Reason, len(head)) {
			add("", lo.Ternary(index == 0, head, strings.Repeat(" ", len(head)))+line)
		}
	}
	if len(events) == 0 {
		add("", faint.Render("  nothing yet"))
	}

	result.enter = func(index int) tea.Cmd {
		if run, ok := runAt[index]; ok {
			return s.openRun(run)
		}
		return nil
	}
	return result
}

func (s *Screen) itemName(project app.ProjectView) string {
	name := "" // an id can have a secret, so it is never shown itself
	if verdict, ok := lo.Find(project.Report.Verdicts, func(verdict model.Verdict) bool { return verdict.ItemID == s.item.id }); ok {
		name = verdict.Label()
	} else if event, ok := lo.Find(project.Events, func(event model.Event) bool { return event.Item == s.item.id }); ok {
		name = event.Label()
	} else if run, ok := lo.Find(project.Report.Active, func(run model.Run) bool { return run.ItemID == s.item.id }); ok {
		name = run.Label()
	}
	return name
}

// addRules writes each rule of the item with its state, and every false condition in its own line.
func (s *Screen) addRules(project app.ProjectView, add func(line string)) {
	const indent = 6
	rules := lo.KeyBy(project.Report.Rules, func(rule model.RuleReport) string { return rule.Name })
	write := func(mark, text string) {
		for index, line := range s.wrap(text, indent+2) {
			add(strings.Repeat(" ", indent) + lo.Ternary(index == 0, mark, " ") + " " + line)
		}
	}
	verdicts := lo.Filter(project.Report.Verdicts, func(verdict model.Verdict, _ int) bool { return verdict.ItemID == s.item.id })
	if len(verdicts) == 0 {
		add(faint.Render("  the item is not in a trigger now"))
	}
	active := lo.Filter(project.Report.Active, func(run model.Run, _ int) bool { return run.ItemID == s.item.id })
	for _, verdict := range verdicts {
		state := stateOf(verdict)
		own, runs := lo.Find(active, func(run model.Run) bool { return run.Rule == verdict.Rule })
		if state == Running && len(active) > 0 && !runs {
			state = Waiting // for the rule that runs
		} else if state == Running && project.Ended[own.ID] {
			state = Queued
		}
		add("  " + bold.Render(verdict.Rule) + lo.Ternary(rules[verdict.Rule].OnlyAsks, "", "  as "+rules[verdict.Rule].Identity) + "  " + colorOf(state).Render(state.String()))
		if len(verdict.Missing) == 0 {
			for _, line := range s.wrap(why(verdict), indent) {
				add(strings.Repeat(" ", indent) + line)
			}
			continue
		}
		conditions := conditionsOf(rules[verdict.Rule], verdict)
		add(strings.Repeat(" ", indent) + fmt.Sprintf("%s, %d of %d conditions false:", lo.Ternary(rules[verdict.Rule].OnlyAsks, "does not ask", "does not start"), len(verdict.Missing), len(conditions)))
		for _, condition := range conditions {
			write(lo.Ternary(condition.ok, good.Render("✓"), alarm.Render("✗")), condition.text)
			if condition.now != "" {
				write(" ", "now "+condition.now)
			}
		}
	}
}

// condition is one part of when for one item.
type condition struct {
	text string
	now  string // the values of the item, only when it is false
	ok   bool
}

// conditionsOf returns the whole when of a rule, or only what is false when the rule changed after the decision.
func conditionsOf(rule model.RuleReport, verdict model.Verdict) []condition {
	wrong := lo.Map(verdict.Missing, func(part string, _ int) condition {
		text, now := splitPart(part)
		return condition{text: text, now: now}
	})
	if !lo.EveryBy(wrong, func(part condition) bool { return slices.Contains(rule.Text.When, part.text) }) {
		return wrong
	}
	return lo.Map(rule.Text.When, func(text string, _ int) condition {
		found, isWrong := lo.Find(wrong, func(part condition) bool { return part.text == text })
		return lo.Ternary(isWrong, found, condition{text: text, ok: true})
	})
}

// textWidth is the room for one line in a list.
func (s *Screen) textWidth() int { return s.layout().width - columnGap }

// wrap breaks a text into lines that fit after an indent.
func (s *Screen) wrap(text string, indent int) []string {
	const least = 10
	return strings.Split(ansi.Wrap(text, max(least, s.textWidth()-indent), ""), "\n")
}

// output is the end of what one run printed.
type output struct {
	dir     string
	run     run
	printed string
	err     error
	read    bool // at least once
	reading bool
	text    viewport.Model
	width   int  // that the text is wrapped for, 0 when it is new
	stay    bool // the person scrolled up, so new lines do not move the screen
}

const interactiveText = "This is an interactive session, it has no output here"

// openRun is the one place that decides how a run is opened.
func (s *Screen) openRun(run run) tea.Cmd {
	s.output = output{dir: s.item.dir, run: run, text: newText()}
	s.open(pageOutput)
	return s.readOutput()
}

// readOutput reads it again while it is on the screen, one read at a time.
func (s *Screen) readOutput() tea.Cmd {
	if s.page != pageOutput || s.output.reading || s.output.run.interactive {
		return nil
	}
	s.output.reading = true
	dir, id := s.output.dir, s.output.run.id
	return func() tea.Msg {
		text, err := s.data.Tail(s.ctx, dir, id)
		return outputMsg{runID: id, text: text, err: err}
	}
}

func (s *Screen) takeOutput(msg outputMsg) {
	if msg.runID != s.output.run.id {
		return // of a run that was open before
	}
	s.output.printed, s.output.err = msg.text, msg.err
	s.output.read, s.output.reading, s.output.width = true, false, 0
}

// showOutput returns a title, and a text instead of the output when there is none.
func (s *Screen) showOutput(size layout) (title, empty string) {
	run := s.output.run
	if fresh, ok := lo.Find(runsOf(s.project(s.output.dir), s.item.id), sameRun(run.id)); ok {
		run = fresh
	}
	title = fmt.Sprintf("Output(%s %s)  %s   run %s   autoscroll %s", s.itemName(s.project(s.output.dir)), run.rule, run.state(s.at), run.id, lo.Ternary(s.output.stay, "off", "on"))
	switch {
	case run.interactive:
		return title, interactiveText
	case errors.Is(s.output.err, core.ErrRunNotFound):
		return title, "The folder of this run is gone. fabrk removes it after 30 days"
	case s.output.err != nil:
		return title, app.Clean(s.output.err.Error())
	case !s.output.read:
		return title, "reading…"
	case strings.TrimSpace(s.output.printed) == "":
		return title, lo.Ternary(run.active, "it printed nothing yet", "it printed nothing")
	}
	s.output.text.SetWidth(size.width)
	s.output.text.SetHeight(size.height)
	if s.output.width != size.width {
		s.output.width = size.width
		s.output.text.SetContentLines(strings.Split(ansi.Hardwrap(strings.TrimRight(s.output.printed, "\n "), size.width, true), "\n"))
	}
	if !s.output.stay {
		s.output.text.GotoBottom()
	}
	return title, ""
}
