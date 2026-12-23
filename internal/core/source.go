package core

import (
	"context"
	"encoding/json"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// Source gets the current items of a source.
type Source interface {
	Poll(ctx context.Context, src model.Source) ([]model.Item, error)
}

// Driver is a source that needs no command. The rest of fabrk does not know what is behind it.
type Driver interface {
	Source
	// Check finds mistakes in the settings, before anything starts.
	Check(settings json.RawMessage) error
}
