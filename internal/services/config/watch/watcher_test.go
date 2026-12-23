package watch

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const quiet = 50 * time.Millisecond

func start(t *testing.T) (dir string, changes <-chan struct{}, stop context.CancelFunc) {
	t.Helper()
	dir = t.TempDir()
	write(t, dir, "rules.hcl", "1")
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)
	changes, err := New(slog.New(slog.DiscardHandler), Config{Quiet: quiet}).Watch(ctx, dir)
	require.NoError(t, err)
	return dir, changes, stop
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
}

// replace saves a file as many editors do.
func replace(t *testing.T, dir, name, text string) {
	t.Helper()
	write(t, dir, name+".tmp", text)
	require.NoError(t, os.Rename(filepath.Join(dir, name+".tmp"), filepath.Join(dir, name)))
}

func count(changes <-chan struct{}) int {
	signals := 0
	for {
		select {
		case _, ok := <-changes:
			if !ok {
				return signals
			}
			signals++
		case <-time.After(6 * quiet):
			return signals
		}
	}
}

func TestSignals(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, dir string){
		"write in place": func(t *testing.T, dir string) { write(t, dir, "rules.hcl", "22") },
		"replace":        func(t *testing.T, dir string) { replace(t, dir, "rules.hcl", "22") },
		"new file":       func(t *testing.T, dir string) { write(t, dir, "more.hcl", "") },
		"removed file":   func(t *testing.T, dir string) { require.NoError(t, os.Remove(filepath.Join(dir, "rules.hcl"))) },
		"secret.vars":    func(t *testing.T, dir string) { write(t, dir, "secret.vars", "x") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, changes, _ := start(t)
			change(t, dir)
			assert.Equal(t, 1, count(changes))
		})
	}
}

func TestReplaceTwice(t *testing.T) {
	t.Parallel()
	dir, changes, _ := start(t)
	replace(t, dir, "rules.hcl", "2")
	assert.Equal(t, 1, count(changes))
	replace(t, dir, "rules.hcl", "3")
	assert.Equal(t, 1, count(changes))
}

func TestManyWritesOneSignal(t *testing.T) {
	t.Parallel()
	dir, changes, _ := start(t)
	for index := range 10 {
		write(t, dir, []string{"a.hcl", "b.hcl", "c.hcl"}[index%3], "x")
	}
	assert.Equal(t, 1, count(changes))
}

func TestOtherFilesAreIgnored(t *testing.T) {
	t.Parallel()
	dir, changes, _ := start(t)
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".fabrk"), 0o700))
	for _, name := range []string{"prs.jq", ".fabrk/state.json", "rules.hcl.tmp", ".rules.hcl.swp"} {
		write(t, dir, name, "x")
	}
	assert.Zero(t, count(changes))
}

func TestNobodyListens(t *testing.T) {
	t.Parallel()
	dir, changes, stop := start(t)
	for range 3 {
		write(t, dir, "rules.hcl", "x")
		time.Sleep(3 * quiet)
	}
	assert.Equal(t, 1, count(changes), "signals that nobody took are one signal")
	stop()
	_, ok := <-changes
	assert.False(t, ok)
}

func TestMissingDirectory(t *testing.T) {
	_, err := New(slog.New(slog.DiscardHandler), Config{}).Watch(t.Context(), filepath.Join(t.TempDir(), "nope"))
	assert.Error(t, err)
}
