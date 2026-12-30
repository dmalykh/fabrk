package screen

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// asked is a rule that shall run now. The service answers with an event.
type asked struct {
	dir, rule string
	since     time.Time
}

func (s *Screen) pressRunNow() tea.Cmd {
	rule, found := s.currentRule()
	switch {
	case !found:
		return nil
	case !s.view.Running:
		s.notice, s.problem = "fabrk does not run, start it with s", true
		return nil
	}
	wish := &asked{dir: rule.Dir, rule: rule.Name, since: time.Now()}
	return func() tea.Msg {
		return doneMsg{notice: rule.Name + ": asking the trigger…", err: s.data.RunNow(s.ctx, rule.Dir, rule.Name), asked: wish}
	}
}

// currentRule is the rule that a key is about.
func (s *Screen) currentRule() (RuleRow, bool) {
	if s.page == pageRule {
		return s.rule, true
	}
	shown, size, list := s.ruleRows(), s.layout(), s.lists[pageRules]
	if len(shown.keys) == 0 {
		return RuleRow{}, false
	}
	list.show(shown, size.width, size.height)
	return lo.Find(s.rules, func(rule RuleRow) bool { return rule.key() == list.key })
}

// takeAnswer shows what came of a rule that shall run now.
func (s *Screen) takeAnswer() {
	if s.asked == nil {
		return
	}
	answer, _, found := lo.FindLastIndexOf(s.project(s.asked.dir).Events, func(event model.Event) bool {
		return event.Type == model.EventNow && event.Rule == s.asked.rule && event.Time.After(s.asked.since)
	})
	if found {
		s.notice, s.problem, s.asked = answer.Rule+": "+answer.Reason, false, nil
	}
}

// ruleRows lists the rules of all directories.
func (s *Screen) ruleRows() *rows {
	filter := s.filter
	filter.Rule, filter.Type = "", "" // they are about items
	rules := lo.Filter(s.rules, func(rule RuleRow, _ int) bool {
		return filter.fits(Row{Dir: rule.Dir, Name: rule.Name, Title: rule.Trigger, Trigger: rule.Trigger, Identity: rule.Identity, Why: whenOf(rule)})
	})
	return &rows{
		title: s.listTitle("Rules", len(rules)),
		columns: []column{
			{"RULE", 6, 24, 0, 0}, {"PROJECT", 6, 20, 3, 3}, {"IDENTITY", 8, 20, 4, 7}, {"TRIGGER", 6, 20, 2, 2},
			{"RUNNING", 7, 8, 0, 0}, {"QUEUED", 6, 6, 0, 6}, {"SETTLING", 8, 8, 0, 5}, {"STUCK", 5, 5, 0, 4}, {"WAITING", 7, 7, 0, 1}, {"WHEN", 16, 300, 1, 8},
		},
		cells: lo.Map(rules, func(rule RuleRow, _ int) []string {
			return []string{
				rule.Name, rule.Project, orDash(rule.Identity), rule.Trigger, rule.Limit(), numberOrDash(rule.Counts[Queued]), numberOrDash(rule.Counts[Settling]), numberOrDash(rule.Counts[Stuck]),
				numberOrDash(rule.Counts[Waiting] + rule.Counts[NeedsYou]), whenOf(rule),
			}
		}),
		keys: lo.Map(rules, func(rule RuleRow, _ int) string { return rule.key() }),
		color: func(index int) lipgloss.Style {
			switch counts := rules[index].Counts; {
			case counts[Stuck]+counts[Mistake] > 0:
				return alarm
			case counts[NeedsYou] > 0:
				return yours
			case counts[Running] > 0:
				return good
			case counts[Queued]+counts[Settling] > 0:
				return soon
			default:
				return lipgloss.NewStyle()
			}
		},
		enter: func(index int) tea.Cmd {
			s.filter = Filter{Project: rules[index].Dir, Rule: rules[index].Name, Waiting: true}
			s.goTo(pageItems)
			return nil
		},
		empty: "no rules, or fabrk did not work here yet",
	}
}

func numberOrDash(count int) string { return lo.Ternary(count == 0, "-", strconv.Itoa(count)) }

func whenOf(rule RuleRow) string {
	return lo.CoalesceOrEmpty(strings.Join(rule.Text.When, " && "), "always")
}

