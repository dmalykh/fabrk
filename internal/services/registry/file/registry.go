// Package file remembers the added project directories in a file.
package file

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/pkg/jsonfile"
	"github.com/dmalykh/fabrk/pkg/realpath"
)

var _ core.Registry = (*Registry)(nil)

// Config has the settings of the Registry.
type Config struct {
	Path string // ~/.fabrk/dirs.json
}

// Registry keeps the directories as a JSON list.
type Registry struct {
	logger *slog.Logger
	cfg    Config
}

func New(logger *slog.Logger, cfg Config) *Registry {
	return &Registry{logger: logger.With("service", "registry"), cfg: cfg}
}

func (r *Registry) Add(ctx context.Context, dirs []string) error {
	added, err := r.List(ctx)
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		path, err := realpath.Resolve(dir)
		if err != nil {
			return err
		}
		if err := checkDir(path); err != nil {
			return err
		}
		if files, _ := filepath.Glob(filepath.Join(path, "*.hcl")); len(files) == 0 {
			return fmt.Errorf("%s: %w", path, core.ErrNoProject)
		}
		if !slices.Contains(added, path) {
			added = append(added, path)
		}
	}
	return r.save(ctx, added)
}

func checkDir(path string) error {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s: no such directory", path)
	case err != nil:
		return fmt.Errorf("add a directory: %w", err)
	case !info.IsDir():
		return fmt.Errorf("%s: this is a file, not a directory", path)
	}
	return nil
}

func (r *Registry) Remove(ctx context.Context, dirs []string) error {
	added, err := r.List(ctx)
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		path, err := realpath.Resolve(dir)
		if err != nil {
			return err
		}
		index := slices.Index(added, path)
		if index < 0 {
			return fmt.Errorf("%s was not added", path)
		}
		added = slices.Delete(added, index, index+1)
	}
	return r.save(ctx, added)
}

func (r *Registry) List(context.Context) ([]string, error) {
	text, err := os.ReadFile(r.cfg.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the added directories: %w", err)
	}
	var dirs []string
	if err := json.Unmarshal(text, &dirs); err != nil {
		return nil, fmt.Errorf("read the added directories: %s: %w", r.cfg.Path, err)
	}
	return dirs, nil
}

func (r *Registry) save(ctx context.Context, dirs []string) error {
	if err := os.MkdirAll(filepath.Dir(r.cfg.Path), 0o700); err != nil {
		return fmt.Errorf("save the added directories: %w", err)
	}
	r.logger.DebugContext(ctx, "added directories saved", "count", len(dirs))
	return jsonfile.Write(r.cfg.Path, dirs)
}
