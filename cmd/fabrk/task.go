package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/samber/lo"

	"github.com/dmalykh/fabrk/internal/app"
	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// target is a trigger that takes tasks.
type target struct {
	project *app.App
	trigger string
}

func (t target) String() string { return t.project.Name() + "/" + t.trigger }

// task adds a task, or removes one.
func (p *program) task(ctx context.Context, args []string) error {
	var dirs []string
	trigger := ""
	flags := flag.NewFlagSet("task", flag.ContinueOnError)
	flags.Func("dir", "the project directory", func(dir string) error {
		dirs = append(dirs, dir)
		return nil
	})
	flags.StringVar(&trigger, "trigger", "", "the name of the trigger")
	words, err := parseMixed(flags, args)
	if err != nil {
		return err
	}
	remove := len(words) == 2 && words[0] == "remove"
	switch {
	case len(words) == 0, len(words) == 1 && words[0] == "remove":
		return fmt.Errorf(`%w: write what to do, for example: fabrk task "Fix the login"`, errUsage)
	case len(words) > 1 && !remove:
		return fmt.Errorf(`%w: put the task in quotes, for example: fabrk task "Fix the login"`, errUsage)
	}
	targets, err := p.targets(ctx, dirs, trigger)
	if err != nil {
		return err
	}
	if remove {
		return p.removeTask(ctx, targets, words[1])
	}
	return p.addTask(ctx, targets, words[0])
}

// parseMixed takes flags also after other arguments. What follows -- is never a flag.
func parseMixed(flags *flag.FlagSet, args []string) ([]string, error) {
	args, plain, _ := lo.Cut(args, []string{"--"})
	var words []string
	for {
		rest, err := parse(flags, args)
		if err != nil {
			return nil, err
		}
		if len(rest) == 0 {
			return append(words, plain...), nil
		}
		words, args = append(words, rest[0]), rest[1:]
	}
}

// targets returns the triggers that take tasks. A project with a mistake does not stop the others.
func (p *program) targets(ctx context.Context, given []string, trigger string) ([]target, error) {
	dirs, err := p.dirs(ctx, given)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, errNothingAdded
	}
	projects, err := p.open(dirs)
	if err != nil {
		return nil, err
	}
	var problems []error
	var targets []target
	for _, project := range projects {
		if err := project.Load(ctx); err != nil {
			problems = append(problems, inDir(project, err))
			continue
		}
		for _, found := range project.Project().Triggers {
			if found.Driver == app.ManualDriver && (trigger == "" || trigger == found.Name) {
				targets = append(targets, target{project: project, trigger: found.Name})
			}
		}
	}
	if len(targets) == 0 {
		name := lo.Ternary(trigger == "", "", " "+trigger)
		return nil, errors.Join(append(problems, fmt.Errorf(`no trigger%s takes tasks, it needs driver = "manual"`, name))...)
	}
	return targets, nil
}

func (p *program) addTask(ctx context.Context, targets []target, title string) error {
	if len(targets) > 1 {
		names := lo.Map(targets, func(target target, _ int) string {
			return fmt.Sprintf("  --dir %s --trigger %s", target.project.Dir(), target.trigger)
		})
		return fmt.Errorf("%d triggers take tasks, say which one:\n%s", len(targets), strings.Join(names, "\n"))
	}
	to := targets[0]
	id, err := to.project.AddTask(ctx, to.trigger, title)
	if err != nil {
		return err
	}
	fmt.Fprintf(p.out, "%s added to %s\n", id, to)
	if !lo.ContainsBy(to.project.Project().Rules, func(rule model.Rule) bool { return rule.Trigger == to.trigger }) {
		fmt.Fprintln(p.out, "no rule uses this trigger, so nothing will start")
	}
	if running, err := app.ServiceRunning(p.home()); err == nil && !running {
		fmt.Fprintln(p.out, "fabrk does not run, start it with: fabrk start")
	}
	return nil
}

// removeTask looks for the id in all triggers, because no two tasks have the same.
func (p *program) removeTask(ctx context.Context, targets []target, id string) error {
	for _, from := range targets {
		err := from.project.RemoveTask(ctx, from.trigger, id)
		if errors.Is(err, core.ErrTaskNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(p.out, "%s removed from %s; its command goes on if it runs\n", id, from)
		return nil
	}
	return fmt.Errorf("%s: %w", app.Clean(id), core.ErrTaskNotFound)
}
