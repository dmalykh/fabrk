package app

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/internal/services/source/github"
	"github.com/dmalykh/fabrk/internal/services/source/linear"
	"github.com/dmalykh/fabrk/internal/services/source/manual"
)

// ManualDriver is the source of the tasks that a person adds.
const ManualDriver = "manual"

// Drivers has the sources that need no command. A new one is a package under services/source and a line here.
func Drivers(logger *slog.Logger, environ []string) map[string]core.Driver {
	return map[string]core.Driver{
		"github":     github.New(logger, github.Config{Environ: environ}),
		"linear":     linear.New(logger, linear.Config{Environ: environ}),
		ManualDriver: newManual(logger),
	}
}

func newManual(logger *slog.Logger) *manual.Source {
	return manual.New(logger, manual.Config{Folder: filepath.Join(dataDir, "tasks")})
}

// sources gives each poll to the command or to the driver of the source.
type sources struct {
	command core.Source
	drivers map[string]core.Driver
}

func (s sources) Poll(ctx context.Context, src model.Source) ([]model.Item, error) {
	if src.Driver == "" {
		return s.command.Poll(ctx, src)
	}
	return s.drivers[src.Driver].Poll(ctx, src) // the configuration names only drivers that exist
}
