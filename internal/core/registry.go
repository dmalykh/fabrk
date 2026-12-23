package core

import "context"

// Registry remembers the added project directories: absolute, symlinks resolved, in the order they were added.
type Registry interface {
	// Add saves all directories or none. It returns ErrNoProject for one without *.hcl files.
	Add(ctx context.Context, dirs []string) error
	Remove(ctx context.Context, dirs []string) error
	List(ctx context.Context) ([]string, error)
}
