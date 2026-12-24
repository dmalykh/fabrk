package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/mask"
)

const (
	maxEvents = 10_000    // per project
	tailLimit = 64 * 1024 // bytes of each output of a run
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
	Err    error // it cannot be read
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
	var group sync.WaitGroup
	for index, dir := range dirs {
		project, err := m.project(dir)
		if err != nil {
			view.Projects[index] = ProjectView{Dir: dir, Name: nameOf(dir), Err: err}
			continue
		}
		group.Go(func() { view.Projects[index] = project.look(ctx) }) // reading secrets can take seconds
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

func (w *watched) look(ctx context.Context) ProjectView {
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
	w.cleanReport(&status.Report)
	view.Status, view.Events = status, w.events
	return view
}

// learnSecrets reads the configuration only when it changed, because a variable can run a command.
func (w *watched) learnSecrets(ctx context.Context, report model.Report) {
	version := "config " + report.ConfigLoaded.String() + report.ConfigError
	if w.version == version {
		return
	}
	project, _ := w.app.loader.Load(ctx, w.app.Dir()) // with a mistake it still has the secrets that could be read
	if ctx.Err() != nil {
		return
	}
	w.version = version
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
	if report.Titles == nil {
		report.Titles = map[string]string{}
	}
	for index := range report.Active {
		run := &report.Active[index]
		if _, known := report.Titles[run.ItemID]; !known {
			report.Titles[run.ItemID] = model.Item{Raw: run.Item}.Title() // the item can have left its source
		}
		run.ItemName, run.Key, run.Item = w.line(run.Label()), w.line(run.Key), json.RawMessage(nil)
		run.Command, run.Stop, run.Workdir = w.line(run.Command), w.line(run.Stop), w.line(run.Workdir)
	}
	for id, title := range report.Titles {
		report.Titles[id] = w.line(title)
	}
	for index := range report.Verdicts {
		verdict := &report.Verdicts[index]
		verdict.Name, verdict.Key, verdict.Why = w.line(verdict.Label()), w.line(verdict.Key), w.line(verdict.Why)
		for part, text := range verdict.Missing {
			verdict.Missing[part] = w.line(text)
		}
	}
	for index := range report.Sources {
		report.Sources[index].Error = w.line(report.Sources[index].Error)
	}
	report.ConfigError = w.line(report.ConfigError)
}

// line makes a text safe to show in one line. A secret can appear only after the escape codes are gone, so it is hidden twice.
func (w *watched) line(text string) string { return w.hidden.Hide(Clean(w.hidden.Hide(text))) }

// Tail returns the end of what a run printed, or of its result.
func (m *Monitor) Tail(ctx context.Context, dir, runID string) (string, error) {
	m.mu.Lock()
	project, err := m.project(dir)
	if err == nil && project.version == "" {
		project.learnSecrets(ctx, model.Report{})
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
		text.WriteString(project.hidden.Hide(CleanLines(shown)))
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
