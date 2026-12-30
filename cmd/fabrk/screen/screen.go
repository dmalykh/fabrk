package screen

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core/model"
)

const (
	lookPause  = time.Second
	newerPause = time.Hour // between two questions for a newer version

	notRunning = "fabrk does not run, start it with s"
)

// Data is what the screen shows and what it can change.
type Data interface {
	Look(ctx context.Context) app.Overview
	Tail(ctx context.Context, dir, runID string) (string, error)
	Retry(ctx context.Context, dir, rule, itemID string) error
	Restart(ctx context.Context, dir, rule, itemID string) error
	Do(ctx context.Context, dir string, request model.Request) error
	RunNow(ctx context.Context, dir, rule string) error
	AddTask(ctx context.Context, dir, trigger, title string) (id string, err error)
	Answer(ctx context.Context, dir, id, text string) error
	Browse(ctx context.Context, link string) error
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Version() string
	// Newer returns the newest version, or nothing when this is the one.
	Newer(ctx context.Context) (string, error)
	UpgradeCommand() string
}

type page int

const (
	pageItems page = iota
	pageRules
	pageSources
	pageDirs
	pageEvents
	pageItem
	pageRule
	pageSource
	pageOutput
	pageHelp
)

// Screen is the state of the terminal.
type Screen struct {
	ctx  context.Context //nolint:containedctx // commands of Bubble Tea have no other way to get it
	data Data

	view   app.Overview
	at     time.Time      // of the view, zero before the first one
	all    []Row          // of the view; with a long history they take too long for every key
	known  map[string]Row // all of them by key
	seen   []Row          // by the rule of the filter, or all
	seenBy string         // this rule
	rules  []RuleRow
	feeds  []TriggerRow
	dirs   []ProjectRow
	width  int
	height int

	page     page
	previous []page // where back leads
	visited  []page // the lists that were asked for, for [ and ]
	visit    int    // the current one of them
	last     page   // the list before this one, for -
	actions  []action
	filter   Filter
	flat     bool // the items without the tree
	lists    map[page]*list
	item     itemRef
	output   output
	manual   viewport.Model
	rule     RuleRow    // on its page
	feed     TriggerRow // on its page
	about    viewport.Model
	changes  *eventsPage // nil when it has to be made again

	shown []string     // the lines of the last picture
	same  bool         // it can be shown again
	mouse tea.Position // the last one
	hand  bool         // the pointer is one

	prompt    textinput.Model        // it is open when it has the focus
	targets   []TriggerRow           // where the task in the prompt can go, the first one is chosen; empty when it asks for something else
	questions []model.QuestionReport // that the prompt can answer, the first one is chosen; empty too
	answering string                 // the directory of these
	remark    *remark                // that the prompt asks for, nil when it asks for something else
	question  *question              // y does it, any other key does not
	busy      bool                   // it starts or stops
	notice    string
	problem   bool // the notice is one
	asked     *asked
	newer     string // a version that a person can upgrade to
}

// question is one that has to be answered before something happens.
type question struct {
	text string
	yes  func() tea.Cmd
}

type itemRef struct{ dir, id string }

func New(ctx context.Context, data Data) *Screen {
	return &Screen{
		ctx: ctx, data: data, actions: newActions(), visited: []page{pageItems},
		lists:  map[page]*list{pageItems: newList(), pageRules: newList(), pageSources: newList(), pageDirs: newList(), pageEvents: newList(), pageItem: newList()},
		manual: newText(), about: newText(), prompt: newPrompt(),
	}
}

// Run shows the screen until a person leaves it.
func Run(ctx context.Context, data Data) error {
	screen := New(ctx, data)
	_, err := tea.NewProgram(screen, tea.WithContext(ctx)).Run()
	if screen.hand {
		_, _ = os.Stdout.WriteString(pointer(false))
	}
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
	tickMsg  struct{}
	newerMsg struct {
		version string
		err     error
	}
	askMsg    struct{} // it is time to ask for a newer version again
	outputMsg struct {
		runID string
		text  string
		err   error
	}
	// doneMsg is the answer to a key that changes something.
	doneMsg struct {
		notice string
		err    error
		served bool   // it was about the service
		asked  *asked // the service still has to answer
	}
)

