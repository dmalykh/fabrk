package screen

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/lo"
)

const (
	columnGap = 2
	ellipsis  = "…"
)

// Only the 16 colors of the terminal, so its own theme decides how they look. A color never says more than a word next to it.
var (
	bold     = lipgloss.NewStyle().Bold(true)
	faint    = lipgloss.NewStyle().Faint(true)
	selected = lipgloss.NewStyle().Reverse(true)
	good     = lipgloss.NewStyle().Foreground(lipgloss.Green)
	alarm    = lipgloss.NewStyle().Foreground(lipgloss.Red)
	soon     = lipgloss.NewStyle().Foreground(lipgloss.Yellow)
)

// column of a table. It is as wide as its widest cell, between least and most.
type column struct {
	title string
	least int
	most  int
	order int // which column gets smaller first, and then leaves first; 0 = the last one to get smaller, and it never leaves
}

// widths fits the columns into a width. A column that leaves has the width 0.
func widths(columns []column, rows [][]string, width int) []int {
	sizes := lo.Map(columns, func(column column, index int) int {
		widest := lipgloss.Width(column.title)
		for _, row := range rows {
			widest = max(widest, lipgloss.Width(row[index]))
		}
		return min(widest, column.most)
	})
	tooWide := func() int {
		shown := lo.CountBy(sizes, func(size int) bool { return size > 0 })
		return lo.Sum(sizes) + columnGap*max(0, shown-1) - width
	}
	order := lo.Range(len(columns))
	last := len(columns) + 1
	rank := func(index int) int { return lo.Ternary(columns[index].order == 0, last, columns[index].order) }
	slices.SortStableFunc(order, func(a, b int) int { return rank(a) - rank(b) })
	for _, index := range order {
		if over := tooWide(); over > 0 {
			sizes[index] = max(min(sizes[index], columns[index].least), sizes[index]-over)
		}
	}
	for _, index := range order {
		if tooWide() > 0 && columns[index].order > 0 {
			sizes[index] = 0
		}
	}
	return sizes
}

func tableLine(cells []string, sizes []int) string {
	var parts []string
	for index, cell := range cells {
		if sizes[index] > 0 {
			parts = append(parts, fit(cell, sizes[index]))
		}
	}
	return strings.TrimRight(strings.Join(parts, strings.Repeat(" ", columnGap)), " ")
}

// fit makes a text exactly as wide as asked. Wide characters count as two.
func fit(text string, width int) string {
	text = ansi.Truncate(text, width, ellipsis)
	return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
}

// list remembers what is selected while the rows change under it.
type list struct {
	key   string // of the selected row
	index int
	top   int // the first row on the screen
}

// update finds the selected row again. When it left, the row at its place is selected.
func (l *list) update(keys []string, height int) {
	if found := slices.Index(keys, l.key); found >= 0 {
		l.index = found
	}
	l.index = max(0, min(l.index, len(keys)-1))
	l.key = ""
	if len(keys) > 0 {
		l.key = keys[l.index]
	}
	l.top = max(l.index-height+1, min(l.top, l.index))
	l.top = max(0, min(l.top, len(keys)-height))
}

func (l *list) move(keys []string, to int) {
	if len(keys) > 0 {
		l.index = max(0, min(to, len(keys)-1))
		l.key = keys[l.index]
	}
}
