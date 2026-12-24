package screen

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const lookPause = time.Second

// Source is what the screen shows and what it can change.
type Source interface {
	Look(ctx context.Context) app.Overview
	Tail(ctx context.Context, dir, runID string) (string, error)
	Retry(ctx context.Context, dir, rule, itemID string) error
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

type page int

const (
	pageItems page = iota
	pageDirs
	pageEvents
	pageItem
	pageOutput
	pageHelp
)

// Screen is the state of the terminal.
type Screen struct {
	ctx    context.Context //nolint:containedctx // commands of Bubble Tea have no other way to get it
	source Source

	view   app.Overview
	at     time.Time // of the view, zero before the first one
	all    []Row     // of the view; with a long history they take too long for every key
	dirs   []ProjectRow
	width  int
	height int

	page     page
	previous []page
	filter   Filter
	lists    map[page]*list
	item     itemRef
	output   output
	helpTop  int
	changes  *eventsPage // nil when it has to be made again

	input    *input
	question bool // stop the service?
	busy     bool // it starts or stops
	notice   string
	problem  bool // the notice is one
}

type itemRef struct{ dir, id string }

// input is the last line while a person writes in it.
type input struct {
	prefix string
	text   string
}

func New(ctx context.Context, source Source) *Screen {
	return &Screen{ctx: ctx, source: source, lists: map[page]*list{pageItems: {}, pageDirs: {}, pageEvents: {}, pageItem: {}}}
}

// Run shows the screen until a person leaves it.
func Run(ctx context.Context, source Source) error {
	_, err := tea.NewProgram(New(ctx, source), tea.WithContext(ctx)).Run()
	if ctx.Err() != nil || errors.Is(err, tea.ErrInterrupted) {
		return nil
	}
	return err
}

type (
	lookMsg struct {
		view app.Overview
		at   time.Time
	}
	tickMsg   struct{}
	outputMsg struct {
		runID string
		text  string
		err   error
	}
	// doneMsg is the answer to a key that changes something.
	doneMsg struct {
		notice string
		err    error
		served bool // it was about the service
	}
)

func (s *Screen) Init() tea.Cmd { return s.look }

func (s *Screen) look() tea.Msg { return lookMsg{view: s.source.Look(s.ctx), at: time.Now()} }

func (s *Screen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
	case lookMsg:
		s.view, s.at = msg.view, msg.at
		s.changes = nil
		s.all, s.dirs = allRows(s.view, s.at), Projects(s.view, s.at)
		// The next look waits for the end of this one, so a slow disk never piles them up.
		return s, tea.Batch(tea.Tick(lookPause, func(time.Time) tea.Msg { return tickMsg{} }), s.readOutput())
	case tickMsg:
		return s, s.look
	case outputMsg:
		s.takeOutput(msg)
	case doneMsg:
		s.busy = s.busy && !msg.served
		s.notice, s.problem = msg.notice, msg.err != nil
		if msg.err != nil {
			s.notice = app.Clean(msg.err.Error())
		}
	case tea.PasteMsg:
		if s.input != nil {
			s.write(s.input.text + app.Clean(msg.Content))
		}
	case tea.KeyPressMsg:
		return s, s.press(msg)
	}
	return s, nil
}

func (s *Screen) press(key tea.KeyPressMsg) tea.Cmd {
	name := key.String()
	if name == "ctrl+c" {
		return tea.Quit
	}
	s.notice, s.problem = "", false
	switch {
	case s.question:
		s.question = false
		if name == "y" {
			return s.serve("stopping…", "fabrk stopped; running commands go on", s.source.Stop)
		}
		return nil
	case s.input != nil:
		return s.pressInput(key)
	}
	switch name {
	case "q":
		return tea.Quit
	case "esc":
		s.back()
	case "?":
		s.help()
	case ":", "/":
		s.input = &input{prefix: name}
		if name == "/" {
			s.input.text = s.filter.Text
		}
	case "w":
		s.filter.Waiting = !s.filter.Waiting
	case "p":
		s.filter.Project = next(lo.Map(s.view.Projects, func(project app.ProjectView, _ int) string { return project.Dir }), s.filter.Project)
	case "i":
		s.filter.Identity = next(s.identities(), s.filter.Identity)
	case "s":
		return s.pressService()
	case "r":
		return s.pressRetry()
	case "enter":
		return s.enter()
	default:
		s.move(name)
	}
	return nil
}

// next goes through the values, and from the last one back to none.
func next(values []string, current string) string {
	index := slices.Index(values, current) + 1
	if index >= len(values) {
		return ""
	}
	return values[index]
}

func (s *Screen) identities() []string {
	var names []string
	for _, project := range s.view.Projects {
		for _, rule := range project.Report.Rules {
			names = append(names, rule.Identity)
		}
		for _, run := range project.Report.Active {
			names = append(names, run.Identity)
		}
	}
	slices.Sort(names)
	return lo.Without(slices.Compact(names), "")
}

func (s *Screen) move(name string) {
	page := max(1, s.bodyHeight()-1)
	steps := map[string]int{"up": -1, "k": -1, "down": 1, "j": 1, "pgup": -page, "ctrl+b": -page, "pgdown": page, "ctrl+f": page, "space": page}
	const far = 1 << 30
	step, known := steps[name]
	switch name {
	case "g", "home":
		step, known = -far, true
	case "G", "end":
		step, known = far, true
	}
	if !known {
		return
	}
	switch s.page {
	case pageOutput:
		s.output.scroll(step, s.bodyHeight())
		return
	case pageHelp:
		s.helpTop = max(0, min(s.helpTop+step, len(s.body().lines)-s.bodyHeight()))
		return
	}
	if current, ok := s.lists[s.page]; ok {
		body := s.body()
		current.update(body.keys, s.bodyHeight()) // the rows can be newer than the last look at the list
		current.move(body.keys, current.index+step)
	}
}

