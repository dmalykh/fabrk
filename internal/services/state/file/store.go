// Package file keeps the state, the history and the last report in files.
package file

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/jsonfile"
)

const (
	stateFile  = "state.json"
	eventsFile = "events.jsonl"
	reportFile = "report.json"

	requestsDir = "requests"

	maxHistory = 4 << 20 // bytes that are read from the end of the history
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

func (s *Store) History(_ context.Context, offset int64) (events []model.Event, next int64, err error) {
	file, err := os.Open(filepath.Join(s.cfg.Dir, eventsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, offset, fmt.Errorf("read the history: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, offset, fmt.Errorf("read the history: %w", err)
	}
	if offset > info.Size() {
		offset = 0
	}
	start := max(offset, info.Size()-maxHistory)
	text, err := io.ReadAll(io.NewSectionReader(file, start, info.Size()-start))
	if err != nil {
		return nil, offset, fmt.Errorf("read the history: %w", err)
	}
	if start > offset { // probably inside of a line
		_, rest, _ := bytes.Cut(text, []byte("\n"))
		start += int64(len(text) - len(rest))
		text = rest
	}
	complete := bytes.LastIndexByte(text, '\n') + 1
	for line := range bytes.Lines(text[:complete]) {
		var event model.Event
		if err := json.Unmarshal(line, &event); err == nil {
			events = append(events, event)
		}
	}
	return events, start + int64(complete), nil
}

// AddRequest writes one file per request, so the loop and the screen never write the same file.
func (s *Store) AddRequest(_ context.Context, request model.Request) error {
	dir := filepath.Join(s.cfg.Dir, requestsDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("add a request: %w", err)
	}
	// The time comes first, because the names are read in their order.
	return jsonfile.Write(filepath.Join(dir, fmt.Sprintf("%020d-%s.json", time.Now().UnixNano(), rand.Text())), request)
}

func (s *Store) TakeRequests(ctx context.Context) ([]model.Request, error) {
	dir := filepath.Join(s.cfg.Dir, requestsDir)
	files, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("take the requests: %w", err)
	}
	var requests []model.Request
	for _, file := range files {
		if strings.HasPrefix(file.Name(), ".") {
			continue // still being written
		}
		var request model.Request
		_, readErr := s.read(filepath.Join(requestsDir, file.Name()), &request)
		if err := os.Remove(filepath.Join(dir, file.Name())); err != nil {
			return requests, fmt.Errorf("take the requests: %w", err) // it would be taken again and again
		}
		if readErr != nil {
			s.logger.WarnContext(ctx, "a request cannot be read, it is ignored", "error", readErr)
			continue
		}
		requests = append(requests, request)
	}
	return requests, nil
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
