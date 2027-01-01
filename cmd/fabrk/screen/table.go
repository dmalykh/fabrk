package screen

import (
	"cmp"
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
	yours    = lipgloss.NewStyle().Foreground(lipgloss.Magenta).Bold(true)
	accent   = lipgloss.NewStyle().Foreground(lipgloss.Cyan)
	hintKey  = lipgloss.NewStyle().Foreground(lipgloss.Blue).Bold(true)
	number   = lipgloss.NewStyle().Foreground(lipgloss.Magenta).Bold(true)
	header   = lipgloss.NewStyle().Foreground(lipgloss.Black).Background(lipgloss.Cyan).Bold(true)
)

// column of a table. It is as wide as its widest cell, between least and most.
type column struct {
	title string
	least int
	most  int
	order int // which column gets smaller first; 0 = the last one
	leave int // which column leaves first when that is not enough; 0 = it never leaves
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
	by := func(rank func(column) int) []int {
		order := lo.Range(len(columns))
		slices.SortStableFunc(order, func(a, b int) int { return rank(columns[a]) - rank(columns[b]) })
		return order
	}
	never := len(columns) + 1
	for _, index := range by(func(column column) int { return cmp.Or(column.order, never) }) {
		if over := tooWide(); over > 0 {
			sizes[index] = max(min(sizes[index], columns[index].least), sizes[index]-over)
		}
	}
	for _, index := range by(func(column column) int { return column.leave }) {
		if tooWide() > 0 && columns[index].leave > 0 {
			sizes[index] = 0
		}
	}
	// The last one takes what is left, so the mark of a row goes from side to side.
	if _, last, found := lo.FindLastIndexOf(sizes, func(size int) bool { return size > 0 }); found {
		sizes[last] = max(1, sizes[last]-tooWide())
	}
	return sizes
}

// fit makes a text exactly as wide as asked. Wide characters count as two.
func fit(text string, width int) string {
	text = ansi.Truncate(text, width, ellipsis)
	return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
}

// fitEnd cuts a text that is too wide at its start: the end of a path says the most.
func fitEnd(text string, width int) string {
	over := lipgloss.Width(text) - width
	if over <= 0 {
		return text
	}
	return ansi.TruncateLeft(text, over+lipgloss.Width(ellipsis), ellipsis)
}
