// Package manual gives the tasks that a person wrote in the terminal or on the screen.
package manual

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
	"github.com/dmalykh/fabrk/pkg/jsonfile"
)

const (
	itemType  = "task"
	prefix    = "task-"
	extension = ".json"
)

var (
	_ core.Driver = (*Trigger)(nil)
	_ core.Tasks  = (*Trigger)(nil)

	idPattern = regexp.MustCompile(`^` + prefix + `[a-z0-9]+$`) // it is also the name of a file
)

// Config has the settings of the Trigger.
type Config struct {
	Folder string // of the tasks, inside of the project directory
}

// Trigger keeps one file per task, so a new one never changes the others.
type Trigger struct {
	logger *slog.Logger
	cfg    Config
}

func New(logger *slog.Logger, cfg Config) *Trigger {
	return &Trigger{logger: logger.With("service", "manual"), cfg: cfg}
}

// task has the fields of an item.
type task struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Created time.Time `json:"created"`
}

// Check refuses everything, because the driver has no settings.
func (s *Trigger) Check(raw json.RawMessage) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&struct{}{}); err != nil {
		return fmt.Errorf("the driver manual has no settings: %w", err)
	}
	return nil
}

// Poll returns all tasks, the oldest first. A file that cannot be read is an error, or its task would look like a removed one.
func (s *Trigger) Poll(ctx context.Context, src model.Trigger) ([]model.Item, error) {
	files, err := os.ReadDir(s.folder(src))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("trigger %s: %w", src.Name, err)
	}
	var tasks []task
	for _, file := range files {
		id, isTask := strings.CutSuffix(file.Name(), extension)
		if !isTask || !idPattern.MatchString(id) {
			continue // also one that is still being written
		}
		text, err := os.ReadFile(filepath.Join(s.folder(src), file.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed since the folder was read
		}
		if err != nil {
			return nil, fmt.Errorf("trigger %s: %w", src.Name, err)
		}
		found := task{}
		if err := json.Unmarshal(text, &found); err != nil {
			return nil, fmt.Errorf("trigger %s: %s: %w", src.Name, file.Name(), err)
		}
		found.ID = id
		tasks = append(tasks, found)
	}
	slices.SortFunc(tasks, func(a, b task) int { return cmp.Or(a.Created.Compare(b.Created), strings.Compare(a.ID, b.ID)) })
	items := make([]model.Item, 0, len(tasks))
	for _, task := range tasks {
		item, err := newItem(task, src.ID)
		if err != nil {
			return nil, fmt.Errorf("trigger %s: %w", src.Name, err)
		}
		items = append(items, item)
	}
	s.logger.DebugContext(ctx, "polled", "trigger", src.Name, "items", len(items))
	return items, nil
}

func newItem(from task, id model.Template) (model.Item, error) {
	item := model.Item{ID: from.ID, Name: from.ID, Type: itemType}
	var err error
	if item.Raw, err = json.Marshal(from); err != nil {
		return model.Item{}, fmt.Errorf("write %s: %w", from.ID, err)
	}
	if id == nil {
		return item, nil
	}
	if item.ID, err = id.Render(item, ""); err != nil {
		return model.Item{}, fmt.Errorf("id of %s: %w", from.ID, err)
	}
	if item.ID == "" {
		return model.Item{}, fmt.Errorf("the id of %s is empty", from.ID)
	}
	return item, nil
}

// AddTask gives the task an id that no other one has, also in other projects, because locks are shared.
func (s *Trigger) AddTask(_ context.Context, src model.Trigger, title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", core.ErrEmptyTask
	}
	if err := os.MkdirAll(s.folder(src), 0o700); err != nil {
		return "", fmt.Errorf("add a task: %w", err)
	}
	added := task{ID: prefix + model.NewRunID(), Title: title, Created: time.Now()}
	if err := jsonfile.Write(s.file(src, added.ID), added); err != nil {
		return "", fmt.Errorf("add a task: %w", err)
	}
	return added.ID, nil
}

func (s *Trigger) RemoveTask(_ context.Context, src model.Trigger, id string) error {
	if !idPattern.MatchString(id) {
		return core.ErrTaskNotFound
	}
	err := os.Remove(s.file(src, id))
	if errors.Is(err, fs.ErrNotExist) {
		return core.ErrTaskNotFound
	}
	if err != nil {
		return fmt.Errorf("remove a task: %w", err)
	}
	return nil
}

func (s *Trigger) folder(src model.Trigger) string {
	return filepath.Join(src.Dir, s.cfg.Folder, src.Name)
}

func (s *Trigger) file(src model.Trigger, id string) string {
	return filepath.Join(s.folder(src), id+extension)
}
