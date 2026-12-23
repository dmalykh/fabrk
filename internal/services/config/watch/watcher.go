// Package watch notices changes of the configuration files.
package watch

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/dmalykh/fabrk/internal/core"
)

const (
	defaultQuiet = 500 * time.Millisecond
	secretFile   = "secret.vars"
)

var _ core.ConfigWatcher = (*Watcher)(nil)

// Config has the settings of the Watcher.
type Config struct {
	Quiet time.Duration // files saved within this time are one change, default 500ms
}

// Watcher watches a directory, not its files: many editors save by replacing the file, which ends a watch on the file.
type Watcher struct {
	logger *slog.Logger
	cfg    Config
}

func New(logger *slog.Logger, cfg Config) *Watcher {
	if cfg.Quiet == 0 {
		cfg.Quiet = defaultQuiet
	}
	return &Watcher{logger: logger.With("service", "watcher"), cfg: cfg}
}

func (w *Watcher) Watch(ctx context.Context, dir string) (<-chan struct{}, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("watch %s: %w", dir, err)
	}
	if err := watcher.Add(dir); err != nil {
		_ = watcher.Close()
		return nil, fmt.Errorf("watch %s: %w", dir, err)
	}
	changes := make(chan struct{}, 1)
	go w.forward(ctx, watcher, changes)
	return changes, nil
}

func (w *Watcher) forward(ctx context.Context, watcher *fsnotify.Watcher, changes chan<- struct{}) {
	defer close(changes)
	defer watcher.Close()
	quiet := time.NewTimer(w.cfg.Quiet)
	quiet.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-watcher.Events:
			if isConfig(event.Name) {
				quiet.Reset(w.cfg.Quiet)
			}
		case err := <-watcher.Errors:
			w.logger.WarnContext(ctx, "events of the directory may be lost, reading the configuration again", "error", err)
			quiet.Reset(w.cfg.Quiet)
		case <-quiet.C:
			select {
			case changes <- struct{}{}:
			default: // the last signal is not taken yet
			}
		}
	}
}

func isConfig(path string) bool {
	return filepath.Ext(path) == ".hcl" || filepath.Base(path) == secretFile
}