func (s *Screen) pressInput(key tea.KeyPressMsg) tea.Cmd {
	switch key.String() {
	case "esc":
		if s.input.prefix == "/" {
			s.filter.Text = ""
		}
		s.input = nil
	case "enter":
		done := *s.input
		s.input = nil
		if done.prefix == ":" {
			return s.command(done.text)
		}
	case "backspace":
		if letters := []rune(s.input.text); len(letters) > 0 {
			s.write(string(letters[:len(letters)-1]))
			return nil
		}
		s.input = nil
	default:
		s.write(s.input.text + key.Text)
	}
	return nil
}

// write changes the input. The text filter works while it is written.
func (s *Screen) write(text string) {
	s.input.text = text
	if s.input.prefix == "/" {
		s.filter.Text = text
	}
}

func (s *Screen) command(text string) tea.Cmd {
	switch strings.TrimSpace(text) {
	case "":
	case "items":
		s.goTo(pageItems)
	case "dirs":
		s.goTo(pageDirs)
	case "events":
		s.goTo(pageEvents)
	case "help":
		s.help()
	case "q", "quit":
		return tea.Quit
	default:
		s.notice, s.problem = "unknown: "+text, true
	}
	return nil
}

// goTo shows one of the lists.
func (s *Screen) goTo(page page) { s.page, s.previous = page, nil }

// open shows a page that esc leaves again.
func (s *Screen) open(page page) {
	if s.page != page {
		s.previous = append(s.previous, s.page)
		s.page = page
	}
}

func (s *Screen) help() {
	s.helpTop = 0
	s.open(pageHelp)
}

func (s *Screen) back() {
	if last, ok := lo.Last(s.previous); ok {
		s.page, s.previous = last, s.previous[:len(s.previous)-1]
		return
	}
	if cleared := (Filter{Waiting: s.filter.Waiting}); s.filter != cleared {
		s.filter = cleared
		return
	}
	s.page = pageItems
}

func (s *Screen) enter() tea.Cmd {
	current, isList := s.lists[s.page]
	if !isList {
		return nil
	}
	body := s.body()
	current.update(body.keys, s.bodyHeight())
	if len(body.keys) == 0 {
		return nil
	}
	return body.enter(current.index)
}

func (s *Screen) pressService() tea.Cmd {
	switch {
	case s.busy || s.at.IsZero():
		return nil
	case s.view.Running:
		s.question = true
		return nil
	default:
		return s.serve("starting…", "fabrk started", s.source.Start)
	}
}

func (s *Screen) serve(during, after string, change func(context.Context) error) tea.Cmd {
	s.busy, s.notice = true, during
	return func() tea.Msg { return doneMsg{notice: after, err: change(s.ctx), served: true} }
}

func (s *Screen) pressRetry() tea.Cmd {
	row, found := s.current()
	stuck := lo.FilterMap(s.project(row.Dir).Report.Verdicts, func(verdict model.Verdict, _ int) (string, bool) {
		return verdict.Rule, verdict.ItemID == row.ItemID && verdict.State == model.VerdictStuck
	})
	if !found || len(stuck) == 0 {
		s.notice, s.problem = "only a stuck item can be tried again", true
		return nil
	}
	notice := row.Name + " will be tried again: " + strings.Join(stuck, ", ")
	if !s.view.Running {
		notice += ", when fabrk runs"
	}
	return func() tea.Msg {
		return doneMsg{notice: notice, err: errors.Join(lo.Map(stuck, func(rule string, _ int) error {
			return s.source.Retry(s.ctx, row.Dir, rule, row.ItemID)
		})...)}
	}
}

// current is the item that a key is about.
func (s *Screen) current() (Row, bool) {
	switch s.page {
	case pageItems:
		rows, _ := s.rows()
		list := s.lists[pageItems]
		list.update(lo.Map(rows, func(row Row, _ int) string { return row.key() }), s.bodyHeight())
		if len(rows) == 0 {
			return Row{}, false
		}
		return rows[list.index], true
	case pageItem, pageOutput:
		return lo.Find(s.all, func(row Row) bool { return row.Dir == s.item.dir && row.ItemID == s.item.id })
	default:
		return Row{}, false
	}
}

func (s *Screen) rows() (rows []Row, counts map[State]int) { return pick(s.all, s.filter) }

func (s *Screen) project(dir string) app.ProjectView {
	project, _ := lo.Find(s.view.Projects, func(project app.ProjectView) bool { return project.Dir == dir })
	return project
}

// events returns the newest first. Changed reasons are only shown together with the waiting items.
func (s *Screen) events() []projectEvent {
	var events []projectEvent
	for _, project := range s.view.Projects {
		identities := lo.SliceToMap(project.Report.Rules, func(rule model.RuleReport) (string, string) { return rule.Name, rule.Identity })
		for _, event := range project.Events {
			fits := s.filter.fits(Row{
				Dir: project.Dir, Name: event.Label(), Rule: event.Rule, Identity: lo.CoalesceOrEmpty(event.Identity, identities[event.Rule]),
				Title: string(event.Type), Why: event.Reason,
			})
			if fits && (s.filter.Waiting || event.Type != model.EventReason) {
				events = append(events, projectEvent{Event: event, dir: project.Dir, project: project.Name})
			}
		}
	}
	slices.SortStableFunc(events, func(a, b projectEvent) int { return b.Time.Compare(a.Time) })
	return events
}

// eventsPage is kept until something changes: with a long history it takes too long for every key.
type eventsPage struct {
	filter Filter
	width  int
	body   body
}

type projectEvent struct {
	model.Event
	dir     string
	project string
}
