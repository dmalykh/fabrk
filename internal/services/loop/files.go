package loop

import (
	"context"
	"maps"
	"slices"
)

// files remembers which of the loop's own files cannot be used now. It is told at every tick, so only a change is written to the log.
type files struct {
	*Loop
	broken map[string]string // what does not work, the first error
}

func (f *files) note(ctx context.Context, what string, err error) {
	_, known := f.broken[what]
	switch {
	case err != nil && !known: // the next errors can have other names of temp files, but the same cause
		f.broken[what] = err.Error()
		f.logger.ErrorContext(ctx, what, "error", err)
	case err == nil && known:
		delete(f.broken, what)
		f.logger.InfoContext(ctx, "this works again", "before", what)
	default:
		return
	}
	if len(f.broken) == 0 {
		f.trouble.Store(nil)
		return
	}
	first := slices.Min(slices.Collect(maps.Keys(f.broken)))
	text := first + ": " + f.broken[first]
	f.trouble.Store(&text)
}
