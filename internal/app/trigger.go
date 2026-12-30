package app

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/internal/services/trigger/github"
	"github.com/dmalykh/fabrk/internal/services/trigger/linear"
	"github.com/dmalykh/fabrk/internal/services/trigger/manual"
)

// ManualDriver is the trigger of the tasks that a person adds.
const ManualDriver = "manual"

// Drivers has the triggers that need no command. A new one is a package under services/trigger and a line here.
func Drivers(logger *slog.Logger, environ []string) map[string]core.Driver {
	return map[string]core.Driver{
		"github":     github.New(logger, github.Config{Environ: environ}),
		"linear":     linear.New(logger, linear.Config{Environ: environ}),
		ManualDriver: newManual(logger),
	}
}

func newManual(logger *slog.Logger) *manual.Trigger {
	return manual.New(logger, manual.Config{Folder: filepath.Join(dataDir, "tasks")})
}

// triggers gives each poll to the command or to the driver of the trigger.
type triggers struct {
	command core.Trigger
	drivers map[string]core.Driver
}

func (s triggers) Poll(ctx context.Context, src model.Trigger) ([]model.Item, error) {
	if src.Driver == "" {
		return s.command.Poll(ctx, src)
	}
	return s.drivers[src.Driver].Poll(ctx, src) // the configuration names only drivers that exist
}
