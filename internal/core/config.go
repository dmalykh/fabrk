// Package core has the contracts of fabrk: every interface and every shared error.
package core

import (
	"context"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// ConfigLoader reads the configuration of a project directory.
type ConfigLoader interface {
	Load(ctx context.Context, dir string) (model.Config, error)
}

// ConfigWatcher sends one signal per change of the configuration files.
type ConfigWatcher interface {
	// Watch closes the channel when ctx ends.
	Watch(ctx context.Context, dir string) (<-chan struct{}, error)
}
