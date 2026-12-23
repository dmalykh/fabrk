package main

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/dmalykh/fabrk/internal/app"
)

// runLoop starts nothing when one of the directories has a problem.
func (p *program) runLoop(ctx context.Context, args []string) error {
	apps, err := p.apps(ctx, "run", args)
	if err != nil {
		return err
	}
	if err := load(ctx, apps); err != nil {
		return err
	}
	for _, project := range apps {
		release, err := project.Lock()
		if err != nil {
			return inDir(project, err)
		}
		defer release()
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var group sync.WaitGroup
	problems := make([]error, len(apps))
	for _, project := range apps {
		fmt.Fprintf(project.Out(p.out), "%s: %s, %s\n", project.Dir(), count(len(project.Project().Sources), "source", "sources"), count(len(project.Project().Rules), "rule", "rules"))
	}
	for index, project := range apps {
		group.Go(func() {
			defer cancel() // one problem ends all, so it is not overlooked
			problems[index] = inDir(project, project.Run(ctx))
		})
	}
	group.Wait()
	p.printGoingOn(context.WithoutCancel(ctx), apps)
	return errors.Join(problems...)
}

func (p *program) printGoingOn(ctx context.Context, apps []*app.App) {
	for _, project := range apps {
		if running, err := project.Running(ctx); err == nil && running > 0 {
			fmt.Fprintf(p.out, "%s: %s still running, the next fabrk run takes over\n", project.Dir(), count(running, "command is", "commands are"))
		}
	}
}

func count(number int, one, many string) string {
	if number == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", number, many)
}
