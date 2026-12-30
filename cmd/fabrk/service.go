package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
)

const (
	registryPause = time.Second     // between two looks at the added directories
	retryPause    = 5 * time.Second // before a project with a problem is tried again
)

// service works on all added directories, and notices when one is added or removed.
type service struct {
	*program
	projects map[string]*serviceProject
	problem  string            // the last one with the list of directories
	saved    map[string]string // the problems of the projects that the screen can read
	unsaved  string            // why it cannot
}

type serviceProject struct {
	cancel  context.CancelFunc // nil while it does not run
	ended   chan error
	works   atomic.Bool
	problem string // the last one, shown once
	retry   time.Time
}

func (p *program) serve(ctx context.Context) error {
	release, err := app.LockService(p.home())
	if err != nil {
		return fmt.Errorf("the added directories: %w", err)
	}
	defer release()

	s := &service{program: p, projects: map[string]*serviceProject{}}
	ticker := time.NewTicker(registryPause)
	defer ticker.Stop()
	for {
		s.update(ctx)
		select {
		case <-ctx.Done():
			return s.end(context.WithoutCancel(ctx))
		case <-ticker.C:
		}
	}
}

func (s *service) update(ctx context.Context) {
	dirs, err := app.NewRegistry(s.logger(), s.home()).List(ctx)
	switch {
	case err != nil:
		s.report(&s.problem, err.Error()+"; the directories stay as they were")
		return
	case len(dirs) == 0:
		s.report(&s.problem, errNothingAdded.Error())
	default:
		s.problem = ""
	}
	for dir, project := range s.projects {
		if !slices.Contains(dirs, dir) {
			_ = project.stop()
			delete(s.projects, dir)
			s.say(dir + ": removed; its running commands go on")
		}
	}
	for _, dir := range dirs {
		if s.projects[dir] == nil {
			s.projects[dir] = &serviceProject{}
		}
		s.keepRunning(ctx, dir, s.projects[dir])
	}
	s.saveProblems()
}

func (s *service) saveProblems() {
	problems := map[string]string{}
	for dir, project := range s.projects {
		if project.problem != "" {
			problems[dir] = project.problem
		}
	}
	if s.saved != nil && maps.Equal(s.saved, problems) {
		return
	}
	if err := app.SaveProblems(s.home(), problems); err != nil {
		s.report(&s.unsaved, err.Error())
		return
	}
	s.saved = problems
}

// keepRunning starts a project, and starts it again after a problem.
func (s *service) keepRunning(ctx context.Context, dir string, project *serviceProject) {
	if project.cancel != nil {
		select {
		case err := <-project.ended:
			project.cancel()
			project.cancel = nil
			project.retry = time.Now().Add(retryPause)
			if err != nil && ctx.Err() == nil {
				if text := err.Error(); text != project.problem {
					project.problem = text
					s.say(dir + ": " + text)
				}
			}
		default:
			if project.works.Load() {
				project.problem = ""
			}
		}
		return
	}
	if ctx.Err() != nil || time.Now().Before(project.retry) {
		return
	}
	projectCtx, cancel := context.WithCancel(ctx)
	project.cancel, project.ended = cancel, make(chan error, 1)
	project.works.Store(false)
	go func() { project.ended <- s.runProject(projectCtx, dir, &project.works) }()
}

func (s *service) runProject(ctx context.Context, dir string, works *atomic.Bool) error {
	apps, err := s.open([]string{dir})
	if err != nil {
		return err
	}
	project := apps[0]
	if err := project.Load(ctx); err != nil {
		return err
	}
	release, err := project.Lock()
	if err != nil {
		return err
	}
	defer release()
	s.printStart(project)
	works.Store(true)
	return project.Run(ctx)
}

func (p *serviceProject) stop() error {
	if p.cancel == nil {
		return nil
	}
	p.cancel()
	err := <-p.ended
	p.cancel = nil
	return err
}

func (s *service) end(ctx context.Context) error {
	var problems []error
	var dirs []string
	for dir, project := range s.projects {
		if err := project.stop(); err != nil && !errors.Is(err, context.Canceled) {
			problems = append(problems, fmt.Errorf("%s: %w", dir, err))
		}
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	apps, err := s.open(dirs)
	s.printGoingOn(ctx, apps)
	return errors.Join(append(problems, err)...)
}

// report shows a problem once, until it changes.
func (s *service) report(last *string, problem string) {
	if *last != problem {
		*last = problem
		s.say(problem)
	}
}

func (p *program) printStart(project *app.App) {
	cfg := project.Project()
	fmt.Fprintf(project.Out(p.out), "%s: %s, %s\n", project.Dir(), count(len(cfg.Triggers), "trigger", "triggers"), count(len(lo.UniqBy(cfg.Rules, groupOf)), "rule", "rules"))
}

func (p *program) printGoingOn(ctx context.Context, apps []*app.App) {
	for _, project := range apps {
		if running, err := project.Running(ctx); err == nil && running > 0 {
			fmt.Fprintf(p.out, "%s: %s still running, the next start of fabrk takes over\n", project.Dir(), count(running, "command is", "commands are"))
		}
	}
}

func (s *service) say(text string) {
	_, _ = fmt.Fprintf(s.out, "%s  %s\n", time.Now().Format(time.TimeOnly), text)
}
