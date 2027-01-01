package screen

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const (
	headLines  = 5
	tallHeight = 18 // a lower or narrower screen has a short head and no crumbs
	tallWidth  = 60
	frameLines = 12 // a lower one has no frame
	infoWidth  = 56
	blockGap   = 3
	logo       = `
  __      _        _
 / _|__ _| |__ _ _| |__
|  _/ _' | '_ \ '_| / /
|_| \__,_|_.__/_| |_\_\`
	statesText = `STATES
  running    its command runs
  stuck      fabrk gave up, r tries again
  mistake    a condition cannot be read
  needs you  it has a question for you, a answers
  queued     it starts by itself, as soon as it can
  settling   it starts by itself when settle is over
  waiting    a condition is false
  skipped    you took it out, x takes it back
  done       nothing to do`
)

// layout says how the terminal is divided.
type layout struct {
	head, prompt, foot int // lines
	framed, tall       bool
	width, height      int // inside of the frame
}

func (s *Screen) layout() layout {
	l := layout{head: 2, foot: 1, width: s.width}
	l.tall = s.height >= tallHeight && s.width >= tallWidth
	l.framed = s.height >= frameLines
	if l.tall {
		l.head, l.foot = headLines, 2
		if s.prompt.Focused() {
			l.prompt = 3
		}
	}
	l.height = s.height - l.head - l.prompt - l.foot
	if l.framed {
		l.width, l.height = l.width-4, l.height-2
	}
	l.width, l.height = max(1, l.width), max(1, l.height)
	return l
}

func (s *Screen) View() tea.View {
	if !s.same || len(s.shown) == 0 {
		s.shown = strings.Split(s.text(), "\n")
		s.underline(s.shown)
	}
	view := tea.NewView(strings.Join(s.shown, "\n"))
	view.AltScreen = true
	view.MouseMode = tea.MouseModeAllMotion // for the wheel and for links; terminals still select text with shift or option
	return view
}

func (s *Screen) text() string {
	if s.width <= 0 || s.height <= 0 {
		return ""
	}
	size := s.layout()
	lines := s.shortHead()
	if size.tall {
		lines = s.head()
		if s.prompt.Focused() {
			lines = append(lines, framed("", []string{s.promptLine(size.width)}, s.width, 1)...)
		}
	}
	title, body := s.body(size)
	if size.framed {
		lines = append(lines, framed(title, body, s.width, size.height)...)
	} else {
		lines = append(lines, body...)
	}
	room := max(0, s.height-size.foot)
	lines = append(lines[:min(len(lines), room)], make([]string, max(0, room-len(lines)))...)
	if size.tall {
		lines = append(lines, s.footer())
	}
	lines = append(lines, s.lastLine(size))
	return strings.Join(lo.Map(lines, func(line string, _ int) string { return ansi.Truncate(line, s.width, ellipsis) }), "\n")
}

// body returns the lines inside of the frame, and its title.
func (s *Screen) body(size layout) (title string, lines []string) {
	var empty string
	switch s.page {
	case pageHelp:
		s.showHelp(size)
		return "Help", strings.Split(s.manual.View(), "\n")
	case pageOutput:
		if title, empty = s.showOutput(size); empty == "" {
			return title, strings.Split(s.output.text.View(), "\n")
		}
	case pageRule, pageSource:
		title = s.showAbout(size)
		return title, strings.Split(s.about.View(), "\n")
	default:
		rows := s.rows()
		if title, empty = rows.title, rows.empty; len(rows.keys) > 0 {
			list := s.lists[s.page]
			list.show(rows, size.width, size.height)
			return title, strings.Split(list.table.View(), "\n")
		}
	}
	return title, strings.Split(ansi.Wrap(empty, size.width, ""), "\n")
}

// framed draws a box with a title in its upper line.
func framed(title string, lines []string, width, height int) []string {
	inner := max(0, width-4)
	if title != "" {
		title = " " + ansi.Truncate(title, max(0, inner-4), ellipsis) + " "
	}
	free := max(0, width-2-lipgloss.Width(title))
	result := []string{accent.Render("┌"+strings.Repeat("─", free/2)) + accent.Bold(true).Render(title) + accent.Render(strings.Repeat("─", free-free/2)+"┐")}
	side := accent.Render("│")
	for index := range height {
		line := ""
		if index < len(lines) {
			line = lines[index]
		}
		result = append(result, side+" "+fit(line, inner)+" "+side)
	}
	return append(result, accent.Render("└"+strings.Repeat("─", max(0, width-2))+"┘"))
}

// head has what k9s has: facts on the left, keys, projects, and the name when there is room.
func (s *Screen) head() []string {
	fact := func(name, value string) string { return soon.Render(fit(name+":", 10)) + value }
	facts := []string{
		fact("Service", s.serviceText()), fact("Project", lo.CoalesceOrEmpty(s.projectName(), "all")), fact("Identity", lo.CoalesceOrEmpty(s.filter.Identity, "all")),
		fact("Items", s.countText()), fact("Problems", s.problemText()),
	}
	blocks := []string{strings.Join(lo.Map(facts, func(line string, _ int) string { return ansi.Truncate(line, infoWidth, ellipsis) }), "\n")}
	free := s.width - lipgloss.Width(blocks[0])
	add := func(block string, right bool) {
		width := lipgloss.Width(block)
		if width == 0 || free < width+blockGap {
			return
		}
		gap := lo.Ternary(right, free-width, blockGap)
		blocks = append(blocks, strings.Repeat(" ", gap), block)
		free -= gap + width
	}
	menu := lo.Map(s.menu(), func(binding key.Binding, _ int) [2]string {
		return [2]string{hintKey.Render(binding.Help().Key), faint.Render(binding.Help().Desc)}
	})
	for _, part := range lo.Chunk(menu, headLines) {
		add(hintBlock(part), false)
	}
	if slices.Contains([]page{pageItems, pageEvents, pageRules, pageSources}, s.page) {
		projects := [][2]string{{number.Render("<0>"), faint.Render("all")}}
		for index, project := range s.view.Projects[:min(9, len(s.view.Projects))] {
			projects = append(projects, [2]string{number.Render(fmt.Sprintf("<%d>", index+1)), faint.Render(project.Name)})
		}
		for _, part := range lo.Chunk(projects, headLines) {
			add(hintBlock(part), false)
		}
	}
	add(soon.Render(strings.TrimPrefix(logo, "\n")), true)
	return strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, blocks...), "\n")[:headLines]
}

func hintBlock(hints [][2]string) string {
	widest := lo.Max(lo.Map(hints, func(hint [2]string, _ int) int { return lipgloss.Width(hint[0]) }))
	return strings.Join(lo.Map(hints, func(hint [2]string, _ int) string { return fit(hint[0], widest) + " " + hint[1] }), "\n")
}

func (s *Screen) shortHead() []string {
	return []string{bold.Render("fabrk") + " " + s.versionText() + "  " + s.serviceText() + "   " + s.countText(), s.problemText()}
}

func (s *Screen) serviceText() string {
	switch {
	case s.at.IsZero():
		return "reading…"
	case s.view.Running:
		return good.Render("running" + s.since())
	default:
		return soon.Render("not running, s starts it")
	}
}

func (s *Screen) projectName() string {
	if s.filter.Project == "" {
		return ""
	}
	return s.project(s.filter.Project).Name
}

// crumbs is the way to this page.
func (s *Screen) crumbs() string {
	names := map[page]string{pageItems: "items", pageRules: "rules", pageRule: s.rule.Name, pageSources: "triggers", pageSource: s.feed.Name, pageDirs: "dirs", pageEvents: "events", pageItem: s.itemName(s.project(s.item.dir)), pageOutput: "output", pageHelp: "help"}
	way := append(slices.Clone(s.previous), s.page)
	return strings.Join(lo.Map(way, func(page page, index int) string {
		return lo.Ternary(index == len(way)-1, header, accent).Render("<" + names[page] + ">")
	}), " ")
}

// footer is the way to this page, and the version at the right.
func (s *Screen) footer() string {
	left, right := s.crumbs(), s.versionText()
	if s.newer != "" {
		if full := right + soon.Render(": "+s.data.UpgradeCommand()); lipgloss.Width(left)+blockGap+lipgloss.Width(full) <= s.width {
			right = full
		}
	}
	free := s.width - lipgloss.Width(left) - lipgloss.Width(right)
	if free < blockGap {
		return left
	}
	return left + strings.Repeat(" ", free) + right
}

func (s *Screen) versionText() string {
	text := faint.Render(s.data.Version())
	if s.newer != "" {
		text += soon.Render("  " + s.newer + " is available")
	}
	return text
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

func (s *Screen) countText() string {
	_, counts := pick(s.items(), s.filter)
	needed, settling := counts[NeedsYou], counts[Settling]
	roomy := needed+settling == 0
	parts := []string{good.Render(fmt.Sprintf("%d running", counts[Running]))}
	// There is only room for all of them when the zeros leave.
	if roomy || counts[Queued] > 0 {
		parts = append(parts, soon.Render(fmt.Sprintf("%d queued", counts[Queued])))
	}
	if settling > 0 {
		parts = append(parts, soon.Render(fmt.Sprintf("%d settling", settling)))
	}
	if roomy || counts[Stuck] > 0 {
		parts = append(parts, paint(alarm, counts[Stuck], "stuck"))
	}
	if needed > 0 {
		parts = append(parts, paint(yours, needed, lo.Ternary(needed == 1, "needs you", "need you")))
	}
	parts = append(parts, faint.Render(fmt.Sprintf("%d waiting", counts[Waiting])))
	return strings.Join(parts, "  ")
}

func (s *Screen) problemText() string {
	if s.view.Err != nil {
		return alarm.Render(app.Clean(s.view.Err.Error()))
	}
	_, counts := pick(s.items(), s.filter)
	var parts []string
	if broken := lo.CountBy(s.dirs, func(row ProjectRow) bool { return row.Problem }); broken > 0 {
		parts = append(parts, paint(alarm, broken, lo.Ternary(broken == 1, "directory", "directories")+" with a problem, see :dirs"))
	}
	if counts[Mistake] > 0 {
		parts = append(parts, paint(alarm, counts[Mistake], "with a mistake"))
	}
	if paused := lo.CountBy(s.view.Projects, func(project app.ProjectView) bool { return !project.Report.Paused.IsZero() }); paused > 0 {
		parts = append(parts, soon.Render(fmt.Sprintf("%d paused, P goes on", paused)))
	}
	return lo.CoalesceOrEmpty(strings.Join(parts, "  "), faint.Render("no problems"))
}

func paint(style lipgloss.Style, count int, text string) string {
	text = fmt.Sprintf("%d %s", count, text)
	if count == 0 {
		return text
	}
	return style.Render(text)
}

// promptLine is the prompt, with the commands that fit next to it when there is room.
func (s *Screen) promptLine(width int) string {
	const (
		around  = 2  // the prefix and the cursor
		comfort = 20 // from here on the commands move with the text
		unknown = "no such command, there is:  "
	)
	if s.prompt.Prompt != ":" {
		s.prompt.SetWidth(max(1, width-lipgloss.Width(s.prompt.Prompt)-1))
		s.prompt.SetCursor(s.prompt.Position()) // moves a long text to where the cursor is
		return s.prompt.View()
	}
	written := s.prompt.Value()
	names := lo.Filter(commandNames(), func(name string, _ int) bool { return strings.HasPrefix(name, written) })
	wrong := len(names) == 0
	if wrong {
		names = commandNames()
	}
	needed := max(lipgloss.Width(written), lipgloss.Width(names[0])) + blockGap
	hint := faint.Render(strings.Join(names, "  "))
	if wrong && width-around-lipgloss.Width(hint)-len(unknown) >= needed {
		hint = soon.Render(unknown) + hint
	}
	room := min(width-around-lipgloss.Width(hint), max(comfort, needed))
	if room < needed {
		s.prompt.SetWidth(max(1, width-around))
		return s.prompt.View()
	}
	s.prompt.SetWidth(room)
	return fit(s.prompt.View(), around+room) + hint
}

func (s *Screen) lastLine(size layout) string {
	switch {
	case s.prompt.Focused() && !size.tall:
		return s.promptLine(s.width)
	case s.question != nil:
		return soon.Render(s.question.text)
	case s.notice != "" && s.problem:
		return alarm.Render(s.notice)
	case s.notice != "" || size.tall:
		return s.notice
	}
	hints := help.New()
	hints.Styles.ShortKey, hints.Styles.ShortDesc, hints.ShortSeparator = hintKey, faint, "  "
	hints.SetWidth(s.width)
	return hints.ShortHelpView(s.menu())
}

// showHelp writes all keys, next to each other when there is room.
func (s *Screen) showHelp(size layout) {
	section := func(name string, hints [][2]string) string { return bold.Render(name) + "\n" + hintBlock(hints) + "\n" }
	line := func(binding key.Binding, about string) [2]string {
		return [2]string{"  " + hintKey.Render(binding.Help().Key), lo.CoalesceOrEmpty(about, binding.Help().Desc)}
	}
	general := section("KEYS", lo.FilterMap(s.actions, func(action action, _ int) ([2]string, bool) {
		return line(action.Binding, action.about), !slices.Equal(action.pages, []page{pageHelp})
	}))
	navigation := section("NAVIGATION", lo.Map([]key.Binding{keyUp, keyDown, keyPgUp, keyPgDown, keyTop, keyBottom, keyQuit}, func(binding key.Binding, _ int) [2]string { return line(binding, "") }))
	text := lipgloss.JoinHorizontal(lipgloss.Top, general, strings.Repeat(" ", blockGap), navigation+"\n"+statesText)
	if lipgloss.Width(text) > size.width {
		text = strings.Join([]string{general, navigation, statesText}, "\n")
	}
	s.manual.SetWidth(size.width)
	s.manual.SetHeight(size.height)
	s.manual.SetContent(text)
}

// rows is what the list on this page shows.
func (s *Screen) rows() *rows {
	switch {
	case s.at.IsZero():
		return &rows{title: "Items", empty: "reading the added directories…"}
	case s.view.Err != nil:
		return &rows{title: "Items", empty: app.Clean(s.view.Err.Error())}
	case len(s.view.Projects) == 0:
		return &rows{title: "Items", empty: "no directories added yet, add one with: fabrk add <dir>"}
	}
	switch s.page {
	case pageRules:
		return s.ruleRows()
	case pageSources:
		return s.triggerRows()
	case pageDirs:
		return s.dirRows()
	case pageEvents:
		return s.eventRows()
	case pageItem:
		return s.itemRows()
	default:
		return s.itemsRows()
	}
}

// listTitle is like in k9s: what, which of them, how many, and the filter.
func (s *Screen) listTitle(name string, count int) string {
	which := lo.CoalesceOrEmpty(strings.Join(lo.Compact([]string{s.projectName(), s.filter.Trigger, s.filter.Rule, s.filter.Identity, s.filter.Type}), ", "), "all")
	title := fmt.Sprintf("%s(%s)[%d]", name, which, count)
	if s.filter.Text != "" {
		title += " </" + s.filter.Text + ">"
	}
	return title
}

func orDash(text string) string { return lo.CoalesceOrEmpty(text, "-") }

func (s *Screen) itemsRows() *rows {
	fit, counts := pick(s.items(), s.filter)
	known := s.known
	if s.flat {
		known = nil
	}
	items := tree(fit, known)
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
	return &rows{
		title: s.listTitle("Items", len(fit)),
		columns: []column{
			{"ITEM", 20, 40, 0, 0}, {"TYPE", 4, 12, 5, 3}, {"TITLE", 8, 50, 2, 4}, {"RULE", 6, 24, 6, 6}, {"IDENTITY", 8, 20, 4, 2},
			{"STATE", 7, 14, 0, 0}, {"FINISHED", 8, 40, 3, 1}, {"WHY", 24, 200, 1, 5},
		},
		cells: lo.Map(items, func(row branch, _ int) []string {
			return []string{row.lines + row.Name, orDash(row.Type), row.Title, row.Rule, orDash(row.Identity), row.StateText(), orDash(row.Finished), row.Why}
		}),
		keys: lo.Map(items, func(row branch, _ int) string { return row.key() }),
		color: func(index int) lipgloss.Style {
			return lo.Ternary(items[index].above, faint, colorOf(items[index].State))
		},
		enter: func(index int) tea.Cmd {
			s.openItem(items[index].Dir, items[index].ItemID)
			return nil
		},
		empty: empty,
	}
}

func colorOf(state State) lipgloss.Style {
	return [...]lipgloss.Style{good, alarm, alarm, yours, soon, soon, faint, faint, faint}[state]
}

func (s *Screen) dirRows() *rows {
	const dirLeast, stateLeast, stateMost = 10, 12, 80
	count := func(count int) string { return lo.Ternary(count == 0, "-", strconv.Itoa(count)) }
	least := stateLeast
	for _, row := range s.dirs {
		if row.Problem { // the numbers leave before its text gets shorter
			least = max(least, min(stateMost, lipgloss.Width(row.State)))
		}
	}
	// The numbers leave before a path gets shorter, too.
	paths := lo.Map(s.dirs, func(row ProjectRow, _ int) string { return app.Clean(row.Dir) })
	widest := lo.Max(lo.Map(paths, func(path string, _ int) int { return lipgloss.Width(path) }))
	dirs := max(dirLeast, min(widest, s.layout().width-least-2*columnGap))
	return &rows{
		title:   fmt.Sprintf("Dirs(all)[%d]", len(s.dirs)),
		columns: []column{{"DIRECTORY", dirs, dirs, 0, 0}, {"STATE", least, stateMost, 0, 0}, {"RUNS", 4, 8, 4, 4}, {"ITEMS", 5, 6, 3, 3}, {"QUEUED", 6, 6, 6, 6}, {"SETTLING", 8, 8, 5, 5}, {"STUCK", 5, 5, 7, 7}, {"NEXT POLL", 9, 9, 2, 2}, {"LAST EVENT", 10, 50, 1, 1}},
		cells: lo.Map(s.dirs, func(row ProjectRow, index int) []string {
			return []string{fitEnd(paths[index], dirs), row.State, row.Runs, count(row.Items), count(row.Queued), count(row.Settling), count(row.Stuck), row.NextPoll, row.LastEvent}
		}),
		keys:  lo.Map(s.dirs, func(row ProjectRow, _ int) string { return row.Dir }),
		color: func(index int) lipgloss.Style { return lo.Ternary(s.dirs[index].Problem, alarm, lipgloss.NewStyle()) },
		enter: func(index int) tea.Cmd {
			s.filter.Project = s.dirs[index].Dir
			s.goTo(pageItems)
			return nil
		},
	}
}

func (s *Screen) eventRows() *rows {
	if s.changes == nil || s.changes.filter != s.filter {
		s.changes = &eventsPage{filter: s.filter, rows: s.newEventRows()}
	}
	return s.changes.rows
}

func (s *Screen) newEventRows() *rows {
	events := s.events()
	return &rows{
		title:   s.listTitle("Events", len(events)),
		columns: []column{{"TIME", 8, 15, 3, 3}, {"PROJECT", 6, 20, 2, 2}, {"EVENT", 6, 6, 0, 0}, {"ITEM", 10, 32, 0, 0}, {"RULE", 6, 24, 4, 4}, {"REASON", 24, 200, 1, 1}},
		cells: lo.Map(events, func(event projectEvent, _ int) []string {
			return []string{event.Time.Local().Format("2 Jan 15:04:05"), event.project, string(event.Type), event.Label(), event.Rule, event.Reason}
		}),
		keys: lo.Map(events, func(event projectEvent, _ int) string {
			return strings.Join([]string{event.dir, event.Time.Format(time.RFC3339Nano), string(event.Type), event.Rule, event.Item}, "\x00")
		}),
		color: func(index int) lipgloss.Style {
			return map[model.EventType]lipgloss.Style{model.EventStart: good, model.EventStuck: alarm, model.EventReason: faint}[events[index].Type]
		},
		enter: func(index int) tea.Cmd {
			if event := events[index]; event.Item != "" && event.Type != model.EventReload {
				s.openItem(event.dir, event.Item)
			}
			return nil
		},
		empty: "nothing happened yet",
	}
}
