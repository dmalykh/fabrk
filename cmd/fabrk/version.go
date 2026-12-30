package main

import (
	"context"
	"flag"
	"fmt"
	"runtime/debug"

	"github.com/dmalykh/fabrk/internal/app"
)

// version is set by the linker for Homebrew. Without it Go knows the version of what it installed.
var version string

func builtVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return ""
}

func (p *program) showVersion(ctx context.Context, args []string) error {
	rest, err := parse(flag.NewFlagSet("version", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return fmt.Errorf("%w: version takes nothing more", errUsage)
	}
	fmt.Fprintln(p.out, "fabrk "+app.VersionName(p.version))
	newer, err := app.Newer(ctx, p.releases, p.version)
	switch {
	case err != nil: // the version itself is there, so this is no failure
		fmt.Fprintln(p.errOut, "cannot find out if there is a newer version:", app.Clean(err.Error()))
	case newer != "":
		fmt.Fprintf(p.out, "%s is available: %s\nAfter that: fabrk stop, then fabrk start\n", newer, app.UpgradeCommand(p.exe))
	}
	return nil
}