// showRule writes all settings of a rule.
func (s *Screen) showRule(text *sheet) (title string) {
	if fresh, ok := lo.Find(s.rules, func(rule RuleRow) bool { return rule.key() == s.rule.key() }); ok {
		s.rule = fresh
	}
	rule := s.rule
	title = fmt.Sprintf("Rule(%s/%s)", rule.Project, rule.Name)
	counts := lo.FilterMap([]State{Running, Stuck, Mistake, NeedsYou, Queued, Settling, Waiting, Skipped, Done}, func(state State, _ int) (string, bool) {
		return fmt.Sprintf("%d %s", rule.Counts[state], state), rule.Counts[state] > 0
	})
	text.fact("Items", lo.CoalesceOrEmpty(strings.Join(counts, "  "), "none"))
	text.fact("Trigger", rule.Trigger)
	text.fact("Identity", orDash(rule.Identity))
	switch {
	case rule.OnlyAsks:
		s.showQuestion(text, rule)
	case rule.MaxParallel == 0:
		text.section("The service is older than this screen", "Restart it to see the settings: fabrk stop, then fabrk start")
	default:
		if rule.Text.Each != "" {
			text.fact("Each value", rule.Text.Each)
		}
		text.fact("Workdir", rule.Text.Workdir)
		text.fact("Key", lo.CoalesceOrEmpty(rule.Text.Key, "none, an item is handled once"))
		if rule.Once {
			text.fact("Once", "yes, also when the item comes back")
		}
		text.fact("Settle", lo.Ternary(rule.Settle == 0, "-", long(rule.Settle)))
		text.fact("Timeout", lo.Ternary(rule.Timeout == 0, "none", long(rule.Timeout)))
		text.fact("Retries", strconv.Itoa(rule.Retries))
		text.fact("Max runs", lo.Ternary(rule.MaxRuns == 0, "no limit", strconv.Itoa(rule.MaxRuns)))
		if rule.Text.MaxRunsKey != "" {
			text.fact("Max runs key", rule.Text.MaxRunsKey)
		}
		text.fact("If killed", lo.CoalesceOrEmpty(rule.Uncertain, "retry"))
		text.fact("Max parallel", strconv.Itoa(rule.MaxParallel))
		text.fact("Usage", usageText(rule.Usage))
		text.fact("Interactive", lo.Ternary(rule.Interactive, "yes", "no"))
		text.fact("Asks", lo.CoalesceOrEmpty(rule.Ask, "only here"))
		text.section("WHEN, all of", rule.whenLines()...)
		text.section("DONE WHEN, all of", rule.Text.DoneWhen...)
		text.section("RUN", rule.Text.Run)
		text.section("STOP", rule.Text.Stop)
	}
	return title
}

// usageText is what the runs of a rule used in the last 24 hours.
func usageText(usage model.UsageReport) string {
	if usage.Runs == 0 && usage.Max == 0 {
		return "-"
	}
	text := strconv.FormatFloat(usage.Used, 'f', 2, 64) + " in 24h"
	if usage.Max > 0 {
		text += ", limit " + strconv.FormatFloat(usage.Max, 'f', -1, 64)
	}
	if usage.Guessed > 0 {
		text += fmt.Sprintf(", %d of %d runs did not say it and count as an average one", usage.Guessed, usage.Runs)
	}
	return text
}

// showQuestion writes the settings of a rule that runs nothing.
func (s *Screen) showQuestion(text *sheet, rule RuleRow) {
	if rule.Text.Each != "" {
		text.fact("Each value", rule.Text.Each)
	}
	text.fact("Key", lo.CoalesceOrEmpty(rule.Text.Key, "none, it asks once"))
	text.fact("Settle", lo.Ternary(rule.Settle == 0, "-", long(rule.Settle)))
	text.fact("Asks", lo.CoalesceOrEmpty(rule.Ask, "only here"))
	text.section("WHEN, all of", rule.whenLines()...)
	text.section("QUESTION", rule.Text.Question)
}

// whenLines are the conditions, each with how many items it holds back.
func (r RuleRow) whenLines() []string {
	if len(r.Text.When) == 0 {
		return []string{"always"}
	}
	notes := lo.Map(r.Text.When, func(part string, _ int) string {
		return lo.Ternary(r.False[part] == 0, "", fmt.Sprintf("false for %d of %d", r.False[part], r.Total))
	})
	widest := lo.Max(lo.Map(notes, func(note string, _ int) int { return len(note) }))
	return lo.Map(r.Text.When, func(part string, index int) string {
		if widest == 0 {
			return part
		}
		return soon.Render(fit(notes[index], widest)) + "  " + part
	})
}

// long is a duration as people write it: 1h30m, not 1h30m0s.
func long(duration time.Duration) string {
	text := duration.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}
