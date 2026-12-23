package core

import (
	"context"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// Source gets the current items of a source.
type Source interface {
	Poll(ctx context.Context, src model.Source) ([]model.Item, error)
}
