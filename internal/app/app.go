// Package app creates the services and connects them.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	channelcommand "github.com/dmalykh/fabrk/internal/services/channel/command"
	"github.com/dmalykh/fabrk/internal/services/config/hcl"
	"github.com/dmalykh/fabrk/internal/services/config/watch"
	"github.com/dmalykh/fabrk/internal/services/engine"
	"github.com/dmalykh/fabrk/internal/services/loop"
	registryfile "github.com/dmalykh/fabrk/internal/services/registry/file"
	"github.com/dmalykh/fabrk/internal/services/runner/process"
	statefile "github.com/dmalykh/fabrk/internal/services/state/file"
	"github.com/dmalykh/fabrk/internal/services/trigger/command"
	"github.com/dmalykh/fabrk/pkg/flock"
	"github.com/dmalykh/fabrk/pkg/mask"
	"github.com/dmalykh/fabrk/pkg/procs"
)

const (
	dataDir  = ".fabrk"
	lockFile = "run.lock"

	serviceLockFile = "service.lock" // another name, because the home folder can be a project too

	lockTries = 10
	lockPause = 20 * time.Millisecond
)

// Config has the settings of one project.
type Config struct {
	Dir     string // absolute, symlinks resolved
	Home    string
	Exe     string // the fabrk binary
	Environ []string
	Out     io.Writer // for the log
}

// App is one project directory with its services.
type App struct {
	cfg     Config
	project model.Config
	out     *mask.Writer
	logger  *slog.Logger
	loader  core.ConfigLoader
	watcher core.ConfigWatcher
	runner  core.Runner
	state   core.StateStore
	tasks   core.Tasks
	loop    core.Loop
}

// New creates the services. It does not read the configuration.
func New(cfg Config) (*App, error) {
	if !filepath.IsAbs(cfg.Dir) {
		return nil, fmt.Errorf("%s is not an absolute path", cfg.Dir)
	}
	out := mask.NewWriter(cfg.Out)
	logger := slog.New(newLineHandler(out)).With("project", nameOf(cfg.Dir))
	runner := process.New(logger, process.Config{
		RunsDir:  filepath.Join(cfg.Dir, dataDir, "runs"),
		LocksDir: filepath.Join(cfg.Home, dataDir, "locks"),
		Exe:      cfg.Exe,
		Environ:  cfg.Environ,
	})
	state := statefile.New(logger, statefile.Config{Dir: filepath.Join(cfg.Dir, dataDir)})
	drivers, talking := Drivers(logger, cfg.Environ), ChannelDrivers(logger, cfg.Environ)
	return &App{
		cfg:     cfg,
		out:     out,
		logger:  logger,
		loader:  hcl.New(logger, drivers, talking, hcl.Config{Environ: cfg.Environ}),
		watcher: watch.New(logger, watch.Config{}),
		runner:  runner,
		state:   state,
		tasks:   newManual(logger),
		loop: loop.New(logger, triggers{command: command.New(logger, command.Config{Environ: cfg.Environ}), drivers: drivers}, runner, state, engine.New(),
			channels{command: channelcommand.New(logger, channelcommand.Config{Environ: cfg.Environ}), drivers: talking},
			loop.Config{}),
	}, nil
}

// NewRegistry returns the list of added directories.
func NewRegistry(logger *slog.Logger, home string) core.Registry {
	return registryfile.New(logger, registryfile.Config{Path: filepath.Join(home, dataDir, "dirs.json")})
}

// Wrap is the body of the hidden command `fabrk wrap`.
func Wrap(runDir string) int { return process.Wrap(runDir) }

// Dir returns the project directory.
func (a *App) Dir() string { return a.cfg.Dir }

// Name is the name of the project for people.
func (a *App) Name() string { return nameOf(a.cfg.Dir) }

// nameOf uses the parent of a folder called .fabrk, or all such projects would have the same name.
func nameOf(dir string) string {
	if parent := filepath.Dir(dir); filepath.Base(dir) == dataDir && parent != filepath.Dir(parent) {
		return filepath.Base(parent)
	}
	return filepath.Base(dir)
}

