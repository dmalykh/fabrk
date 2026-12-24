package screen

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const (
	headLines = 2
	airHeight = 14 // a lower screen has no empty lines
	helpText  = `
MOVE
  ↑ ↓ or k j       one row
  pgup pgdown      one page
  g G              first and last row
  enter            open an item, a directory or a run
  esc              go back, or clear the filters

SHOW
  w                also items that wait or are done, and why reasons changed
  p                next project
  i                next identity
  /                filter by text
  :items :dirs :events    the three lists

DO
  r                try a stuck item again
  s                start or stop the service
  q                leave the screen, everything goes on

STATES
  running          its command runs
  stuck            fabrk gave up, r tries again
  mistake          a condition cannot be read for this item
  queued           all conditions are true, it starts by itself
  waiting          a condition is false; the first one is shown, and how many more
  done             nothing to do
`
)

// body is the part of the screen between the head and the last line.
type body struct {
	head  string
	lines []string
	keys  []string // one per line; only for a list
	enter func(index int) tea.Cmd
	empty string // shown when there are no lines
}

func (s *Screen) View() tea.View {
	view := tea.NewView(s.text())
	view.AltScreen = true
	return view
}

// air is an empty line under the head when there is room.
func (s *Screen) air() int { return lo.Ternary(s.height >= airHeight, 1, 0) }

func (s *Screen) bodyHeight() int { return max(1, s.height-headLines-s.air()-2) } // the head of the table and the last line

func (s *Screen) text() string {
	if s.width <= 0 || s.height <= 0 {
		return ""
	}
	lines := []string{s.titleLine(), s.countLine()}
	if s.air() > 0 {
		lines = append(lines, "")
	}
	body := s.body()
	lines = append(lines, bold.Render(ansi.Truncate(body.head, s.width, ellipsis)))
	shown := s.window(body)
	if len(body.lines) == 0 {
		shown = strings.Split(ansi.Wrap(body.empty, max(1, s.width-1), ""), "\n")
	}
	shown = shown[:min(len(shown), s.bodyHeight())]
	lines = append(lines, shown...)
	for len(lines) < s.height-1 {
		lines = append(lines, "")
	}
	lines = append(lines[:min(len(lines), s.height-1)], s.lastLine())
	return strings.Join(lo.Map(lines, func(line string, _ int) string { return ansi.Truncate(line, s.width, ellipsis) }), "\n")
}

// window returns the lines that fit, with the selected one marked.
func (s *Screen) window(body body) []string {
	height := s.bodyHeight()
	if s.page == pageOutput {
		top := s.output.start(height)
		return body.lines[top:min(len(body.lines), top+height)]
	}
	if s.page == pageHelp {
		top := max(0, min(s.helpTop, len(body.lines)-height)) // the terminal can be higher now
		return body.lines[top:]
	}
	list, isList := s.lists[s.page]
	if !isList {
		return body.lines
	}
	list.update(body.keys, height)
	shown := slices.Clone(body.lines[list.top:min(len(body.lines), list.top+height)])
	if marked := list.index - list.top; marked < len(shown) {
		shown[marked] = selected.Render(fit(ansi.Strip(shown[marked]), s.width))
	}
	return shown
}

func (s *Screen) titleLine() string {
	state := soon.Render("not running, s starts it")
	switch {
	case s.at.IsZero():
		state = "reading…"
	case s.view.Running:
		state = good.Render("running" + s.since())
	}
	name := func(value, all string) string { return lo.Ternary(value == "", all, value) }
	project := ""
	if s.filter.Project != "" {
		project = s.project(s.filter.Project).Name
	}
	line := bold.Render("fabrk") + "  " + state + "   project: " + name(project, "all") + "   identity: " + name(s.filter.Identity, "all")
	if s.filter.Text != "" {
		line += "   text: " + s.filter.Text
	}
	return line
}

func (s *Screen) since() string {
	started := lo.FilterMap(s.view.Projects, func(project app.ProjectView, _ int) (time.Time, bool) {
		return project.Report.Started, project.Running && !project.Report.Started.IsZero()
	})
	if len(started) == 0 {
		return ""
	}
	return " since " + clock(slices.MinFunc(started, time.Time.Compare), s.at)
}

