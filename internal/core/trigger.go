package core

import (
	"context"
	"encoding/json"

	"github.com/dmalykh/fabrk/internal/core/model"
)

// Trigger gets the current items of a trigger.
type Trigger interface {
	Poll(ctx context.Context, src model.Trigger) ([]model.Item, error)
}

// Tasks keeps what a person adds by hand. Of the trigger it needs only the name and the directory.
type Tasks interface {
	AddTask(ctx context.Context, src model.Trigger, title string) (id string, err error)
	// RemoveTask returns ErrTaskNotFound when the trigger does not have the task.
	RemoveTask(ctx context.Context, src model.Trigger, id string) error
}

// Driver is a trigger that needs no command. The rest of fabrk does not know what is behind it.
type Driver interface {
	Trigger
	// Check finds mistakes in the settings, before anything starts.
	Check(settings json.RawMessage) error
}