// Project returns the loaded configuration.
func (a *App) Project() model.Config { return a.project }

// Out hides the secrets of the project.
func (a *App) Out(out io.Writer) io.Writer {
	writer := mask.NewWriter(out)
	writer.Add(a.project.Secrets)
	return writer
}

// Load reads the configuration.
func (a *App) Load(ctx context.Context) error {
	project, err := a.loader.Load(ctx, a.cfg.Dir)
	a.out.Add(project.Secrets)
	if err != nil {
		return err
	}
	a.project = project
	return nil
}

// Lock makes sure that only one fabrk works on the project.
func (a *App) Lock() (release func(), err error) {
	lock, err := lockIn(a.cfg.Dir, lockFile)
	if err != nil {
		return nil, err
	}
	return func() { _ = lock.Close() }, nil
}

// LockService makes sure that only one fabrk works on the added directories, and writes down which process it is.
func LockService(home string) (release func(), err error) {
	lock, err := lockIn(home, serviceLockFile)
	if err != nil {
		return nil, err
	}
	err = lock.Truncate(0)
	if err == nil {
		_, err = lock.WriteAt([]byte(procs.Describe(os.Getpid())), 0)
	}
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", lock.Name(), errors.Join(err, lock.Close()))
	}
	return func() { _ = lock.Close() }, nil
}

func lockIn(parent, name string) (*os.File, error) {
	dir := filepath.Join(parent, dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("lock %s: %w", dir, err)
	}
	// Who only looks if the lock is taken has it for a moment, so one refusal means nothing.
	for range lockTries {
		lock, ok, err := flock.Try(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("lock %s: %w", dir, err)
		}
		if ok {
			return lock, nil
		}
		time.Sleep(lockPause)
	}
	return nil, core.ErrAlreadyRunning
}

// Run works until ctx ends. The caller has the lock.
func (a *App) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Watching starts before reading, so no change is missed in between.
	changes, err := a.watcher.Watch(ctx, a.cfg.Dir)
	if err != nil {
		return err
	}
	if err := a.Load(ctx); err != nil {
		return err
	}
	reloads := make(chan model.Reload)
	go a.reload(ctx, changes, reloads)
	return a.loop.Run(ctx, a.project, reloads)
}

func (a *App) reload(ctx context.Context, changes <-chan struct{}, reloads chan<- model.Reload) {
	for range changes {
		project, err := a.loader.Load(ctx, a.cfg.Dir)
		a.out.Add(project.Secrets)
		select {
		case reloads <- model.Reload{Config: project, Err: err}:
		case <-ctx.Done():
			return
		}
	}
}

// Trouble says why the running loop cannot use its own files now, or nothing.
func (a *App) Trouble() string { return a.loop.Trouble() }

// Plan says what would start now.
func (a *App) Plan(ctx context.Context) ([]model.Verdict, error) { return a.loop.Plan(ctx, a.project) }

// Status is the last picture of the loop. Running says if fabrk works on the project now.
type Status struct {
	Report  model.Report
	Running bool
}

func (a *App) Status(ctx context.Context) (Status, error) {
	report, err := a.state.LoadReport(ctx)
	if err != nil {
		return Status{}, err
	}
	running, err := flock.Held(filepath.Join(a.cfg.Dir, dataDir, lockFile))
	return Status{Report: report, Running: running}, err
}

// Running counts the commands that still run.
func (a *App) Running(ctx context.Context) (int, error) {
	runs, err := a.runner.List(ctx)
	if err != nil {
		return 0, err
	}
	var problems []error
	count := lo.CountBy(runs, func(run model.Run) bool {
		status, err := a.runner.Status(ctx, run)
		problems = append(problems, err)
		return status.State == model.RunRunning
	})
	return count, errors.Join(problems...)
}

// Retry asks the loop to try a stuck item again. Without a running loop it counts at the next start.
func (a *App) Retry(ctx context.Context, rule, itemID string) error {
	return a.state.AddRequest(ctx, model.Request{Rule: rule, ItemID: itemID})
}

