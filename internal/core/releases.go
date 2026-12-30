package core

import "context"

// Releases knows the released versions of fabrk itself.
type Releases interface {
	// Latest returns the newest one, for example v1.2.3.
	Latest(ctx context.Context) (string, error)
}
