package core

import (
	"context"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// StateStore keeps what fabrk has to remember, its history and its last report.
type StateStore interface {
	// Load returns ErrStateDamaged when the saved state cannot be read.
	Load(ctx context.Context) (model.State, error)
	Save(ctx context.Context, state model.State) error
	Append(ctx context.Context, event model.Event) error
	// History returns the events after offset, and the offset for the next call. It is smaller than before when the
	// history began anew. With offset 0 a long history starts near its end.
	History(ctx context.Context, offset int64) (events []model.Event, next int64, err error)
	SaveReport(ctx context.Context, report model.Report) error
	// LoadReport returns an empty report when there is none.
	LoadReport(ctx context.Context) (model.Report, error)
	// AddRequest leaves a wish for the loop, also while it does not run.
	AddRequest(ctx context.Context, request model.Request) error
	// TakeRequests returns the wishes in the order they were added, and forgets them.
	TakeRequests(ctx context.Context) ([]model.Request, error)
}
