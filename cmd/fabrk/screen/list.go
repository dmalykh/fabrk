package screen

import (
	"slices"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/lo"
)

// rows is what a list shows.
type rows struct {
	title   string
	columns []column
	cells   [][]string
	keys    []string                 // one per row
	color   func(int) lipgloss.Style // nil when the cells have their own colors
	enter   func(index int) tea.Cmd
	empty   string // shown when there are no rows

	sizes []int // of the columns, for width
	width int
}

func (r *rows) fit(width int) []int {
	if r.sizes == nil || r.width != width {
		r.width, r.sizes = width, widths(r.columns, r.cells, width-columnGap)
	}
	return r.sizes
}

// list is a table that remembers what is selected while the rows change under it.
type list struct {
	table table.Model
	key   string // of the selected row
	width int
	high  int
}

func newList() *list {
	return &list{table: table.New(table.WithFocused(true), table.WithKeyMap(tableKeys()), table.WithStyles(table.Styles{
		Header: header.PaddingRight(columnGap), Cell: lipgloss.NewStyle().PaddingRight(columnGap), Selected: selected,
	}))}
}

// show gives the table its rows and finds the selected one again. When it left, the row at its place is selected.
func (l *list) show(rows *rows, width, height int) {
	index := l.table.Cursor()
	if found := slices.Index(rows.keys, l.key); found >= 0 {
		index = found
	}
	index = max(0, min(index, len(rows.keys)-1))
	l.key = ""
	if len(rows.keys) > 0 {
		l.key = rows.keys[index]
	}

	shown := make([]table.Row, len(rows.cells))
	for at, cells := range rows.cells {
		shown[at] = cells
	}
	// The table only draws rows near the selected one, so only those need colors.
	for at := max(0, index-height); at < min(len(shown), index+height+1); at++ {
		switch {
		case at == index: // a color would end the mark of the row
			shown[at] = lo.Map(rows.cells[at], func(cell string, _ int) string { return ansi.Strip(cell) })
		case rows.color != nil:
			style := rows.color(at)
			shown[at] = lo.Map(rows.cells[at], func(cell string, _ int) string { return style.Render(cell) })
		}
	}
	// The table draws itself after each of these calls.
	if l.width != width || l.high != height {
		l.width, l.high = width, height
		l.table.SetWidth(width)
		l.table.SetHeight(height)
	}
	columns := lo.Map(rows.columns, func(column column, at int) table.Column {
		return table.Column{Title: column.title, Width: rows.fit(width)[at]}
	})
	if !slices.Equal(l.table.Columns(), columns) {
		l.table.SetColumns(columns)
	}
	l.table.SetRows(shown)
	if len(shown) > 0 && l.table.Cursor() != index {
		l.table.SetCursor(index)
	}
}

func (l *list) press(rows *rows, key tea.KeyPressMsg) {
	l.table, _ = l.table.Update(key)
	if len(rows.keys) > 0 {
		l.key = rows.keys[l.table.Cursor()]
	}
}
