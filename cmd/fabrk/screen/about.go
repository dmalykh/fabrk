package screen

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/lo"
)

// describe opens the page of the marked rule or trigger.
func (s *Screen) describe() tea.Cmd {
	shown, size, list := s.rows(), s.layout(), s.lists[s.page]
	if len(shown.keys) == 0 {
		return nil
	}
	list.show(shown, size.width, size.height)
	s.about.GotoTop()
	if s.page == pageSources {
		s.feed, _ = lo.Find(s.feeds, func(trigger TriggerRow) bool { return trigger.key() == list.key })
		s.open(pageSource)
		return nil
	}
	s.rule, _ = lo.Find(s.rules, func(rule RuleRow) bool { return rule.key() == list.key })
	s.open(pageRule)
	return nil
}

// showAbout writes all settings of the rule or the trigger.
func (s *Screen) showAbout(size layout) (title string) {
	text := &sheet{width: size.width}
	if s.page == pageSource {
		title = s.showTrigger(text)
	} else {
		title = s.showRule(text)
	}
	s.about.SetWidth(size.width)
	s.about.SetHeight(size.height)
	s.about.SetContentLines(text.lines)
	return title
}

// sheet is a page of facts and sections.
type sheet struct {
	width int
	lines []string
}

func (p *sheet) add(indent int, text string) {
	for _, line := range strings.Split(ansi.Wrap(text, max(1, p.width-indent), ""), "\n") {
		p.lines = append(p.lines, strings.Repeat(" ", indent)+line)
	}
}

func (p *sheet) fact(name, value string) { p.add(0, soon.Render(fit(name, 14))+value) }

func (p *sheet) section(name string, texts ...string) {
	if texts = lo.Compact(texts); len(texts) > 0 {
		p.lines = append(p.lines, "", bold.Render(name))
		for _, text := range texts {
			p.add(2, text)
		}
	}
}
