package core

import (
	"context"
	"encoding/json"
	"time"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// Runner starts commands that go on when fabrk ends. It holds one lock per item, which the entries of one for_each share.
type Runner interface {
	// Start returns ErrLocked when another run has the item, and ErrItemTooLarge.
	Start(ctx context.Context, run model.Run, identity model.Identity) error
	Stop(ctx context.Context, run model.Run, identity model.Identity) error
	Status(ctx context.Context, run model.Run) (model.RunStatus, error)
	// Alive says if the command of a run still works. It only looks.
	Alive(ctx context.Context, run model.Run) (bool, error)
	List(ctx context.Context) ([]model.Run, error)
	// Tail returns at most limit bytes of each output, without empty ones: the result of a run that ended, or else
	// stdout and stderr. It returns ErrRunNotFound for an unknown run.
	Tail(ctx context.Context, runID string, limit int64) ([]model.Output, error)
	// Result returns what a run printed, as JSON: the output itself when it is JSON, or else a text.
	Result(ctx context.Context, runID string) (json.RawMessage, error)
	// Prune removes runs that ended before the given time and returns their ids.
	Prune(ctx context.Context, before time.Time) ([]string, error)
}
