package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"github.com/dmalykh/fabrk/internal/core"
)

func (p *program) output(ctx context.Context, args []string) error {
	given, err := parse(flag.NewFlagSet("output", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(given) != 1 {
		return fmt.Errorf("%w: output needs one run id", errUsage)
	}
	added, err := p.dirs(ctx, nil)
	if err != nil {
		return err
	}
	current, err := p.dirs(ctx, []string{"."})
	if err != nil {
		return err
	}
	apps, err := p.open(append(added, current...))
	if err != nil {
		return err
	}
	for _, project := range apps {
		text, err := project.Output(ctx, given[0])
		if errors.Is(err, core.ErrRunNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		_ = project.Load(ctx) // only to know its secrets
		_, err = project.Out(p.out).Write(text)
		return err
	}
	return fmt.Errorf("%s: %w", given[0], core.ErrRunNotFound)
}
