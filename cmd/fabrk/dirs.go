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

// parseDirs takes directories as they are and with --dir, in any order.
func parseDirs(name string, args []string) ([]string, error) {
	var dirs []string
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.Func("dir", "a project directory", func(dir string) error {
		dirs = append(dirs, dir)
		return nil
	})
	for {
		rest, err := parse(flags, args)
		if err != nil {
			return nil, err
		}
		if len(rest) == 0 {
			break
		}
		// flag stops at the first argument that is not a flag, but more flags can follow it.
		dirs, args = append(dirs, rest[0]), rest[1:]
	}
	if len(dirs) == 0 {
		return nil, noDirectoryError(name)
	}
	return dirs, nil
}
