// Package file keeps the state, the history and the last report in files.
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

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/jsonfile"
)

const (
	stateFile  = "state.json"
	eventsFile = "events.jsonl"
	reportFile = "report.json"
)

var _ core.StateStore = (*Store)(nil)

// Config has the settings of the Store.
type Config struct {
	Dir string // <project>/.fabrk
}

// Store keeps everything in one directory that only its owner can read.
type Store struct {
	logger *slog.Logger
	cfg    Config
}

func New(logger *slog.Logger, cfg Config) *Store {
	return &Store{logger: logger.With("service", "state"), cfg: cfg}
}

func (s *Store) Load(ctx context.Context) (model.State, error) {
	var state model.State
	found, err := s.read(stateFile, &state)
	if err != nil {
		return model.State{}, fmt.Errorf("%w: %w; delete the file to go on, finished work is then read from the run folders", core.ErrStateDamaged, err)
	}
	if !found {
		s.logger.DebugContext(ctx, "no saved state yet", "dir", s.cfg.Dir)
	}
	return state.Clone(), nil
}

func (s *Store) Save(_ context.Context, state model.State) error { return s.write(stateFile, state) }

func (s *Store) LoadReport(context.Context) (model.Report, error) {
	var report model.Report
	if _, err := s.read(reportFile, &report); err != nil {
		return model.Report{}, err
	}
	return report, nil
}

func (s *Store) SaveReport(_ context.Context, report model.Report) error {
	return s.write(reportFile, report)
}

func (s *Store) Append(_ context.Context, event model.Event) error {
	line, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("add to the history: %w", err)
	}
	if err := os.MkdirAll(s.cfg.Dir, 0o700); err != nil {
		return fmt.Errorf("add to the history: %w", err)
	}
	file, err := os.OpenFile(filepath.Join(s.cfg.Dir, eventsFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("add to the history: %w", err)
	}
	_, err = file.Write(append(line, '\n'))
	if err := errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("add to the history: %w", err)
	}
	return nil
}

func (s *Store) write(name string, value any) error {
	if err := os.MkdirAll(s.cfg.Dir, 0o700); err != nil {
		return fmt.Errorf("save %s: %w", name, err)
	}
	return jsonfile.Write(filepath.Join(s.cfg.Dir, name), value)
}

func (s *Store) read(name string, value any) (found bool, err error) {
	path := filepath.Join(s.cfg.Dir, name)
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(text, value); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}
