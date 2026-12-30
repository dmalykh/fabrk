package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/mask"
)

const (
	maxEvents = 10_000           // per project
	tailLimit = 64 * 1024        // bytes of each output of a run
	loadPause = 10 * time.Second // before a configuration with a problem is read again
)

// Overview is everything that fabrk knows about the added directories. Its texts are safe to show.
type Overview struct {
	Running  bool // the service works
	Projects []ProjectView
	Err      error // the list of directories cannot be read
}

// ProjectView is one added directory. The name of every item is set, so nobody has to show an ItemID, which stays as it is.
type ProjectView struct {
	Dir    string
	Name   string
	Status // the last picture of the loop
	Events []model.Event
	// Ended has the runs of the report that ended after the service did.
	Ended   map[string]bool
	Problem string // why the service cannot work on it, or could not
	Err     error  // its files cannot be read
}

// Monitor reads the files of all added directories. It needs no running service.
type Monitor struct {
	cfg    Config // without Dir
	logger *slog.Logger

	mu       sync.Mutex
	projects map[string]*watched
}

// watched is what the monitor remembers of a project between two looks.
type watched struct {
	app     *App
	hidden  *mask.Writer
	version string // of the configuration that the secrets are from
	known   bool   // all secrets were read at least once
	problem error  // of the last try
	tried   string // the version of the last try
	retry   time.Time
	events  []model.Event
	offset  int64 // of the history
}

func NewMonitor(cfg Config) *Monitor {
	cfg.Out = io.Discard
	return &Monitor{cfg: cfg, logger: slog.New(slog.DiscardHandler), projects: map[string]*watched{}}
}

// Look reads what changed since the last look.
func (m *Monitor) Look(ctx context.Context) Overview {
	m.mu.Lock()
	defer m.mu.Unlock()
	running, err := ServiceRunning(m.cfg.Home)
	if err != nil {
		return Overview{Err: err}
	}
	dirs, err := NewRegistry(m.logger, m.cfg.Home).List(ctx)
	if err != nil {
		return Overview{Running: running, Err: err}
	}
	view := Overview{Running: running, Projects: make([]ProjectView, len(dirs))}
	problems := map[string]string{}
	if running {
		problems = loadProblems(m.cfg.Home)
	}
	var group sync.WaitGroup
	for index, dir := range dirs {
		project, err := m.project(dir)
		if err != nil {
			view.Projects[index] = ProjectView{Dir: dir, Name: nameOf(dir), Err: err}
			continue
		}
		group.Go(func() { view.Projects[index] = project.look(ctx, problems[dir]) }) // reading secrets can take seconds
	}
	group.Wait()
	m.projects = lo.PickByKeys(m.projects, dirs)
	return view
}

func (m *Monitor) project(dir string) (*watched, error) {
	if known, ok := m.projects[dir]; ok {
		return known, nil
	}
	cfg := m.cfg
	cfg.Dir = dir
	app, err := New(cfg)
	if err != nil {
		return nil, err
	}
	m.projects[dir] = &watched{app: app, hidden: mask.NewWriter(io.Discard)}
	return m.projects[dir], nil
}

func (w *watched) look(ctx context.Context, problem string) ProjectView {
	view := ProjectView{Dir: w.app.Dir(), Name: w.app.Name()}
	status, err := w.app.Status(ctx)
	w.learnSecrets(ctx, status.Report)
	if err == nil {
		err = w.readEvents(ctx)
	}
	if err != nil {
		view.Err = fmt.Errorf("%s", w.line(err.Error()))
		return view
	}
	view.Ended = w.ended(ctx, status)
	w.cleanReport(&status.Report)
	view.Status, view.Events = status, w.events
	if problem == "" && !status.Running && w.problem != nil {
		problem = w.problem.Error()
	}
	view.Problem = w.line(problem)
	return view
}

