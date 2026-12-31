package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"github.com/dmalykh/fabrk/internal/app"
)

func (p *program) start(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("start", flag.ContinueOnError)
	foreground := flags.Bool("foreground", false, "stay in this terminal")
	rest, err := parse(flags, args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return fmt.Errorf("%w: start works on all added directories, add one with: fabrk add <dir>", errUsage)
	}
	if *foreground {
		err := p.serve(ctx)
		if errors.Is(err, errReplaced) && ctx.Err() == nil {
			return app.BecomeNew(p.exe, p.environ)
		}
		return err
	}
	if err := app.StartService(ctx, p.exe, p.home(), p.environ); err != nil {
		return err
	}
	fmt.Fprintln(p.out, "fabrk started, its log is in "+app.ServiceLog(p.home()))
	if dirs, err := p.dirs(ctx, nil); err == nil && len(dirs) == 0 {
		fmt.Fprintln(p.out, errNothingAdded)
	}
	return nil
}

func (p *program) stop(ctx context.Context, args []string) error {
	rest, err := parse(flag.NewFlagSet("stop", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return fmt.Errorf("%w: stop takes nothing more", errUsage)
	}
	if err := app.StopService(ctx, p.home()); err != nil {
		return err
	}
	fmt.Fprintln(p.out, "fabrk stopped; running commands go on")
	return nil
}