func (s *Screen) countLine() string {
	if s.view.Err != nil {
		return alarm.Render(app.Clean(s.view.Err.Error()))
	}
	_, counts := s.rows()
	parts := []string{
		good.Render(fmt.Sprintf("%d running", counts[Running])), soon.Render(fmt.Sprintf("%d queued", counts[Queued])),
		paint(alarm, counts[Stuck], "stuck"), faint.Render(fmt.Sprintf("%d waiting", counts[Waiting])),
	}
	if counts[Mistake] > 0 {
		parts = append(parts, paint(alarm, counts[Mistake], "with a mistake"))
	}
	if broken := lo.CountBy(s.dirs, func(row ProjectRow) bool { return row.Problem }); broken > 0 {
		parts = append(parts, paint(alarm, broken, "with a problem, see :dirs"))
	}
	return strings.Join(parts, "   ")
}

func paint(style lipgloss.Style, count int, text string) string {
	text = fmt.Sprintf("%d %s", count, text)
	if count == 0 {
		return text
	}
	return style.Render(text)
}

func (s *Screen) lastLine() string {
	switch {
	case s.input != nil:
		// The end of a long text stays visible, because that is where the cursor is.
		text := s.input.prefix + s.input.text
		return ansi.TruncateLeft(text, max(0, lipgloss.Width(text)-s.width+1), "") + "█"
	case s.question:
		return soon.Render("Stop the service? Running commands go on. y/n")
	case s.notice != "" && s.problem:
		return alarm.Render(s.notice)
	case s.notice != "":
		return s.notice
	}
	hints := map[page]string{
		pageItems:  "enter open  w waiting  p project  i identity  / filter  : lists  r retry  s service  ? help  q quit",
		pageDirs:   "enter items  : lists  s service  ? help  q quit",
		pageEvents: "enter item  w reasons  p project  i identity  / filter  : lists  ? help  q quit",
		pageItem:   "enter output of a run  r retry  esc back  ? help  q quit",
		pageOutput: "↑ ↓ scroll  G follow  esc back  q quit",
		pageHelp:   "↑ ↓ scroll  esc back  q quit",
	}
	return faint.Render(hintsFor(hints[s.page], s.width))
}

// hintsFor leaves out what does not fit, but never the last two: they lead to all others and out.
func hintsFor(text string, width int) string {
	hints := strings.Split(text, "  ")
	for len(hints) > 2 && lipgloss.Width(strings.Join(hints, "  ")) > width {
		hints = slices.Delete(hints, len(hints)-3, len(hints)-2)
	}
	return strings.Join(hints, "  ")
}

func (s *Screen) body() body {
	switch {
	case s.page == pageHelp:
		return body{head: "Help", lines: strings.Split(strings.Trim(helpText, "\n"), "\n")}
	case s.at.IsZero():
		return body{empty: "reading the added directories…"}
	case len(s.view.Projects) == 0 && s.view.Err == nil:
		return body{empty: "no directories added yet, add one with: fabrk add <dir>"}
	}
	switch s.page {
	case pageDirs:
		return s.dirsBody()
	case pageEvents:
		return s.eventsBody()
	case pageItem:
		return s.itemBody()
	case pageOutput:
		return s.outputBody()
	default:
		return s.itemsBody()
	}
}

