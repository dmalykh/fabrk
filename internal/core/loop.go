package core

import (
	"context"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// Loop polls the triggers and carries out the decisions of the Engine.
type Loop interface {
	// Run returns nil when ctx ends. Running commands go on.
	Run(ctx context.Context, cfg model.Config, reloads <-chan model.Reload) error
	// Plan polls once and starts nothing.
	Plan(ctx context.Context, cfg model.Config) ([]model.Verdict, error)
}
