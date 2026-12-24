package screen

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/lo"
)

// ruleRows lists the rules of all directories.
func (s *Screen) ruleRows() *rows {
	filter := s.filter
	filter.Rule, filter.Type = "", "" // they are about items
	rules := lo.Filter(s.rules, func(rule RuleRow, _ int) bool {
		return filter.fits(Row{Dir: rule.Dir, Name: rule.Name, Title: rule.Source, Identity: rule.Identity, Why: whenOf(rule)})
	})
	return &rows{
		title: s.listTitle("Rules", len(rules)),
		columns: []column{
			{"RULE", 6, 24, 0, 0}, {"PROJECT", 6, 20, 3, 3}, {"IDENTITY", 8, 20, 4, 6}, {"SOURCE", 6, 20, 2, 2},
			{"RUNNING", 7, 8, 0, 0}, {"QUEUED", 6, 6, 0, 5}, {"STUCK", 5, 5, 0, 4}, {"WAITING", 7, 7, 0, 1}, {"WHEN", 16, 300, 1, 7},
		},
		cells: lo.Map(rules, func(rule RuleRow, _ int) []string {
			return []string{
				rule.Name, rule.Project, rule.Identity, rule.Source, rule.Limit(), numberOrDash(rule.Counts[Queued]), numberOrDash(rule.Counts[Stuck]),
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
			case counts[Queued] > 0:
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

// describeRule opens the page of the marked rule.
func (s *Screen) describeRule() tea.Cmd {
	shown, size, list := s.rows(), s.layout(), s.lists[pageRules]
	if len(shown.keys) == 0 {
		return nil
	}
	list.show(shown, size.width, size.height)
	s.rule, _ = lo.Find(s.rules, func(rule RuleRow) bool { return rule.key() == list.key })
	s.about.GotoTop()
	s.open(pageRule)
	return nil
}

// showRule writes all settings of a rule.
func (s *Screen) showRule(size layout) (title string) {
	if fresh, ok := lo.Find(s.rules, func(rule RuleRow) bool { return rule.key() == s.rule.key() }); ok {
		s.rule = fresh
	}
	rule := s.rule
	title = fmt.Sprintf("Rule(%s/%s)", rule.Project, rule.Name)
	var lines []string
	add := func(indent int, text string) {
		for _, line := range strings.Split(ansi.Wrap(text, max(1, size.width-indent), ""), "\n") {
			lines = append(lines, strings.Repeat(" ", indent)+line)
		}
	}
	fact := func(name, value string) { add(0, soon.Render(fit(name, 14))+value) }
	section := func(name string, texts ...string) {
		if texts = lo.Compact(texts); len(texts) > 0 {
			lines = append(lines, "", bold.Render(name))
			for _, text := range texts {
				add(2, text)
			}
		}
	}

	counts := lo.FilterMap([]State{Running, Stuck, Mistake, NeedsYou, Queued, Waiting, Done}, func(state State, _ int) (string, bool) {
		return fmt.Sprintf("%d %s", rule.Counts[state], state), rule.Counts[state] > 0
	})
	fact("Items", lo.CoalesceOrEmpty(strings.Join(counts, "  "), "none"))
	fact("Source", rule.Source)
	fact("Identity", rule.Identity)
	if rule.MaxParallel == 0 {
		section("The service is older than this screen", "Restart it to see the settings: fabrk stop, then fabrk start")
	} else {
		fact("Workdir", rule.Text.Workdir)
		fact("Key", lo.CoalesceOrEmpty(rule.Text.Key, "none, an item is handled once"))
		fact("Settle", lo.Ternary(rule.Settle == 0, "-", long(rule.Settle)))
		fact("Timeout", lo.Ternary(rule.Timeout == 0, "none", long(rule.Timeout)))
		fact("Retries", strconv.Itoa(rule.Retries))
		fact("Max runs", lo.Ternary(rule.MaxRuns == 0, "no limit", strconv.Itoa(rule.MaxRuns)))
		fact("Max parallel", strconv.Itoa(rule.MaxParallel))
		fact("Interactive", lo.Ternary(rule.Interactive, "yes", "no"))
		section("WHEN, all of", rule.whenLines()...)
		section("DONE WHEN, all of", rule.Text.DoneWhen...)
		section("RUN", rule.Text.Run)
		section("STOP", rule.Text.Stop)
	}
	s.about.SetWidth(size.width)
	s.about.SetHeight(size.height)
	s.about.SetContentLines(lines)
	return title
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