// ended looks at the runs themselves when no service does it.
func (w *watched) ended(ctx context.Context, status Status) map[string]bool {
	ended := map[string]bool{}
	if status.Running {
		return ended
	}
	for _, run := range status.Report.Active {
		if alive, err := w.app.runner.Alive(ctx, run); err == nil && !alive {
			ended[run.ID] = true
		}
	}
	return ended
}

// learnSecrets reads the configuration only when it changed, because a variable can run a command.
func (w *watched) learnSecrets(ctx context.Context, report model.Report) {
	version := "config " + report.ConfigLoaded.String() + report.ConfigError
	if w.version == version || w.tried == version && time.Now().Before(w.retry) {
		return
	}
	project, err := w.app.loader.Load(ctx, w.app.Dir())
	if ctx.Err() != nil {
		return
	}
	w.problem, w.tried, w.retry = err, version, time.Now().Add(loadPause)
	if err == nil {
		w.version, w.known = version, true
	}
	w.hidden.Add(project.Secrets)
	w.events, w.offset = nil, 0 // the older ones may have a new secret
}

func (w *watched) readEvents(ctx context.Context) error {
	events, next, err := w.app.state.History(ctx, w.offset)
	if err != nil {
		return err
	}
	if next < w.offset {
		w.events = nil // a new file
	}
	w.offset = next
	for _, event := range events {
		event.Name = w.line(event.Label())
		event.Key, event.Reason = w.line(event.Key), w.line(event.Reason)
		w.events = append(w.events, event)
	}
	w.events = w.events[max(0, len(w.events)-maxEvents):]
	return nil
}

func (w *watched) cleanReport(report *model.Report) {
	report.Titles, report.Types = lo.Assign(report.Titles), lo.Assign(report.Types)
	report.Links = lo.Assign(report.Links)
	for _, verdict := range report.Verdicts {
		if link := (model.Item{ID: verdict.ItemID}).Link(); link != "" && report.Links[verdict.ItemID] == "" {
			report.Links[verdict.ItemID] = link // an older service did not write it
		}
	}
	for index := range report.Active {
		run := &report.Active[index]
		if _, known := report.Titles[run.ItemID]; !known {
			report.Titles[run.ItemID] = model.Item{Raw: run.Item}.Title() // the item can have left its trigger
		}
		if _, known := report.Links[run.ItemID]; !known {
			report.Links[run.ItemID] = model.Item{ID: run.ItemID, Raw: run.Item}.Link()
		}
		if _, known := report.Types[run.ItemID]; !known {
			report.Types[run.ItemID] = run.ItemType
		}
		run.ItemType = w.line(run.ItemType)
		run.ItemName, run.Key, run.Item = w.line(run.Label()), w.line(run.Key), json.RawMessage(nil)
		run.Command, run.Stop, run.Workdir = w.line(run.Command), w.line(run.Stop), w.line(run.Workdir)
	}
	for id, title := range report.Titles {
		report.Titles[id] = w.line(title)
	}
	for id, text := range report.Progress {
		report.Progress[id] = w.line(text)
	}
	for id, link := range report.Links {
		report.Links[id] = w.line(link)
	}
	for id, kind := range report.Types {
		report.Types[id] = w.line(kind)
	}
	for index := range report.Rules {
		text := &report.Rules[index].Text
		for _, parts := range [][]string{text.When, text.DoneWhen} {
			for part := range parts {
				parts[part] = w.line(parts[part])
			}
		}
		text.Each = w.line(text.Each)
		text.Key, text.Workdir, text.Run, text.Stop = w.line(text.Key), w.line(text.Workdir), w.lines(text.Run), w.lines(text.Stop)
		text.MaxRunsKey = w.line(text.MaxRunsKey)
		text.Question = w.lines(text.Question)
	}
	for index := range report.Verdicts {
		verdict := &report.Verdicts[index]
		verdict.Name, verdict.Key, verdict.Why = w.line(verdict.Label()), w.line(verdict.Key), w.line(verdict.Why)
		for part, text := range verdict.Missing {
			verdict.Missing[part] = w.line(text)
		}
	}
	for index := range report.Questions {
		question := &report.Questions[index]
		question.Name = w.line((model.Item{ID: question.ItemID, Name: question.Name}).Label())
		question.Text, question.Problem = w.lines(question.Text), w.line(question.Problem)
	}
	for index := range report.Skipped {
		skipped := &report.Skipped[index]
		skipped.Name = w.line((model.Item{ID: skipped.ItemID, Name: skipped.Name}).Label())
	}
	for index := range report.Triggers {
		trigger := &report.Triggers[index]
		trigger.Error = w.line(trigger.Error)
		for setting := range trigger.Text {
			trigger.Text[setting].Text = w.lines(trigger.Text[setting].Text)
		}
	}
	report.ConfigError = w.line(report.ConfigError)
}

