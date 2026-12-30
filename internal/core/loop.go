package core

import (
	"context"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// Loop polls the triggers and carries out the decisions of the Engine.
type Loop interface {
	// Run returns nil when ctx ends. Running commands go on.
	Run(ctx context.Context, cfg model.Config, reloads <-chan model.Reload) error
	// Trouble says why the loop cannot use its own files now, or nothing. Any goroutine may ask.
	Trouble() string
	// Plan polls once and starts nothing.
	Plan(ctx context.Context, cfg model.Config) ([]model.Verdict, error)
	// MarkDone polls once and marks items as done, see model.ActDone. Nothing else may work on the project at the same time.
	MarkDone(ctx context.Context, cfg model.Config, request model.Request) ([]model.Verdict, error)
}