func (s *Screen) itemsBody() body {
	rows, counts := s.rows()
	cells := lo.Map(rows, func(row Row, _ int) []string {
		return []string{row.Name, row.Title, row.Stage, row.StateText(), row.Why}
	})
	columns := []column{{"ITEM", 10, 32, 0}, {"TITLE", 8, 50, 2}, {"STAGE", 10, 44, 3}, {"STATE", 7, 14, 0}, {"WHY", 24, 200, 1}}
	sizes := widths(columns, cells, s.width)
	empty := "no items"
	if !s.view.Running && lo.EveryBy(s.view.Projects, func(project app.ProjectView) bool { return project.Report.Time.IsZero() }) {
		empty = "fabrk did not work here yet, s starts it"
	}
	if s.filter != (Filter{Waiting: s.filter.Waiting}) {
		empty = "no items fit, esc clears the filters"
	}
	if hidden := counts[Waiting] + counts[Done]; hidden > 0 {
		empty = fmt.Sprintf("nothing runs or is queued; w shows %d waiting or done", hidden)
	}
	return body{
		head: headOf(columns, sizes),
		lines: lo.Map(rows, func(row Row, index int) string {
			colored := slices.Clone(cells[index])
			colored[3] = colorOf(row.State).Render(row.StateText())
			return tableLine(colored, sizes)
		}),
		keys: lo.Map(rows, func(row Row, _ int) string { return row.key() }),
		enter: func(index int) tea.Cmd {
			s.openItem(rows[index].Dir, rows[index].ItemID)
			return nil
		},
		empty: empty,
	}
}

func headOf(columns []column, sizes []int) string {
	return tableLine(lo.Map(columns, func(column column, _ int) string { return column.title }), sizes)
}

func colorOf(state State) lipgloss.Style {
	return [...]lipgloss.Style{good, alarm, alarm, soon, faint, faint}[state]
}

func (s *Screen) dirsBody() body {
	rows := s.dirs
	number := func(count int) string { return lo.Ternary(count == 0, "-", strconv.Itoa(count)) }
	cells := lo.Map(rows, func(row ProjectRow, _ int) []string {
		return []string{row.Name, row.State, row.Runs, number(row.Items), number(row.Queued), number(row.Stuck), row.NextPoll, row.LastEvent}
	})
	columns := []column{{"DIRECTORY", 10, 30, 0}, {"STATE", 12, 80, 0}, {"RUNS", 4, 8, 4}, {"ITEMS", 5, 6, 3}, {"QUEUED", 6, 6, 5}, {"STUCK", 5, 5, 6}, {"NEXT POLL", 9, 9, 2}, {"LAST EVENT", 10, 50, 1}}
	sizes := widths(columns, cells, s.width)
	return body{
		head: headOf(columns, sizes),
		lines: lo.Map(rows, func(row ProjectRow, index int) string {
			if row.Problem {
				cells[index][1] = alarm.Render(row.State)
			}
			return tableLine(cells[index], sizes)
		}),
		keys: lo.Map(rows, func(row ProjectRow, _ int) string { return row.Dir }),
		enter: func(index int) tea.Cmd {
			s.filter.Project = rows[index].Dir
			s.goTo(pageItems)
			return nil
		},
		empty: "no directories",
	}
}

func (s *Screen) eventsBody() body {
	if s.changes == nil || s.changes.filter != s.filter || s.changes.width != s.width {
		s.changes = &eventsPage{filter: s.filter, width: s.width, body: s.newEventsBody()}
	}
	return s.changes.body
}

func (s *Screen) newEventsBody() body {
	events := s.events()
	cells := lo.Map(events, func(event projectEvent, _ int) []string {
		return []string{event.Time.Local().Format("2 Jan 15:04:05"), event.project, string(event.Type), event.Label(), event.Rule, event.Reason}
	})
	columns := []column{{"TIME", 8, 15, 3}, {"PROJECT", 6, 20, 2}, {"EVENT", 6, 6, 0}, {"ITEM", 10, 32, 0}, {"RULE", 6, 24, 4}, {"REASON", 24, 200, 1}}
	sizes := widths(columns, cells, s.width)
	return body{
		head:  headOf(columns, sizes),
		lines: lo.Map(cells, func(row []string, _ int) string { return tableLine(row, sizes) }),
		keys: lo.Map(events, func(event projectEvent, _ int) string {
			return strings.Join([]string{event.dir, event.Time.Format(time.RFC3339Nano), string(event.Type), event.Rule, event.Item}, "\x00")
		}),
		enter: func(index int) tea.Cmd {
			if event := events[index]; event.Item != "" && event.Type != model.EventReload {
				s.openItem(event.dir, event.Item)
			}
			return nil
		},
		empty: "nothing happened yet",
	}
}
