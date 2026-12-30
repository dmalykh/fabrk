package main

import (
	"context"

	"github.com/dmalykh/fabrk/cmd/fabrk/screen"
	"github.com/dmalykh/fabrk/internal/app"
)

// monitor is what the screen shows and changes.
type monitor struct {
	*app.Monitor
	program *program
}

func (m monitor) Start(ctx context.Context) error {
	return app.StartService(ctx, m.program.exe, m.program.home(), m.program.environ)
}

func (m monitor) Stop(ctx context.Context) error { return app.StopService(ctx, m.program.home()) }

func (m monitor) Version() string { return app.VersionName(m.program.version) }

func (m monitor) Newer(ctx context.Context) (string, error) {
	return app.Newer(ctx, m.program.releases, m.program.version)
}

func (m monitor) UpgradeCommand() string { return app.UpgradeCommand(m.program.exe) }

// show opens the screen. Without a terminal nobody could see it, so the help is printed.
func (p *program) show(ctx context.Context) error {
	if !p.terminal {
		return p.help(ctx, nil)
	}
	return screen.Run(ctx, monitor{Monitor: app.NewMonitor(app.Config{Home: p.home(), Exe: p.exe, Environ: p.environ}), program: p})
}
