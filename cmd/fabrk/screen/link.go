package screen

import (
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var linkPattern = regexp.MustCompile(`https?://[^\s"'<>│()\[\]{}]+`)

// openLink opens the page of the marked item, or of the item that is shown.
func (s *Screen) openLink() tea.Cmd {
	row, found := s.current()
	dir, id, name := row.Dir, row.ItemID, row.Name
	if s.page != pageItems {
		dir, id = s.item.dir, s.item.id
		name = s.itemName(s.project(dir))
	} else if !found {
		return nil
	}
	link := s.project(dir).Report.Links[id]
	if link == "" {
		s.notice, s.problem = name+" has no link", true
		return nil
	}
	return s.browse(link)
}

func (s *Screen) browse(link string) tea.Cmd {
	return func() tea.Msg { return doneMsg{notice: "opened " + link, err: s.source.Browse(s.ctx, link)} }
}

// click opens the link under the mouse. The terminal cannot do it, because the screen gets the mouse for the wheel.
func (s *Screen) click(x, y int) tea.Cmd {
	lines := strings.Split(ansi.Strip(s.text()), "\n")
	if s.question || y < 0 || y >= len(lines) {
		return nil
	}
	line := lines[y]
	for _, at := range linkPattern.FindAllStringIndex(line, -1) {
		link := strings.TrimRight(line[at[0]:at[1]], ".,;:")
		start := lipgloss.Width(line[:at[0]])
		if x < start || x >= start+lipgloss.Width(link) {
			continue
		}
		rest := strings.TrimSpace(line[at[1]:])
		if strings.Contains(link, ellipsis) || (rest == "│" || rest == "") && lipgloss.Width(line[:at[1]]) >= s.width-2*columnGap {
			s.notice, s.problem = "the link does not fit here, make the window wider or press o", true
			return nil
		}
		return s.browse(link)
	}
	return nil
}