// line makes a text safe to show in one line. A secret can appear only after the escape codes are gone, so it is hidden twice.
func (w *watched) line(text string) string { return w.hidden.Hide(Clean(w.hidden.Hide(text))) }

// lines is the same for a text that keeps its lines.
func (w *watched) lines(text string) string { return w.hidden.Hide(CleanLines(w.hidden.Hide(text))) }

// Tail returns the end of what a run printed, or of its result.
func (m *Monitor) Tail(ctx context.Context, dir, runID string) (string, error) {
	m.mu.Lock()
	project, err := m.project(dir)
	if err == nil && project.tried == "" {
		project.learnSecrets(ctx, model.Report{})
	}
	if err == nil && !project.known {
		err = fmt.Errorf("the output stays hidden, because fabrk cannot find out which texts are secret: %w", project.problem)
	}
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	outputs, err := project.app.runner.Tail(ctx, runID, tailLimit)
	if err != nil {
		return "", err
	}
	var text strings.Builder
	for _, output := range outputs {
		shown := project.hidden.Hide(output.Text)
		if output.Cut {
			// The first line can start inside of a secret, and then it was not found.
			shown = shown[min(len(shown), project.hidden.Longest()):]
			if _, rest, found := strings.Cut(shown, "\n"); found {
				shown = rest
			}
		}
		if text.Len() > 0 {
			fmt.Fprintf(&text, "\n--- %s ---\n", output.Name)
		}
		text.WriteString(project.hidden.HideEnd(project.hidden.Hide(CleanLines(shown))))
	}
	return text.String(), nil
}

// Retry asks for another try of a stuck item.
func (m *Monitor) Retry(ctx context.Context, dir, rule, itemID string) error {
	m.mu.Lock()
	project, err := m.project(dir)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return project.app.Retry(ctx, rule, itemID)
}

// Do leaves a wish for the loop of a project.
func (m *Monitor) Do(ctx context.Context, dir string, request model.Request) error {
	m.mu.Lock()
	project, err := m.project(dir)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return project.app.Do(ctx, request)
}

// Restart asks for an item to start now, whatever its conditions say.
func (m *Monitor) Restart(ctx context.Context, dir, rule, itemID string) error {
	m.mu.Lock()
	project, err := m.project(dir)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return project.app.Restart(ctx, rule, itemID)
}

// Answer answers an open question.
func (m *Monitor) Answer(ctx context.Context, dir, id, text string) error {
	m.mu.Lock()
	project, err := m.project(dir)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return project.app.Answer(ctx, id, text)
}

// AddTask adds a task to a trigger with the driver manual.
func (m *Monitor) AddTask(ctx context.Context, dir, trigger, title string) (id string, err error) {
	m.mu.Lock()
	project, err := m.project(dir)
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	return project.app.AddTask(ctx, trigger, title)
}

// RunNow asks for a rule to run now.
func (m *Monitor) RunNow(ctx context.Context, dir, rule string) error {
	m.mu.Lock()
	project, err := m.project(dir)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return project.app.RunNow(ctx, rule)
}