func (s *Screen) Init() tea.Cmd { return tea.Batch(s.look, s.askNewer) }

func (s *Screen) askNewer() tea.Msg {
	version, err := s.data.Newer(s.ctx)
	return newerMsg{version: version, err: err}
}

func (s *Screen) look() tea.Msg { return lookMsg{view: s.data.Look(s.ctx), at: time.Now()} }

func (s *Screen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	s.same = false
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
	case lookMsg:
		s.view, s.at = msg.view, msg.at
		s.changes = nil
		s.all, s.dirs, s.rules = allRows(s.view, "", s.at), Projects(s.view, s.at), Rules(s.view, s.at)
		s.known = byKey(s.all)
		s.seen, s.seenBy, s.feeds = s.all, "", Triggers(s.view, s.at)
		s.takeAnswer()
		// The next look waits for the end of this one, so a slow disk never piles them up.
		return s, tea.Batch(tea.Tick(lookPause, func(time.Time) tea.Msg { return tickMsg{} }), s.readOutput())
	case tickMsg:
		return s, s.look
	case newerMsg:
		if msg.err == nil { // without a connection everything else still works
			s.newer = msg.version
		}
		return s, tea.Tick(newerPause, func(time.Time) tea.Msg { return askMsg{} })
	case askMsg:
		return s, s.askNewer
	case outputMsg:
		s.takeOutput(msg)
	case doneMsg:
		s.busy = s.busy && !msg.served
		s.notice, s.problem = msg.notice, msg.err != nil
		if msg.asked != nil && msg.err == nil {
			s.asked = msg.asked
		}
		if msg.err != nil {
			s.notice = app.Clean(msg.err.Error())
		}
	case tea.PasteMsg:
		if s.prompt.Focused() {
			s.write(tea.PasteMsg{Content: app.Clean(msg.Content)})
		}
	case tea.MouseMotionMsg:
		return s, s.hover(msg.X, msg.Y)
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft {
			return s, s.click(msg.X, msg.Y)
		}
	case tea.MouseWheelMsg:
		s.wheel(msg.Button)
	case tea.KeyPressMsg:
		return s, s.press(msg)
	}
	return s, nil
}

