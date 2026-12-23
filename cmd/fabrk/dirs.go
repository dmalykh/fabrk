package main

import (
	"context"
	"flag"
	"fmt"

	"github.com/dmalykh/fabrk/internal/app"
)

func (p *program) add(ctx context.Context, args []string) error {
	dirs, err := parseDirs("add", args)
	if err != nil {
		return err
	}
	registry := app.NewRegistry(p.logger(), p.home())
	if err := registry.Add(ctx, dirs); err != nil {
		return err
	}
	return p.printDirs(ctx)
}

func (p *program) remove(ctx context.Context, args []string) error {
	dirs, err := parseDirs("remove", args)
	if err != nil {
		return err
	}
	registry := app.NewRegistry(p.logger(), p.home())
	if err := registry.Remove(ctx, dirs); err != nil {
		return err
	}
	return p.printDirs(ctx)
}

func (p *program) printDirs(ctx context.Context) error {
	dirs, err := app.NewRegistry(p.logger(), p.home()).List(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(p.out, "%s added:\n", count(len(dirs), "directory", "directories"))
	for _, dir := range dirs {
		fmt.Fprintln(p.out, "  "+dir)
	}
	return nil
}

func parseDirs(name string, args []string) ([]string, error) {
	var dirs []string
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.Func("dir", "a project directory", func(dir string) error {
		dirs = append(dirs, dir)
		return nil
	})
	rest, err := parse(flags, args)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 || len(rest) > 0 {
		return nil, fmt.Errorf("%w: %s needs --dir <dir>, one or more times", errUsage, name)
	}
	return dirs, nil
}