// Restart asks the loop to start an item now, whatever its conditions say.
func (a *App) Restart(ctx context.Context, rule, itemID string) error {
	return a.state.AddRequest(ctx, model.Request{Rule: rule, ItemID: itemID, Force: true})
}

// Do leaves a wish for the loop. Without a running loop it counts at the next start.
func (a *App) Do(ctx context.Context, request model.Request) error {
	return a.state.AddRequest(ctx, request)
}

// MarkDone marks items as done, see model.ActDone. When a loop works on the project it does it, and asked is true. The configuration must be loaded.
func (a *App) MarkDone(ctx context.Context, request model.Request) (marked []model.Verdict, asked bool, err error) {
	request.Act = model.ActDone
	release, err := a.Lock()
	if errors.Is(err, core.ErrAlreadyRunning) {
		return nil, true, a.Do(ctx, request)
	}
	if err != nil {
		return nil, false, err
	}
	defer release()
	marked, err = a.loop.MarkDone(ctx, a.project, request)
	return marked, false, err
}

// RunNow asks the loop to run a rule now.
func (a *App) RunNow(ctx context.Context, rule string) error {
	return a.state.AddRequest(ctx, model.Request{Rule: rule})
}

// Answer gives the loop an answer to an open question. Without a running loop it counts at the next start.
func (a *App) Answer(ctx context.Context, id, text string) error {
	if text = strings.TrimSpace(text); text == "" {
		return core.ErrEmptyAnswer
	}
	report, err := a.state.LoadReport(ctx)
	if err != nil {
		return err
	}
	if !lo.ContainsBy(report.Questions, func(question model.QuestionReport) bool { return question.ID == id }) {
		return core.ErrNoQuestion
	}
	return a.state.AddRequest(ctx, model.Request{Question: id, Answer: text})
}

// AddTask adds a task to a trigger with the driver manual, and asks the loop to look at once.
func (a *App) AddTask(ctx context.Context, trigger, title string) (id string, err error) {
	id, err = a.tasks.AddTask(ctx, model.Trigger{Name: trigger, Dir: a.cfg.Dir}, title)
	if err != nil {
		return "", err
	}
	if err := a.state.AddRequest(ctx, model.Request{Trigger: trigger}); err != nil {
		return id, fmt.Errorf("%s is added, but it is only seen at the next poll: %w", id, err)
	}
	return id, nil
}

// RemoveTask takes a task out of its trigger. Its command goes on when it runs.
func (a *App) RemoveTask(ctx context.Context, trigger, id string) error {
	if err := a.tasks.RemoveTask(ctx, model.Trigger{Name: trigger, Dir: a.cfg.Dir}, id); err != nil {
		return err
	}
	if err := a.state.AddRequest(ctx, model.Request{Trigger: trigger}); err != nil {
		return fmt.Errorf("%s is removed, but this is only seen at the next poll: %w", id, err)
	}
	return nil
}

// Warnings are things that are allowed but probably wrong.
func (a *App) Warnings(ctx context.Context) []string {
	var warnings []string
	for _, rule := range a.project.Rules {
		if rule.Workdir == nil {
			continue // it runs nothing
		}
		workdir, err := rule.Workdir.Render(model.Item{Raw: []byte("{}")}, model.NewRunID())
		if err != nil {
			continue // depends on the item
		}
		if info, err := os.Stat(workdir); err != nil || !info.IsDir() {
			warnings = append(warnings, fmt.Sprintf("rule %s: the workdir %s does not exist", rule.Name, workdir))
		}
	}
	for _, name := range []string{"secret.vars", dataDir + "/"} {
		if a.isInGit(ctx, name) {
			warnings = append(warnings, name+" is not ignored by git, add it to .gitignore")
		}
	}
	return warnings
}

// isInGit is true in a git repository that does not ignore the name.
func (a *App) isInGit(ctx context.Context, name string) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "check-ignore", "-q", name)
	cmd.Dir = a.cfg.Dir
	exit, ok := errors.AsType[*exec.ExitError](cmd.Run())
	return ok && exit.ExitCode() == 1 // 0: ignored, 128: no repository
}