func (s *Screen) press(pressed tea.KeyPressMsg) tea.Cmd {
	if key.Matches(pressed, keyQuit) {
		return tea.Quit
	}
	s.notice, s.problem = "", false
	switch {
	case s.question != nil:
		asked := s.question
		s.question = nil
		if pressed.String() == "y" {
			return asked.yes()
		}
		return nil
	case s.prompt.Focused():
		return s.pressPrompt(pressed)
	}
	action, found := lo.Find(s.actions, func(action action) bool { return key.Matches(pressed, action.Binding) && action.on(s.page) })
	switch {
	case !found:
		s.move(pressed)
	case action.do == nil:
		s.pickProject(pressed.String())
	default:
		return action.do(s)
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
	return sorted(names)
}

func (s *Screen) move(pressed tea.KeyPressMsg) {
	size := s.layout()
	switch s.page {
	case pageOutput:
		s.showOutput(size)
		scroll(&s.output.text, pressed)
		s.output.stay = !s.output.text.AtBottom()
	case pageHelp:
		s.showHelp(size)
		scroll(&s.manual, pressed)
	case pageRule, pageSource:
		s.showAbout(size)
		scroll(&s.about, pressed)
	default:
		if rows := s.rows(); len(rows.keys) > 0 {
			s.lists[s.page].show(rows, size.width, size.height) // the rows can be newer than the last picture
			s.lists[s.page].press(rows, pressed)
		}
	}
}

// wheel is the same as the arrow keys. It never answers a question.
func (s *Screen) wheel(button tea.MouseButton) {
	if s.question != nil || s.prompt.Focused() {
		return
	}
	switch button {
	case tea.MouseWheelUp:
		s.move(tea.KeyPressMsg{Code: tea.KeyUp})
	case tea.MouseWheelDown:
		s.move(tea.KeyPressMsg{Code: tea.KeyDown})
	}
}

func scroll(text *viewport.Model, pressed tea.KeyPressMsg) {
	switch {
	case key.Matches(pressed, keyTop):
		text.GotoTop()
	case key.Matches(pressed, keyBottom):
		text.GotoBottom()
	default:
		*text, _ = text.Update(pressed)
	}
}

func newText() viewport.Model {
	text := viewport.New()
	text.KeyMap = textKeys()
	return text
}

// commandNames are the commands after a colon. Some have more names, as in k9s.
func commandNames() []string {
	return []string{"items", "rules", "triggers", "dirs", "events", "help", "quit"}
}

func newPrompt() textinput.Model {
	prompt := textinput.New()
	prompt.KeyMap.Paste.SetEnabled(false) // the terminal does it, and then the text can be cleaned
	prompt.SetSuggestions(commandNames())
	styles := prompt.Styles()
	styles.Cursor.Blink = false
	styles.Focused.Prompt, styles.Focused.Text, styles.Focused.Suggestion = accent, lipgloss.NewStyle(), faint
	prompt.SetStyles(styles)
	return prompt
}

// ask opens the prompt, with : for commands, / for a filter, or for a task or an answer.
func (s *Screen) ask(prefix, text string) {
	s.prompt.Prompt, s.targets, s.questions, s.remark = prefix, nil, nil, nil
	s.prompt.ShowSuggestions = prefix == ":"
	s.prompt.SetValue(text)
	s.prompt.CursorEnd()
	s.prompt.Focus()
}

func (s *Screen) pressPrompt(pressed tea.KeyPressMsg) tea.Cmd {
	if len(s.targets) > 0 {
		return s.pressTask(pressed)
	}
	if len(s.questions) > 0 {
		return s.pressAnswer(pressed)
	}
	if s.remark != nil {
		return s.pressNote(pressed)
	}
	command := s.prompt.Prompt == ":"
	switch name := pressed.String(); {
	case name == "esc":
		if !command {
			s.filter.Text = ""
		}
		s.prompt.Blur()
	case name == "enter":
		s.prompt.Blur()
		if command {
			return s.command(s.prompt.Value())
		}
	case name == "backspace" && s.prompt.Value() == "":
		s.prompt.Blur()
	default:
		s.write(pressed)
	}
	return nil
}

// write changes the prompt. The text filter works while it is written.
func (s *Screen) write(msg tea.Msg) {
	s.prompt, _ = s.prompt.Update(msg)
	if s.prompt.Prompt == "/" {
		s.filter.Text = s.prompt.Value()
	}
}

func (s *Screen) command(text string) tea.Cmd {
	switch strings.TrimSpace(text) {
	case "":
	case "items":
		s.goTo(pageItems)
	case "rules":
		s.goTo(pageRules)
	case "triggers":
		s.goTo(pageSources)
	case "dirs":
		s.goTo(pageDirs)
	case "events":
		s.goTo(pageEvents)
	case "help":
		s.help()
	case "q", "q!", "quit", "exit":
		return tea.Quit
	default:
		s.notice, s.problem = "unknown: "+text+", there is: "+strings.Join(commandNames(), ", "), true
	}
	return nil
}

// goTo shows one of the lists.
func (s *Screen) goTo(page page) {
	if current := s.visited[s.visit]; current != page {
		s.last = current
		s.visited = append(s.visited[:s.visit+1], page)
		s.visit++
	}
	s.page, s.previous = page, nil
}

// walk goes through the lists that were asked for.
func (s *Screen) walk(step int) {
	if to := s.visit + step; to >= 0 && to < len(s.visited) {
		s.last, s.visit = s.visited[s.visit], to
		s.page, s.previous = s.visited[to], nil
	}
}

// open shows a page that esc leaves again.
func (s *Screen) open(page page) {
	if s.page != page {
		s.previous = append(s.previous, s.page)
		s.page = page
	}
}

func (s *Screen) help() {
	if s.page == pageHelp {
		s.back()
		return
	}
	s.manual.GotoTop()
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
	s.goTo(pageItems)
}

func (s *Screen) enter() tea.Cmd {
	rows, size := s.rows(), s.layout()
	if len(rows.keys) == 0 {
		return nil
	}
	list := s.lists[s.page]
	list.show(rows, size.width, size.height)
	return rows.enter(list.table.Cursor())
}

func (s *Screen) pressService() tea.Cmd {
	switch {
	case s.busy || s.at.IsZero():
		return nil
	case s.view.Running:
		s.question = &question{text: "Stop the service? Running commands go on. y/n", yes: func() tea.Cmd {
			return s.serve("stopping…", "fabrk stopped; running commands go on", s.data.Stop)
		}}
		return nil
	default:
		return s.serve("starting…", "fabrk started", s.data.Start)
	}
}

func (s *Screen) serve(during, after string, change func(context.Context) error) tea.Cmd {
	s.busy, s.notice = true, during
	return func() tea.Msg { return doneMsg{notice: after, err: change(s.ctx), served: true} }
}

func (s *Screen) pressRestart() tea.Cmd {
	row, found := s.current()
	if !found {
		return nil
	}
	wish := restartOf(row, s.project(row.Dir).Report.Verdicts)
	switch {
	case wish.refusal != "":
		s.notice, s.problem = wish.refusal, true
		return nil
	case wish.force && !s.view.Running: // it would start at a moment that nobody expects
		s.notice, s.problem = notRunning, true
		return nil
	case wish.question != "":
		s.question = &question{text: wish.question, yes: func() tea.Cmd { return s.restart(row, wish, "") }}
		return nil
	default:
		return s.restart(row, wish, "")
	}
}

func (s *Screen) restart(row Row, wish restart, note string) tea.Cmd {
	change, notice := s.data.Retry, row.Name+" will be tried again: "+strings.Join(wish.rules, ", ")
	if wish.force {
		change, notice = s.data.Restart, row.Name+" starts now: "+strings.Join(wish.rules, ", ")
	}
	if !s.view.Running {
		notice += ", when fabrk runs"
	}
	return func() tea.Msg {
		return doneMsg{notice: notice, err: errors.Join(lo.Map(wish.rules, func(rule string, _ int) error {
			if note != "" {
				return s.data.Do(s.ctx, row.Dir, model.Request{Rule: rule, ItemID: row.ItemID, Force: wish.force, Note: note})
			}
			return change(s.ctx, row.Dir, rule, row.ItemID)
		})...)}
	}
}

// current is the item that a key is about.
func (s *Screen) current() (Row, bool) {
	switch s.page {
	case pageItems:
		shown, size, list := s.rows(), s.layout(), s.lists[pageItems]
		if len(shown.keys) == 0 {
			return Row{}, false
		}
		list.show(shown, size.width, size.height)
		if row, found := lo.Find(s.items(), func(row Row) bool { return row.key() == list.key }); found {
			return row, true
		}
		row, found := s.known[list.key] // the rule of the filter does not see it, only the items under it
		return row, found
	case pageItem, pageOutput:
		return lo.Find(s.all, func(row Row) bool { return row.Dir == s.item.dir && row.ItemID == s.item.id })
	default:
		return Row{}, false
	}
}

// items returns all of them, as the rule of the filter sees them.
func (s *Screen) items() []Row {
	if s.seenBy != s.filter.Rule {
		s.seen, s.seenBy = allRows(s.view, s.filter.Rule, s.at), s.filter.Rule
	}
	return s.seen
}

func (s *Screen) project(dir string) app.ProjectView {
	project, _ := lo.Find(s.view.Projects, func(project app.ProjectView) bool { return project.Dir == dir })
	return project
}

// events returns the newest first. Changed reasons are only shown together with the waiting items.
func (s *Screen) events() []projectEvent {
	var events []projectEvent
	for _, project := range s.view.Projects {
		rules := lo.KeyBy(project.Report.Rules, func(rule model.RuleReport) string { return rule.Name })
		for _, event := range project.Events {
			fits := s.filter.fits(Row{
				Dir: project.Dir, Name: event.Label(), Rule: event.Rule, Identity: lo.CoalesceOrEmpty(event.Identity, rules[event.Rule].Identity), Trigger: rules[event.Rule].Trigger,
				Title: string(event.Type), Why: event.Reason, Type: project.Report.Types[event.Item],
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
	rows   *rows
}

type projectEvent struct {
	model.Event
	dir     string
	project string
}
