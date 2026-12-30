package screen

import (
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/lo"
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

// spot is a link in a line of the screen.
type spot struct {
	link       string
	start, end int  // cells
	cut        bool // a part is missing, so its address would be wrong
}

// linkAt finds the link under the mouse in a line as it is shown.
func (s *Screen) linkAt(shown string, x int) (found spot, ok bool) {
	line := ansi.Strip(shown)
	for _, at := range linkPattern.FindAllStringIndex(line, -1) {
		link := strings.TrimRight(line[at[0]:at[1]], ".,;:")
		start := lipgloss.Width(line[:at[0]])
		end := start + lipgloss.Width(link)
		if x < start || x >= end {
			continue
		}
		rest := strings.TrimSpace(line[at[1]:])
		wrapped := (rest == "│" || rest == "") && lipgloss.Width(line[:at[1]]) >= s.width-2*columnGap
		return spot{link: link, start: start, end: end, cut: wrapped || strings.Contains(link, ellipsis)}, true
	}
	return spot{}, false
}

// click opens the link under the mouse. The terminal cannot do it, because the screen gets the mouse for the wheel.
func (s *Screen) click(x, y int) tea.Cmd {
	if s.question != nil || y < 0 || y >= len(s.shown) {
		return nil
	}
	found, ok := s.linkAt(s.shown[y], x)
	if !ok {
		return nil
	}
	if found.cut {
		s.notice, s.problem = "the link does not fit here, make the window wider or press o", true
		return nil
	}
	return s.browse(found.link)
}

// hover makes the pointer a hand over a link, in terminals that can do it. In the others the link is still underlined.
func (s *Screen) hover(x, y int) tea.Cmd {
	s.mouse = tea.Position{X: x, Y: y}
	over := false
	if s.question == nil && y >= 0 && y < len(s.shown) {
		found, ok := s.linkAt(s.shown[y], x)
		over = ok && !found.cut
	}
	s.same = !over && !s.hand // the mouse moves a lot, and nearly never over a link
	if over == s.hand {
		return nil
	}
	s.hand = over
	return tea.Raw(pointer(over))
}

func pointer(hand bool) string { return ansi.SetPointerShape(lo.Ternary(hand, "pointer", "default")) }

// underline marks the link under the mouse.
func (s *Screen) underline(lines []string) {
	if y := s.mouse.Y; s.hand && y < len(lines) {
		if found, ok := s.linkAt(lines[y], s.mouse.X); ok && !found.cut {
			lines[y] = lipgloss.StyleRanges(lines[y], lipgloss.NewRange(found.start, found.end, hintKey.Underline(true)))
		}
	}
}
